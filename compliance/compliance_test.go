package compliance

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/audit"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
)

func TestKenyaComplianceOptOutAndQuietHours(t *testing.T) {
	ctx := context.Background()
	st := nosql.NewMemoryStore()
	aud := audit.NewLogger(st)
	g := NewGuard(st, aud, 10)

	// Swahili & English STOP keyword detection
	for _, kw := range []string{"STOP", "toka", "SIMAMA please", "unsubscribe"} {
		if ok, _ := IsStopKeyword(kw); !ok {
			t.Fatalf("expected %q recognized as STOP keyword", kw)
		}
	}

	// 22:30 EAT (19:30 UTC) is quiet hours -> blocks without defer, defers to 07:00 EAT with defer=true
	night := time.Date(2026, 11, 24, 22, 30, 0, 0, EastAfricaTime)
	if !IsQuietHoursEAT(night) {
		t.Fatalf("expected 22:30 EAT to be quiet hours")
	}
	if _, err := g.CheckSend(ctx, "gck", "+254712345678", store.ChannelSMS, store.CategoryMarketing, night, false); !errors.Is(err, ErrQuietHoursBlocked) {
		t.Fatalf("expected ErrQuietHoursBlocked, got %v", err)
	}
	deferTo, err := g.CheckSend(ctx, "gck", "+254712345678", store.ChannelSMS, store.CategoryMarketing, night, true)
	if err != nil || deferTo == nil || deferTo.In(EastAfricaTime).Hour() != 7 {
		t.Fatalf("expected deferral to 07:00 EAT, got %v err=%v", deferTo, err)
	}

	// DPA §37 channel-specific opt-out blocks marketing/service, allows emergency & OTP transactional
	if _, err := g.RecordOptOut(ctx, "gck", "+254712345678", "sms", "TOKA", "SMS opt-out"); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 24, 10, 0, 0, 0, EastAfricaTime)
	if _, err := g.CheckSend(ctx, "gck", "+254712345678", store.ChannelSMS, store.CategoryMarketing, day, false); !errors.Is(err, ErrRecipientOptedOut) {
		t.Fatalf("expected ErrRecipientOptedOut for marketing, got %v", err)
	}
	if _, err := g.CheckSend(ctx, "gck", "+254712345678", store.ChannelSMS, store.CategoryEmergency, day, false); err != nil {
		t.Fatalf("emergency alert should bypass SMS marketing opt-out, got %v", err)
	}
}
