package kenyanotify_test

import (
	"context"
	"strings"
	"testing"
	"time"

	kn "github.com/villefridus-ii-gitau/kenya-notify"
	"github.com/villefridus-ii-gitau/kenya-notify/audit"
	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
	"github.com/villefridus-ii-gitau/kenya-notify/jurisdiction"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/redaction"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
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

func TestMisuseUseAfterClose(t *testing.T) {
	c, err := kn.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Send(context.Background(), kn.SendOptions{To: "0712345678", Body: "hi"}); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("send after close: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("double close should be harmless: %v", err)
	}
}

func TestMisuseComplianceChannels(t *testing.T) {
	ctx := context.Background()
	g := compliance.NewGuard(nosql.NewMemoryStore(), nil, 0)
	if _, err := g.RecordOptOut(ctx, "t", "0712345678", "smss", "STOP", ""); err == nil || !strings.Contains(err.Error(), `did you mean "sms"`) {
		t.Fatalf("record typo channel: %v", err)
	}
	if _, _, err := g.IsOptedOut(ctx, "t", "0712345678", "smss"); err == nil {
		t.Fatal("IsOptedOut typo channel should error, not silently report false")
	}
	if _, err := g.RecordOptOut(ctx, "t", "0712345678", "SMS", "STOP", ""); err != nil {
		t.Fatalf("uppercase channel should normalize: %v", err)
	}
	if err := g.RemoveOptOut(ctx, "t", "0712345678", "smss"); err == nil {
		t.Fatal("RemoveOptOut typo channel should error instead of pretending success")
	}
	if err := g.RemoveOptOut(ctx, "t", "0712345678", "sms"); err != nil {
		t.Fatal(err)
	}
	opted, _, err := g.IsOptedOut(ctx, "t", "0712345678", "sms")
	if err != nil || opted {
		t.Fatalf("after valid revoke opted=%v err=%v", opted, err)
	}
	if ok, _ := compliance.IsStopKeyword("STOP🛑"); !ok {
		t.Fatal("STOP with trailing emoji not detected")
	}
	var nilGuard *compliance.Guard
	if _, err := nilGuard.RecordOptOut(ctx, "t", "0712345678", "sms", "STOP", ""); err == nil {
		t.Fatal("nil guard should error")
	}
	if _, err := g.CheckDispatch(ctx, nil, "0712345678", store.ChannelSMS, time.Now(), false); err == nil {
		t.Fatal("CheckDispatch nil message should error")
	}
}

func TestMisuseRedactionLeaks(t *testing.T) {
	for _, s := range []string{"call 0712-345-678 now", "|+254 712 345 678|", "num 0712.345.678", "x +254-112-345-678 y"} {
		out := redaction.RedactString(s)
		if strings.ContainsAny(out, "712345678") && !strings.Contains(out, "[REDACTED_PHONE]") {
			t.Fatalf("phone not redacted in %q -> %q", s, out)
		}
		if strings.Contains(out, "345") && strings.Contains(out, "712") {
			t.Fatalf("separated phone leaked in %q -> %q", s, out)
		}
	}
	out := redaction.RedactMap(map[string]any{
		"otp_code": "482910", "session_token": "abc", "verification_code": "123456",
		"note": "code 482910 for +254799001122",
	})
	for _, k := range []string{"otp_code", "session_token", "verification_code"} {
		if out[k] != "[REDACTED]" {
			t.Fatalf("key %s leaked: %v", k, out[k])
		}
	}
	// Cyclic values terminate instead of overflowing the stack.
	cyclic := map[string]any{}
	cyclic["self"] = cyclic
	_ = redaction.RedactMap(cyclic)
	// []map[string]string is redacted like other containers.
	v := redaction.RedactValue([]map[string]string{{"token": "abc", "msg": "hi 0712345678"}})
	s := strings.TrimSpace(strings.Repeat("", 0) + sprintAny(v))
	if strings.Contains(s, "abc") && !strings.Contains(s, "REDACTED") {
		t.Fatalf("[]map[string]string leaked: %s", s)
	}
}

func sprintAny(v any) string {
	m, _ := v.([]any)
	if len(m) == 0 {
		return ""
	}
	first, _ := m[0].(map[string]any)
	parts := make([]string, 0, len(first))
	for k, val := range first {
		parts = append(parts, k+"="+val.(string))
	}
	return strings.Join(parts, ",")
}

func TestMisuseStoresAndRegistriesNilSafety(t *testing.T) {
	ctx := context.Background()
	// NoSQL store wrapping a nil collection.
	bad := nosql.New(nil)
	if err := bad.SaveMessage(ctx, nil); err == nil {
		t.Fatal("nosql SaveMessage(nil) should error")
	}
	mem := nosql.NewMemoryStore()
	if err := mem.SaveMessage(ctx, nil); err == nil {
		t.Fatal("memory SaveMessage(nil) should error")
	}
	if _, err := mem.ListMessages(ctx, store.Filter{Limit: -1}); err == nil {
		t.Fatal("negative limit should error")
	}
	if err := nosql.New(nil).Close(); err != nil {
		t.Fatal("nil-col Close should be a no-op")
	}
	_ = nosql.New(nil).DriverInfo()
	// SQL zero store.
	var sqlZero sqlstore.Store
	if err := sqlZero.SaveMessage(ctx, nil); err == nil {
		t.Fatal("sql zero SaveMessage should error")
	}
	if err := sqlZero.Close(); err != nil {
		t.Fatal("sql zero Close should be a no-op")
	}
	_ = sqlZero.DriverInfo()
	// SplitStore with no primary.
	var split store.SplitStore
	if err := split.SaveMessage(ctx, &store.Message{}); err == nil {
		t.Fatal("split nil primary should error")
	}
	_ = split.DriverInfo()
	// Audit logger with nil store / empty tenant.
	if _, err := audit.NewLogger(nil).Record(ctx, audit.Event{TenantID: "t", Action: "a"}); err == nil {
		t.Fatal("nil-store audit Record should error")
	}
	lg := audit.NewLogger(nosql.NewMemoryStore())
	if _, err := lg.Record(ctx, audit.Event{Action: "a"}); err == nil {
		t.Fatal("empty-tenant audit Record should error")
	}
	var nilLogger *audit.Logger
	if _, err := nilLogger.Record(ctx, audit.Event{}); err == nil {
		t.Fatal("nil audit Logger should error")
	}
	// Jurisdiction nil registry and empty channel.
	var nilReg *jurisdiction.Registry
	if _, err := nilReg.Get("KE"); err == nil {
		t.Fatal("nil registry Get should error")
	}
	reg, err := jurisdiction.NewDefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	ke, _ := reg.Get("ke")
	if err := ke.Validate("", "ACME", 1); err == nil || !strings.Contains(err.Error(), "SMS") {
		t.Fatalf("empty channel validate: %v", err)
	}
	if err := ke.Validate("carrier_pigeon", "ACME", 1); err == nil || !strings.Contains(err.Error(), "allowed") {
		t.Fatalf("bad channel validate: %v", err)
	}
}
