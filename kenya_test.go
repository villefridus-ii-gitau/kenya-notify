package kenyanotify_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	kn "github.com/villefridus-ii-gitau/kenya-notify"
	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
)

func TestStatelessHelpers(t *testing.T) {
	for _, raw := range []string{"0712345678", "+254712345678", "254712345678", "712345678", "(0712) 345-678"} {
		p, err := kn.Normalize(raw)
		if err != nil || p.E164 != "+254712345678" || p.MSISDN != "254712345678" || p.Carrier != "safaricom" {
			t.Fatalf("Normalize(%q) = %+v, %v", raw, p, err)
		}
	}
	if got := kn.Mask("0712345678"); got != "+254712***678" {
		t.Fatalf("Mask = %q", got)
	}
	if got := kn.Carrier("not-a-phone"); got != "unknown" {
		t.Fatalf("Carrier invalid = %q", got)
	}
	if ok, kw := kn.IsStop("  Toka! "); !ok || kw != "TOKA" {
		t.Fatalf("IsStop = %v %q", ok, kw)
	}
	quiet := time.Date(2026, 11, 24, 22, 30, 0, 0, compliance.EastAfricaTime)
	if !kn.InQuietHours(quiet) || kn.NextWindow(quiet).Hour() != 7 {
		t.Fatalf("quiet hours: %v %v", kn.InQuietHours(quiet), kn.NextWindow(quiet))
	}
	segments, enc, cost := kn.SMSSegments("Habari")
	if segments != 1 || enc != "GSM-7" || cost <= 0 {
		t.Fatalf("SMSSegments = %d %s %f", segments, enc, cost)
	}
	if got := kn.Redact("Call 0712345678 or jane@x.co.ke"); strings.Contains(got, "0712345678") || strings.Contains(got, "jane@x.co.ke") {
		t.Fatalf("Redact leaked PII: %q", got)
	}
	if !kn.VerifyWhatsAppSignature("sec", []byte("body"), kn.SignWhatsAppPayload("sec", []byte("body"))) {
		t.Fatal("WhatsApp signature round trip failed")
	}
	if kn.VerifyWhatsAppSignature("", []byte("body"), "") {
		t.Fatal("empty secret must fail closed")
	}
}

func TestClientImportAndUse(t *testing.T) {
	ctx := context.Background()
	c, err := kn.New(kn.WithTemplates("demo"), kn.WithRateLimit(0))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	msg, err := c.Send(ctx, kn.SendOptions{
		Tenant: "demo", To: "0712345678", Template: "otp_verify",
		Vars: map[string]any{"code": "123456"},
	})
	if err != nil || msg.Status != kn.StatusSent || msg.NormalizedPhone != "+254712345678" {
		t.Fatalf("Send template = %+v, %v", msg, err)
	}
	again, err := c.Send(ctx, kn.SendOptions{
		Tenant: "demo", To: "0712345678", Template: "otp_verify",
		Vars: map[string]any{"code": "123456"}, IdempotencyKey: "idem-demo-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := c.Send(ctx, kn.SendOptions{
		Tenant: "demo", To: "0712345678", Template: "otp_verify",
		Vars: map[string]any{"code": "123456"}, IdempotencyKey: "idem-demo-1",
	})
	if err != nil || repeat.ID != again.ID {
		t.Fatalf("idempotency mismatch: %s vs %s (%v)", again.ID, repeat.ID, err)
	}

	ver, err := c.VerifyAudit(ctx, "demo")
	if err != nil || !ver.Valid || ver.EntryCount == 0 {
		t.Fatalf("audit chain: %+v err=%v", ver, err)
	}

	rec := httptest.NewRecorder()
	c.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/health", nil))
	var health map[string]string
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &health) != nil || health["status"] != "ok" {
		t.Fatalf("Handler health: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDefaultSendAndReset(t *testing.T) {
	if err := kn.ResetDefault(); err != nil {
		t.Fatal(err)
	}
	msg, err := kn.Send(context.Background(), "0712345678", "Hello from package")
	if err != nil || msg.Status != kn.StatusSent {
		t.Fatalf("package Send = %+v, %v", msg, err)
	}
	if err := kn.ResetDefault(); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentIdempotency(t *testing.T) {
	ctx := context.Background()
	c, err := kn.New(kn.WithTemplates("demo"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	mock := c.Hub().Mocks[kn.ChannelSMS]
	before := mock.SentCount()

	var wg sync.WaitGroup
	ids := make(chan string, 24)
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := c.Send(ctx, kn.SendOptions{
				Tenant: "demo", To: "0712345678", Body: "once",
				IdempotencyKey: "concurrent-key",
			})
			if err != nil {
				ids <- "ERR:" + err.Error()
				return
			}
			ids <- m.ID
		}()
	}
	wg.Wait()
	close(ids)

	first := ""
	for id := range ids {
		if strings.HasPrefix(id, "ERR:") {
			t.Fatalf("concurrent send failed: %s", id)
		}
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatalf("idempotency key produced multiple messages: %s and %s", first, id)
		}
	}
	if got := mock.SentCount() - before; got != 1 {
		t.Fatalf("expected exactly 1 provider dispatch, got %d", got)
	}
}

func TestClientWithSQLAndDialectAlias(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "notify.db")
	c, err := kn.New(kn.WithSQL("sqlite3", dsn), kn.WithTemplates("sql-tenant"))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := c.Send(ctx, kn.SendOptions{Tenant: "sql-tenant", To: "0712345678", Body: "persisted"})
	if err != nil {
		t.Fatal(err)
	}
	head, err := c.VerifyAudit(ctx, "sql-tenant")
	if err != nil || !head.Valid {
		t.Fatalf("audit: %+v %v", head, err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}

	c2, err := kn.New(kn.WithSQL("sqlite", dsn))
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	got, err := c2.Store().GetMessage(ctx, "sql-tenant", msg.ID)
	if err != nil || got.Body != "persisted" {
		t.Fatalf("reopened message: %+v %v", got, err)
	}
}

func TestOptOutHelpers(t *testing.T) {
	ctx := context.Background()
	c, err := kn.New()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.RecordOptOut(ctx, "+254712345678", "TOKA"); err != nil {
		t.Fatal(err)
	}
	opted, err := c.IsOptedOut(ctx, "+254712345678")
	if err != nil || !opted {
		t.Fatalf("IsOptedOut = %v %v", opted, err)
	}
	if _, err := c.Send(ctx, kn.SendOptions{To: "0712345678", Category: kn.CategoryMarketing, Body: "Promo"}); err == nil {
		t.Fatal("expected marketing send to be blocked after opt-out")
	}
}
