package templates

import (
	"context"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
)

func TestSMSSegmentsForExtendedCharactersAndEmoji(t *testing.T) {
	for _, tc := range []struct {
		text     string
		segments int
		encoding string
	}{
		{strings.Repeat("é", 160), 1, "GSM-7"},
		{strings.Repeat("€", 80), 1, "GSM-7"},
		{strings.Repeat("€", 153), 3, "GSM-7"},
		{strings.Repeat("🙂", 35), 1, "UCS-2"},
		{strings.Repeat("🙂", 67), 3, "UCS-2"},
	} {
		if got, encoding, _ := CalculateSMSSegments(tc.text); got != tc.segments || encoding != tc.encoding {
			t.Errorf("segment result = %d %s, want %d %s", got, encoding, tc.segments, tc.encoding)
		}
	}
}

func TestBilingualRenderAndSegments(t *testing.T) {
	ctx := context.Background()
	reg := NewRegistry(nosql.NewMemoryStore())
	if err := reg.SeedDefaults(ctx, "gck"); err != nil {
		t.Fatal(err)
	}

	subjSW, bodySW, usedLoc, _, err := reg.Render(ctx, "gck", "appointment_reminder", "sw", map[string]any{
		"patient_name":   "Jane",
		"caregiver_name": "Nurse Grace",
		"visit_time":     "14:00 EAT",
	})
	if err != nil {
		t.Fatal(err)
	}
	if usedLoc != "sw" || !strings.Contains(bodySW, "mlezi Nurse Grace") || subjSW == "" {
		t.Fatalf("unexpected sw render: loc=%s subj=%q body=%q", usedLoc, subjSW, bodySW)
	}

	// Fallback from fr -> en
	_, bodyEN, fbLoc, _, err := reg.Render(ctx, "gck", "otp_verify", "fr", map[string]any{"code": "482910"})
	if err != nil || fbLoc != "en" || !strings.Contains(bodyEN, "482910") {
		t.Fatalf("expected fallback to 'en', got loc=%s body=%q err=%v", fbLoc, bodyEN, err)
	}

	segs1, enc1, _ := CalculateSMSSegments("Short GSM text")
	if segs1 != 1 || enc1 != "GSM-7" {
		t.Fatalf("unexpected GSM segments: %d %s", segs1, enc1)
	}
	segsU, encU, _ := CalculateSMSSegments("Hello 😊")
	if encU != "UCS-2" || segsU != 1 {
		t.Fatalf("unexpected UCS-2 detection: %d %s", segsU, encU)
	}
}
