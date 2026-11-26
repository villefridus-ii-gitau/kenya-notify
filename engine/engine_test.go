package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kenya-notify/kenya-notify/audit"
	"github.com/kenya-notify/kenya-notify/compliance"
	"github.com/kenya-notify/kenya-notify/provider"
	"github.com/kenya-notify/kenya-notify/store"
	"github.com/kenya-notify/kenya-notify/store/nosql"
	"github.com/kenya-notify/kenya-notify/templates"
)

func TestNilContextIsSafe(t *testing.T) {
	st := nosql.NewMemoryStore()
	aud := audit.NewLogger(st)
	tpl := templates.NewRegistry(st)
	guard := compliance.NewGuard(st, aud, 0)
	eng := New(st, tpl, guard, aud, nil)
	eng.RegisterProvider(provider.NewMockProvider(store.ChannelSMS, "mock_sms"))

	msg, err := eng.Send(nil, SendRequest{
		TenantID: "t", Recipient: "0712345678", Channel: store.ChannelSMS, Body: "hi",
	})
	if err != nil || msg.Status != store.StatusSent {
		t.Fatalf("nil ctx send: %+v err=%v", msg, err)
	}
	if _, _, err := eng.IngestDeliveryReport(nil, "t", &provider.DeliveryReport{
		Provider: "mock_sms", ProviderMessageID: msg.ProviderMessageID, Status: store.StatusDelivered,
	}); err != nil {
		t.Fatalf("nil ctx DLR: %v", err)
	}
	if _, err := eng.ProcessScheduled(nil, "t", time.Now()); err != nil {
		t.Fatalf("nil ctx scheduler: %v", err)
	}
}

func TestFallbackIdempotencyQuietHoursAndStopWebhook(t *testing.T) {
	ctx := context.Background()
	st := nosql.NewMemoryStore()
	aud := audit.NewLogger(st)
	tpl := templates.NewRegistry(st)
	_ = tpl.SeedDefaults(ctx, "gck")

	now := time.Date(2026, 11, 24, 11, 0, 0, 0, compliance.EastAfricaTime)
	clk := func() time.Time { return now }

	guard := compliance.NewGuard(st, aud, 50)
	eng := New(st, tpl, guard, aud, clk)

	wa := provider.NewMockProvider(store.ChannelWhatsApp, "wa_mock")
	wa.FailNext = 1 // force first WhatsApp attempt to fail -> cascades to SMS
	sms := provider.NewMockProvider(store.ChannelSMS, "at_mock")
	eng.RegisterProvider(wa)
	eng.RegisterProvider(sms)

	// 1. WhatsApp failure falls back cleanly to SMS + idempotency prevents duplicate sends
	msg, err := eng.Send(ctx, SendRequest{
		TenantID: "gck", Recipient: "0712345678",
		Channel: store.ChannelWhatsApp, FallbackChannels: []store.Channel{store.ChannelSMS},
		Locale: "sw", TemplateCode: "otp_verify", Vars: map[string]any{"code": "778899"},
		IdempotencyKey: "otp-p1-1",
	})
	if err != nil {
		t.Fatalf("expected fallback to SMS to succeed, got %v", err)
	}
	if msg.ActiveChannel != store.ChannelSMS || len(msg.Attempts) != 2 {
		t.Fatalf("expected active=sms with 2 attempts, got channel=%s attempts=%d", msg.ActiveChannel, len(msg.Attempts))
	}

	dup, err := eng.Send(ctx, SendRequest{
		TenantID: "gck", Recipient: "0712345678", Channel: store.ChannelWhatsApp,
		TemplateCode: "otp_verify", Vars: map[string]any{"code": "778899"}, IdempotencyKey: "otp-p1-1",
	})
	if err != nil || dup.ID != msg.ID || sms.SentCount() != 1 {
		t.Fatalf("idempotency failed: dup=%s orig=%s sent=%d err=%v", dup.ID, msg.ID, sms.SentCount(), err)
	}

	// 2. Inbound TOKA webhook triggers DPA §37 opt-out blocking future marketing
	if _, opt, err := eng.IngestDeliveryReport(ctx, "gck", &provider.DeliveryReport{
		Provider: "at_mock", ProviderMessageID: msg.ProviderMessageID,
		Status: store.StatusDelivered, Recipient: "+254712345678", InboundText: "TOKA",
	}); err != nil || opt == nil || !opt.Active {
		t.Fatalf("expected opt-out created from TOKA, got opt=%+v err=%v", opt, err)
	}

	if _, err := eng.Send(ctx, SendRequest{
		TenantID: "gck", Recipient: "0712345678", Channel: store.ChannelSMS,
		Category: store.CategoryMarketing, Body: "Promo",
	}); !errors.Is(err, compliance.ErrRecipientOptedOut) {
		t.Fatalf("expected ErrRecipientOptedOut after TOKA, got %v", err)
	}

	// 3. Quiet hours defer -> scheduled -> ProcessScheduled dispatches at 07:00 EAT
	now = time.Date(2026, 11, 24, 22, 15, 0, 0, compliance.EastAfricaTime)
	sched, err := eng.Send(ctx, SendRequest{
		TenantID: "gck", Recipient: "0733998877", Channel: store.ChannelSMS,
		Category: store.CategoryMarketing, Body: "Wellness campaign", DeferOnQuietHours: true,
	})
	if err != nil || sched.Status != store.StatusScheduled {
		t.Fatalf("expected scheduled status during quiet hours, got %+v err=%v", sched, err)
	}
	cnt, err := eng.ProcessScheduled(ctx, "gck", sched.ScheduledFor.Add(time.Minute))
	if err != nil || cnt != 1 {
		t.Fatalf("expected 1 scheduled message dispatched, got %d err=%v", cnt, err)
	}
}
