package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/audit"
	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
	"github.com/villefridus-ii-gitau/kenya-notify/templates"
)

func TestNilContextIsSafe(t *testing.T) {
	st := nosql.NewMemoryStore()
	aud := audit.NewLogger(st)
	tpl := templates.NewRegistry(st)
	guard := compliance.NewGuard(st, aud, 0)
	eng := New(st, tpl, guard, aud, nil)
	eng.RegisterProvider(provider.NewMockProvider(store.ChannelSMS, "mock_sms"))

	//nolint:staticcheck // SA1012 intentional nil-context misuse test: the engine must not panic
	msg, err := eng.Send(nil, SendRequest{
		TenantID: "t", Recipient: "0712345678", Channel: store.ChannelSMS, Body: "hi",
	})
	if err != nil || msg.Status != store.StatusSent {
		t.Fatalf("nil ctx send: %+v err=%v", msg, err)
	}
	//nolint:staticcheck // SA1012 intentional nil-context misuse test: the engine must not panic
	if _, _, err := eng.IngestDeliveryReport(nil, "t", &provider.DeliveryReport{
		Provider: "mock_sms", ProviderMessageID: msg.ProviderMessageID, Status: store.StatusDelivered,
	}); err != nil {
		t.Fatalf("nil ctx DLR: %v", err)
	}
	//nolint:staticcheck // SA1012 intentional nil-context misuse test: the engine must not panic
	if _, err := eng.ProcessScheduled(nil, "t", time.Now()); err != nil {
		t.Fatalf("nil ctx scheduler: %v", err)
	}
}

type panicProvider struct{}

func (p *panicProvider) Name() string           { return "panicsms" }
func (p *panicProvider) Channel() store.Channel { return store.ChannelSMS }
func (p *panicProvider) Send(context.Context, provider.DispatchRequest) (*provider.DispatchResult, error) {
	panic("provider exploded")
}

type badChannelProvider struct{}

func (b *badChannelProvider) Name() string           { return "badchan" }
func (b *badChannelProvider) Channel() store.Channel { return "carrier_pigeon" }
func (b *badChannelProvider) Send(context.Context, provider.DispatchRequest) (*provider.DispatchResult, error) {
	return &provider.DispatchResult{}, nil
}

func TestMisuseEngineIsPanicProofAndHints(t *testing.T) {
	ctx := context.Background()
	st := nosql.NewMemoryStore()
	aud := audit.NewLogger(st)
	tpl := templates.NewRegistry(st)
	_ = tpl.SeedDefaults(ctx, "gck")
	guard := compliance.NewGuard(st, aud, 0)
	eng := New(st, tpl, guard, aud, nil)

	// A panicking provider becomes a failed attempt; the next provider wins.
	eng.RegisterProvider(&panicProvider{})
	eng.RegisterProvider(provider.NewMockProvider(store.ChannelSMS, "ok_sms"))
	msg, err := eng.Send(ctx, SendRequest{TenantID: "gck", Recipient: "0712345678", Body: "hi"})
	if err != nil || msg.Status != store.StatusSent || len(msg.Attempts) != 2 {
		t.Fatalf("panic provider fallback: %+v err=%v", msg, err)
	}

	// Bad-channel and typed-nil providers are ignored, not fatal.
	eng.RegisterProvider(&badChannelProvider{})
	var nilMock *provider.MockProvider
	eng.RegisterProvider(nilMock)

	// Nil engine / nil store never panic.
	var nilEng *Engine
	if _, err := nilEng.Send(ctx, SendRequest{}); err == nil {
		t.Fatal("nil engine send should error")
	}
	broken := New(nil, nil, nil, nil, nil)
	if _, err := broken.Send(ctx, SendRequest{TenantID: "gck", Recipient: "0712345678", Body: "hi"}); err == nil {
		t.Fatal("unconfigured engine send should error")
	}

	cases := []struct {
		name string
		req  SendRequest
		want string
	}{
		{"channel typo", SendRequest{TenantID: "gck", Recipient: "0712345678", Body: "hi", Channel: "smss"}, `did you mean "sms"`},
		{"fallback typo", SendRequest{TenantID: "gck", Recipient: "0712345678", Body: "hi", FallbackChannels: []store.Channel{"emial"}}, `did you mean "email"`},
		{"category typo", SendRequest{TenantID: "gck", Recipient: "0712345678", Body: "hi", Category: "marketng"}, `did you mean "marketing"`},
		{"tenant newline", SendRequest{TenantID: "gc\nk", Recipient: "0712345678", Body: "hi"}, "tenant_id"},
		{"push token spaces", SendRequest{TenantID: "gck", Recipient: "tok1 tok2", Channel: store.ChannelPush, Body: "hi"}, "push recipient"},
		{"template typo", SendRequest{TenantID: "gck", Recipient: "0712345678", TemplateCode: "otp_verfy", Vars: map[string]any{"code": "1"}}, "otp_verify"},
		{"body and template both", SendRequest{TenantID: "gck", Recipient: "0712345678", Body: "hi", TemplateCode: "otp_verify", Vars: map[string]any{"code": "1"}}, "not both"},
		{"zero schedule", SendRequest{TenantID: "gck", Recipient: "0712345678", Body: "hi", ScheduleAt: &time.Time{}}, "zero time"},
		{"chan metadata", SendRequest{TenantID: "gck", Recipient: "0712345678", Body: "hi", Metadata: map[string]any{"ch": make(chan int)}}, "metadata"},
		{"huge body", SendRequest{TenantID: "gck", Recipient: "0712345678", Body: strings.Repeat("x", (1<<20)+1)}, "exceeds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := eng.Send(ctx, tc.req); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want containing %q", err, tc.want)
			}
		})
	}

	// Locale spellings normalize before rendering.
	m, err := eng.Send(ctx, SendRequest{TenantID: "gck", Recipient: "0712345678", TemplateCode: "otp_verify", Locale: "swahili", Vars: map[string]any{"code": "42"}})
	if err != nil || m.Locale != "sw" || !strings.Contains(m.Body, "Nambari") {
		t.Fatalf("swahili locale: %+v err=%v", m, err)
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
		FallbackChannels: []store.Channel{store.ChannelSMS},
		Locale:           "sw", TemplateCode: "otp_verify", Vars: map[string]any{"code": "778899"}, IdempotencyKey: "otp-p1-1",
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

func TestIdempotencyValidatesOriginalRequestWithoutRenderingAgain(t *testing.T) {
	ctx := context.Background()
	st := nosql.NewMemoryStore()
	tpl := templates.NewRegistry(st)
	template := &store.Template{TenantID: "test", Code: "hello", Bodies: map[string]string{"en": "Hello {{.name}}"}}
	if _, err := tpl.Upsert(ctx, template); err != nil {
		t.Fatal(err)
	}
	eng := New(st, tpl, compliance.NewGuard(st, nil, 0), nil, nil)
	sms := provider.NewMockProvider(store.ChannelSMS, "sms")
	eng.RegisterProvider(sms)

	first := SendRequest{
		TenantID: "test", Recipient: "0712 345 678", TemplateCode: "hello",
		IdempotencyKey: "one-send", ActorID: "actor",
		Vars: map[string]any{"name": "Amina"},
	}
	msg, err := eng.Send(ctx, first)
	if err != nil || msg.Body != "Hello Amina" {
		t.Fatalf("initial send: %+v %v", msg, err)
	}
	template.Bodies["en"] = "Habari {{.name}}"
	if _, err := tpl.Upsert(ctx, template); err != nil {
		t.Fatal(err)
	}

	retry := first
	retry.IdempotencyKey, retry.Recipient, retry.Channel, retry.Locale, retry.ActorID = "one-send", "+254712345678", "SMS", "EN", "worker"
	replayed, err := eng.Send(ctx, retry)
	if err != nil || replayed.ID != msg.ID || replayed.Body != msg.Body {
		t.Fatalf("replay after template change: %+v %v", replayed, err)
	}
	retry.Vars = map[string]any{"name": "Jane"}
	if result, err := eng.Send(ctx, retry); !errors.Is(err, ErrIdempotencyConflict) || result != nil {
		t.Fatalf("reused key with changed payload: %+v %v", result, err)
	}
	if sms.SentCount() != 1 {
		t.Fatalf("expected one send, got %d", sms.SentCount())
	}

	legacy := &store.Message{ID: "msg_legacy", TenantID: "test", IdempotencyKey: " old-key "}
	if err := st.SaveMessage(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	retry.IdempotencyKey = legacy.IdempotencyKey
	if replayed, err := eng.Send(ctx, retry); err != nil || replayed.ID != legacy.ID {
		t.Fatalf("legacy replay: %+v %v", replayed, err)
	}
}

func TestScheduledDeliveryRechecksQuietHoursAndOptOuts(t *testing.T) {
	ctx := context.Background()
	st := nosql.NewMemoryStore()
	now := time.Date(2026, 11, 25, 18, 0, 0, 0, compliance.EastAfricaTime)
	guard := compliance.NewGuard(st, nil, 1)
	eng := New(st, templates.NewRegistry(st), guard, nil, func() time.Time { return now })
	sms := provider.NewMockProvider(store.ChannelSMS, "sms")
	eng.RegisterProvider(sms)
	due := now.Add(90 * time.Minute)
	msg, err := eng.Send(ctx, SendRequest{
		TenantID: "test", Recipient: "0712345678", Category: store.CategoryMarketing, Body: "Sale", ScheduleAt: &due,
	})
	if err != nil || msg.Status != store.StatusScheduled {
		t.Fatalf("schedule: %+v %v", msg, err)
	}
	if count, err := eng.ProcessScheduled(ctx, "test", due); err != nil || count != 0 {
		t.Fatalf("quiet hour dispatch: %d %v", count, err)
	}
	rescheduled, err := st.GetMessage(ctx, "test", msg.ID)
	want := time.Date(2026, 11, 26, 7, 0, 0, 0, compliance.EastAfricaTime)
	if err != nil || rescheduled.Status != store.StatusScheduled || !rescheduled.ScheduledFor.Equal(want) {
		t.Fatalf("quiet hours did not defer: %+v %v", rescheduled, err)
	}
	if _, err := guard.RecordOptOut(ctx, "test", "254712345678", "all", "STOP", ""); err != nil {
		t.Fatal(err)
	}
	if count, err := eng.ProcessScheduled(ctx, "test", want); err != nil || count != 0 {
		t.Fatalf("opted-out dispatch: %d %v", count, err)
	}
	blocked, err := st.GetMessage(ctx, "test", msg.ID)
	if err != nil || blocked.Status != store.StatusBlocked || sms.SentCount() != 0 {
		t.Fatalf("opt-out did not block scheduled delivery: %+v %v", blocked, err)
	}
}

func TestFallbackChecksActualRecipient(t *testing.T) {
	ctx := context.Background()
	st := nosql.NewMemoryStore()
	clk := func() time.Time { return time.Date(2026, 11, 25, 10, 0, 0, 0, compliance.EastAfricaTime) }
	guard := compliance.NewGuard(st, nil, 0)
	eng := New(st, templates.NewRegistry(st), guard, nil, clk)
	sms := provider.NewMockProvider(store.ChannelSMS, "sms")
	sms.FailNext = 1
	email := provider.NewMockProvider(store.ChannelEmail, "email")
	eng.RegisterProvider(sms)
	eng.RegisterProvider(email)
	if _, err := guard.RecordOptOut(ctx, "test", "recipient@example.com", "email", "STOP", ""); err != nil {
		t.Fatal(err)
	}
	msg, err := eng.Send(ctx, SendRequest{
		TenantID: "test", Recipient: "0712345678", Channel: store.ChannelSMS,
		FallbackChannels: []store.Channel{" Email ", store.ChannelEmail}, Body: "Sale", Category: store.CategoryMarketing,
		Metadata: map[string]any{"email": "Name <recipient@example.com>"},
	})
	if !errors.Is(err, compliance.ErrRecipientOptedOut) || msg == nil || email.SentCount() != 0 || len(msg.Attempts) != 2 {
		t.Fatalf("opted-out fallback: %+v %v", msg, err)
	}
}
