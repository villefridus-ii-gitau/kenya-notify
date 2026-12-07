package kenyanotify_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	kn "github.com/villefridus-ii-gitau/kenya-notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
)

type startupStore struct {
	store.Store
	started chan struct{}
	closes  atomic.Int32
}

func (s *startupStore) Migrate(ctx context.Context) error {
	close(s.started)
	<-ctx.Done()
	return ctx.Err()
}

func (s *startupStore) Close() error {
	s.closes.Add(1)
	return s.Store.Close()
}

func TestStartupCancellationClosesOwnedStore(t *testing.T) {
	st := &startupStore{Store: nosql.NewMemoryStore(), started: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := kn.NewContext(ctx, kn.WithStore(st))
		finished <- err
	}()
	select {
	case <-st.started:
	case <-time.After(5 * time.Second):
		t.Fatal("startup did not reach migration")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) || st.closes.Load() != 1 {
			t.Fatalf("startup cancellation: error=%v close count=%d", err, st.closes.Load())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("startup did not stop after cancellation")
	}
}

func TestExplicitInvalidConfigCannotSelectSandbox(t *testing.T) {
	var missingStore *nosql.Store
	var missingProvider *provider.MockProvider
	for name, opt := range map[string]kn.Option{
		"database": kn.WithSQL("", ""), "shared database": kn.WithSharedDB(nil),
		"custom store": kn.WithStore(missingStore), "provider": kn.WithProvider(missingProvider),
		"audit database": kn.WithAuditDB("", ""),
	} {
		t.Run(name, func(t *testing.T) {
			if client, err := kn.New(opt); err == nil || client != nil {
				t.Fatalf("invalid option produced client %v and error %v", client, err)
			}
		})
	}
}

func TestConcurrentDefaultResetAndClose(t *testing.T) {
	st := &startupStore{Store: nosql.NewMemoryStore()}
	client, err := kn.New(kn.WithStore(st), kn.WithoutAutoMigrate())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kn.ResetDefault() })
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			if err := client.Close(); err != nil {
				t.Errorf("close: %v", err)
			}
			if err := kn.ResetDefault(); err != nil {
				t.Errorf("reset: %v", err)
			}
			if client, err := kn.Default(); err != nil || client == nil {
				t.Errorf("default: %v %v", client, err)
			}
		})
	}
	group.Wait()
	if got := st.closes.Load(); got != 1 {
		t.Fatalf("store closed %d times", got)
	}
}

func TestNilClientNeverPanics(t *testing.T) {
	var c *kn.Client
	//nolint:staticcheck // SA1012 intentional nil-context misuse test: the client must not panic
	if _, err := c.Send(nil, kn.SendOptions{}); err == nil {
		t.Fatal("expected error from nil client")
	}
	if _, err := c.SendText(context.Background(), "0712345678", "hi"); err == nil {
		t.Fatal("expected error from nil client SendText")
	}
	//nolint:staticcheck // SA1012 intentional nil-context misuse test: the client must not panic
	if _, ok, _ := c.SendBatch(nil, nil); ok != 0 {
		t.Fatal("unexpected success count from nil client")
	}
	if c.Hub() != nil || c.Store() != nil {
		t.Fatal("nil client should expose nil hub/store")
	}
	if err := c.Mount(nil, ""); err == nil {
		t.Fatal("expected error from nil client Mount")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
	rec := httptest.NewRecorder()
	c.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("nil client handler status = %d, want 500", rec.Code)
	}
}

func TestClientRejectsCommonMistakes(t *testing.T) {
	c, err := kn.New()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	cases := []struct {
		name string
		opts kn.SendOptions
		want string
	}{
		{"typoed channel", kn.SendOptions{To: "0712345678", Channel: "smss", Body: "x"}, `did you mean "sms"`},
		{"unknown channel", kn.SendOptions{To: "0712345678", Channel: "carrier_pigeon", Body: "x"}, "unknown channel"},
		{"bad category", kn.SendOptions{To: "0712345678", Category: "promotinol", Body: "x"}, "unknown category"},
		{"bad phone", kn.SendOptions{To: "not-a-phone", Body: "x"}, "invalid sms recipient"},
		{"email to phone", kn.SendOptions{To: "0712345678", Channel: kn.ChannelEmail, Body: "x"}, "invalid email recipient"},
		{"empty push token", kn.SendOptions{Channel: kn.ChannelPush, Body: "x"}, "push recipient"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.Send(context.Background(), tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
			if tc.name == "bad phone" && !errors.Is(err, kn.ErrInvalidPhone) {
				t.Fatalf("bad phone should wrap ErrInvalidPhone: %v", err)
			}
		})
	}

	// Casing/whitespace are tolerated, and a nil context is safe.
	//nolint:staticcheck // SA1012 intentional nil-context misuse test: the client must not panic
	msg, err := c.Send(nil, kn.SendOptions{To: "0712345678", Channel: " WhatsApp ", Body: "hi"})
	if err != nil || msg.Channel != kn.ChannelWhatsApp {
		t.Fatalf("normalized channel/nil ctx send: %+v err=%v", msg, err)
	}

	// Batch counts invalid items as failures without mutating caller options.
	opts := []kn.SendOptions{
		{To: "0712345678", Body: "ok"},
		{To: "bad", Body: "nope"},
	}
	//nolint:staticcheck // SA1012 intentional nil-context misuse test: the client must not panic
	_, ok, failed := c.SendBatch(nil, opts)
	if ok != 1 || failed != 1 || opts[0].Channel != "" {
		t.Fatalf("batch: ok=%d failed=%d opts=%+v", ok, failed, opts)
	}
}

func TestSetupRejectsTyposAndEmptyConfig(t *testing.T) {
	_, err := kn.NewSetup(kn.SetupConfig{})
	if err == nil || !strings.Contains(err.Error(), "no transports configured") {
		t.Fatalf("expected empty-setup error, got %v", err)
	}

	_, err = kn.NewSetup(kn.SetupConfig{SMS: &kn.ProviderSetup{
		Name:        "txtsms",
		Credentials: map[string]string{"api_key": "k", "partner_id": "p"},
	}})
	if err == nil || !strings.Contains(err.Error(), `did you mean "textsms"`) {
		t.Fatalf("expected provider typo hint, got %v", err)
	}

	_, err = kn.NewSetup(kn.SetupConfig{SMS: &kn.ProviderSetup{
		Name:        "textsms",
		Credentials: map[string]string{"api_key": "k", "partner_i": "p"},
	}})
	if err == nil || !strings.Contains(err.Error(), "partner_id") {
		t.Fatalf("expected credential typo hint, got %v", err)
	}

	// Common aliases still work without a network call.
	c, err := kn.NewSetup(kn.SetupConfig{SMS: &kn.ProviderSetup{
		Name:        "Africa's Talking",
		Credentials: map[string]string{"username": "sandbox", "api_key": "key"},
	}})
	if err != nil {
		t.Fatalf("alias setup: %v", err)
	}
	c.Close()
}
