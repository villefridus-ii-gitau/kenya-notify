package kenyanotify_test

import (
	"context"
	"strings"
	"testing"

	kn "github.com/villefridus-ii-gitau/kenya-notify"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-notify/store/sql"
)

type panicChannelProvider struct{}

func (p *panicChannelProvider) Name() string           { return "panicchan" }
func (p *panicChannelProvider) Channel() store.Channel { panic("channel boom") }
func (p *panicChannelProvider) Send(context.Context, provider.DispatchRequest) (*provider.DispatchResult, error) {
	return nil, nil
}

func TestMisuseSetupCredentialSpellings(t *testing.T) {
	cases := []struct {
		name string
		cfg  kn.SetupConfig
	}{
		{"apiToken", kn.SetupConfig{SMS: &kn.ProviderSetup{Name: "textsms", Credentials: map[string]string{"apitoken": "k", "partner_id": "p"}}}},
		{"from_address", kn.SetupConfig{Email: &kn.ProviderSetup{Name: "resend", Credentials: map[string]string{"api_key": "k", "from_address": "a@b.co"}}}},
		{"api_url endpoint", kn.SetupConfig{SMS: &kn.ProviderSetup{Name: "safaricom_sms", Credentials: map[string]string{"api_url": "https://example.com/sms"}}}},
		{"empty optional value skipped", kn.SetupConfig{SMS: &kn.ProviderSetup{Name: "textsms", Credentials: map[string]string{"api_key": "k", "partner_id": "p", "sender_id": ""}}}},
		{"smtp split host port", kn.SetupConfig{Email: &kn.ProviderSetup{Name: "smtp", Credentials: map[string]string{"smtp_host": "smtp.example.com", "smtp_port": "587", "from": "a@b.co"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := kn.NewSetup(tc.cfg)
			if err != nil {
				t.Fatalf("setup: %v", err)
			}
			c.Close()
		})
	}
	// Empty credential key and bad SMTP port are actionable errors.
	if _, err := kn.NewSetup(kn.SetupConfig{SMS: &kn.ProviderSetup{Name: "textsms", Credentials: map[string]string{"": "x", "api_key": "k", "partner_id": "p"}}}); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty credential key: %v", err)
	}
	if _, err := kn.NewSetup(kn.SetupConfig{Email: &kn.ProviderSetup{Name: "smtp", Credentials: map[string]string{"smtp_host": "smtp.example.com", "smtp_port": "abc", "from": "a@b.co"}}}); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("bad smtp port: %v", err)
	}
}

func TestMisuseHubAndDialectValidation(t *testing.T) {
	if _, err := notify.New(notify.Config{RateLimitPerHour: -1}); err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("negative rate limit: %v", err)
	}
	if _, err := notify.New(notify.Config{WebhookMaxBodyBytes: -5}); err == nil {
		t.Fatal("negative max body accepted")
	}
	if _, err := notify.New(notify.Config{HTTPBearerToken: "   "}); err == nil || !strings.Contains(err.Error(), "blank") {
		t.Fatalf("blank bearer token: %v", err)
	}
	if _, err := notify.New(notify.Config{Providers: []provider.Provider{&panicChannelProvider{}}}); err == nil || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("panicking Channel() provider: %v", err)
	}
	if _, err := kn.New(kn.WithMaxBodyBytes(-1)); err == nil {
		t.Fatal("negative WithMaxBodyBytes accepted")
	}
	if _, err := sqlstore.Open("", "whatever.db", sqlstore.Options{}); err == nil || !strings.Contains(err.Error(), "dialect is required") {
		t.Fatalf("empty dialect: %v", err)
	}
	if _, err := sqlstore.Open("postgre", "postgres://u:p@[broken", sqlstore.Options{}); err == nil || !strings.Contains(err.Error(), `did you mean "postgres"`) {
		t.Fatalf("dialect typo hint: %v", err)
	}
}
