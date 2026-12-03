package tests

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/api"
	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
	"github.com/villefridus-ii-gitau/kenya-notify/engine"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-notify/store/sql"
	_ "github.com/villefridus-ii-gitau/kenya-notify/store/sql/drivers"
	"github.com/villefridus-ii-gitau/kenya-notify/verify"
)

func TestFullScaleMultiDatabaseKenyaNotify(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	appDBPath := filepath.Join(tmp, "app_patients.db")
	auditDBPath := filepath.Join(tmp, "notify_audit.db")

	hostDB, err := stdsql.Open("sqlite", appDBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer hostDB.Close()
	if _, err := hostDB.ExecContext(ctx, `
		CREATE TABLE patients (id TEXT PRIMARY KEY, name TEXT, phone TEXT);
		CREATE TABLE caregivers (id TEXT PRIMARY KEY, name TEXT, phone TEXT);
		INSERT INTO patients VALUES ('P-1', 'Jane Wanjiku', '0712345678');
	`); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 11, 24, 14, 0, 0, 0, compliance.EastAfricaTime)
	wa := provider.NewMockProvider(store.ChannelWhatsApp, "wa_cloud")
	wa.FailNext = 2 // first 2 WhatsApp sends cascade to SMS
	sms := provider.NewMockProvider(store.ChannelSMS, "africastalking")
	eml := provider.NewMockProvider(store.ChannelEmail, "email_relay")
	psh := provider.NewMockProvider(store.ChannelPush, "fcm")

	hub, err := notify.New(notify.Config{
		SharedSQLDB:          hostDB,
		Dialect:              sqlstore.DialectSQLite,
		TablePrefix:          "kn_",
		AuditDBDialect:       sqlstore.DialectSQLite,
		AuditDBDSN:           auditDBPath,
		AutoMigrate:          true,
		SeedDefaultTemplates: true,
		SeedTenantID:         "nairobi-care",
		Providers:            []provider.Provider{wa, sms, eml, psh},
		Clock:                func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()

	tenant := "nairobi-care"

	// Seed 60 notifications across SMS, WhatsApp (+ fallback), Email, Push in en & sw
	for i := 0; i < 60; i++ {
		loc := "en"
		if i%2 == 1 {
			loc = "sw"
		}
		var req engine.SendRequest
		switch {
		case i < 20:
			req = engine.SendRequest{
				TenantID: tenant, Recipient: fmt.Sprintf("0712%06d", i),
				Channel: store.ChannelWhatsApp, FallbackChannels: []store.Channel{store.ChannelSMS},
				Locale: loc, TemplateCode: "appointment_reminder",
				Vars:           map[string]any{"patient_name": "Jane", "caregiver_name": "Grace", "visit_time": "15:00"},
				IdempotencyKey: fmt.Sprintf("idk-wa-%d", i),
			}
		case i < 40:
			req = engine.SendRequest{
				TenantID: tenant, Recipient: fmt.Sprintf("0733%06d", i),
				Channel: store.ChannelSMS, Locale: loc, TemplateCode: "otp_verify",
				Vars:           map[string]any{"code": fmt.Sprintf("%06d", 100000+i)},
				IdempotencyKey: fmt.Sprintf("idk-sms-%d", i),
			}
		case i < 50:
			req = engine.SendRequest{
				TenantID: tenant, Recipient: fmt.Sprintf("user%d@gck.co.ke", i),
				Channel: store.ChannelEmail, Locale: loc, Subject: "Receipt", Body: "Payment settled",
			}
		default:
			req = engine.SendRequest{
				TenantID: tenant, Recipient: fmt.Sprintf("fcm_token_%d", i),
				Channel: store.ChannelPush, Subject: "Shift", Body: "New care shift",
			}
		}
		msg, err := hub.Engine.Send(ctx, req)
		if err != nil {
			t.Fatalf("Send %d failed: %v", i, err)
		}
		if i < 2 && msg.ActiveChannel != store.ChannelSMS {
			t.Fatalf("expected WhatsApp outage fallback to SMS for i=%d, got %s", i, msg.ActiveChannel)
		}
	}

	// Inbound TOKA triggers DPA §37 opt-out
	_, opt, err := hub.Engine.IngestDeliveryReport(ctx, tenant, &provider.DeliveryReport{
		Provider: "africastalking", Recipient: "+254712000005", InboundText: "TOKA",
	})
	if err != nil || opt == nil {
		t.Fatalf("inbound TOKA opt-out failed: %+v err=%v", opt, err)
	}
	if _, err := hub.Engine.Send(ctx, engine.SendRequest{
		TenantID: tenant, Recipient: "0712000005", Channel: store.ChannelSMS,
		Category: store.CategoryMarketing, Body: "Promo",
	}); !errors.Is(err, compliance.ErrRecipientOptedOut) {
		t.Fatalf("expected ErrRecipientOptedOut, got %v", err)
	}

	// Verify audit chain & mount HTTP server + run verify.Runner
	audVer, err := hub.Audit.VerifyChain(ctx, tenant)
	if err != nil || !audVer.Valid || audVer.EntryCount < 60 {
		t.Fatalf("expected valid audit chain >= 60 entries, got %+v err=%v", audVer, err)
	}

	mux := http.NewServeMux()
	if _, err := api.Mount(mux, hub, api.MountOptions{Prefix: "/api/notify", HTTPBearerToken: "integration-token"}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(mux)
	defer ts.Close()

	rep, err := verify.NewRunner(verify.Options{
		BaseURL: ts.URL + "/api/notify", Hub: hub, TenantID: tenant, BearerToken: "integration-token",
	}).RunAll(ctx)
	if err != nil || !rep.Passed {
		t.Fatalf("verify runner failed: err=%v\n%s", err, rep.FormatText())
	}

	// Host table patients untouched
	var cnt int
	if err := hostDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM patients`).Scan(&cnt); err != nil || cnt != 1 {
		t.Fatalf("expected untouched patients table count=1, got %d err=%v", cnt, err)
	}

	// Tamper SQL in isolated audit DB -> VerifyChain detects it
	audSQL, err := stdsql.Open("sqlite", auditDBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer audSQL.Close()
	if _, err := audSQL.ExecContext(ctx, `UPDATE audit_audit_log SET payload = replace(payload, 'message.sent', 'forged') WHERE seq = 1`); err != nil {
		t.Fatal(err)
	}
	tampered, err := hub.Audit.VerifyChain(ctx, tenant)
	if err != nil || tampered.Valid {
		t.Fatalf("expected VerifyChain tamper detection, got %+v err=%v", tampered, err)
	}
}
