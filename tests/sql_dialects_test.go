package tests

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/engine"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-notify/store/sql"
)

func TestSQLDeliveryAcrossInstances(t *testing.T) {
	backends := []struct {
		dialect sqlstore.Dialect
		dsnEnv  string
	}{
		{sqlstore.DialectSQLite, ""},
		{sqlstore.DialectPostgres, "KENYA_NOTIFY_TEST_POSTGRES_DSN"},
		{sqlstore.DialectMySQL, "KENYA_NOTIFY_TEST_MYSQL_DSN"},
	}
	for _, backend := range backends {
		t.Run(string(backend.dialect), func(t *testing.T) {
			dsn := os.Getenv(backend.dsnEnv)
			if backend.dsnEnv == "" {
				dsn = filepath.Join(t.TempDir(), "notify.db")
			} else if dsn == "" {
				t.Skipf("%s is unset", backend.dsnEnv)
			}
			testSQLDelivery(t, backend.dialect, dsn)
		})
	}
}

func testSQLDelivery(t *testing.T, dialect sqlstore.Dialect, dsn string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := time.Date(2026, 11, 26, 8, 0, 0, 0, time.UTC)
	opts := sqlstore.Options{TablePrefix: fmt.Sprintf("kn_it_%x_", time.Now().UnixNano())}
	sms := provider.NewMockProvider(store.ChannelSMS, "test-sms")
	open := func() *notify.NotifyHub {
		t.Helper()
		st, err := sqlstore.Open(dialect, dsn, opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		hub, err := notify.New(notify.Config{
			Store: st, Providers: []provider.Provider{sms}, Clock: func() time.Time { return now },
		})
		if err != nil {
			t.Fatal(err)
		}
		return hub
	}
	first, second := open(), open()

	// Delimiter-containing names can encode to the same legacy storage key.
	tpl := &store.Template{TenantID: "tenant::group", Code: "welcome", Bodies: map[string]string{"en": "Original"}}
	if err := first.Store.SaveTemplate(ctx, tpl); err != nil {
		t.Fatal(err)
	}
	other := &store.Template{TenantID: "tenant", Code: "group::welcome", Bodies: map[string]string{"en": "Other"}}
	if err := second.Store.SaveTemplate(ctx, other); !errors.Is(err, store.ErrTemplateConflict) {
		t.Fatalf("attempt to replace template from another tenant: %v", err)
	}
	tpl.Bodies["en"] = "Updated"
	if err := first.Store.SaveTemplate(ctx, tpl); err != nil {
		t.Fatal(err)
	}
	if saved, err := second.Store.GetTemplate(ctx, tpl.TenantID, tpl.Code); err != nil || saved.Bodies["en"] != "Updated" {
		t.Fatalf("read original tenant's update: %+v %v", saved, err)
	}

	concurrent := func(run func(*notify.NotifyHub)) {
		t.Helper()
		start := make(chan struct{})
		var wg sync.WaitGroup
		for _, hub := range []*notify.NotifyHub{first, second} {
			wg.Go(func() {
				<-start
				run(hub)
			})
		}
		close(start)
		wg.Wait()
	}

	req := engine.SendRequest{
		TenantID: "test", Recipient: "0712345678", Body: strings.Repeat("Habari 🙂 ", 10_000),
		IdempotencyKey: "one-send",
	}
	concurrent(func(hub *notify.NotifyHub) {
		if _, err := hub.Engine.Send(ctx, req); err != nil {
			t.Errorf("concurrent send: %v", err)
		}
	})
	if sms.SentCount() != 1 {
		t.Fatalf("idempotent dispatches: %d", sms.SentCount())
	}
	msg, err := second.Store.GetMessageByIdempotencyKey(ctx, req.TenantID, req.IdempotencyKey)
	if err != nil || msg.Status != store.StatusSent || msg.Body != req.Body {
		t.Fatalf("load dispatched message: %v", err)
	}
	changed := req
	changed.Body = "Conflicting text"
	if replay, err := second.Engine.Send(ctx, changed); replay != nil || !errors.Is(err, engine.ErrIdempotencyConflict) {
		t.Fatalf("changed payload reused SQL reservation: %+v %v", replay, err)
	}
	if found, _, err := first.Engine.IngestDeliveryReport(ctx, req.TenantID, &provider.DeliveryReport{
		Provider: sms.Name(), ProviderMessageID: msg.ProviderMessageID, Status: store.StatusDelivered,
	}); err != nil || found == nil || found.Status != store.StatusDelivered {
		t.Fatalf("apply receipt: %v", err)
	}

	due := now.Add(time.Nanosecond)
	req.IdempotencyKey, req.ScheduleAt, req.Body = "", &due, "Scheduled"
	if _, err := first.Engine.Send(ctx, req); err != nil {
		t.Fatal(err)
	}
	if delivered, err := first.Engine.ProcessScheduled(ctx, "test", now); err != nil || delivered != 0 {
		t.Fatalf("dispatch before due time: %d %v", delivered, err)
	}
	concurrent(func(hub *notify.NotifyHub) {
		if _, err := hub.Engine.ProcessScheduled(ctx, "test", due); err != nil {
			t.Errorf("concurrent scheduler: %v", err)
		}
	})
	if sms.SentCount() != 2 {
		t.Fatalf("scheduled dispatches: %d", sms.SentCount()-1)
	}
	concurrent(func(hub *notify.NotifyHub) {
		if _, err := hub.Guard.RecordOptOut(ctx, "test", "0712345678", "sms", "STOP", ""); err != nil {
			t.Errorf("concurrent audit event: %v", err)
		}
	})
	ver, err := second.Audit.VerifyChain(ctx, "test")
	if err != nil || !ver.Valid || ver.EntryCount != 6 {
		t.Fatalf("audit chain: %+v %v", ver, err)
	}
}
