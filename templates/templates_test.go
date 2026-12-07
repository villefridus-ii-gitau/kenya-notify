package templates

import (
	"context"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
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

func TestMisuseTemplates(t *testing.T) {
	ctx := context.Background()
	reg := NewRegistry(nosql.NewMemoryStore())
	if err := reg.SeedDefaults(ctx, "gck"); err != nil {
		t.Fatal(err)
	}
	// Missing/typoed variable must error, never render "<no value>".
	if _, _, _, _, err := reg.Render(ctx, "gck", "otp_verify", "en", map[string]any{"cod": "1"}); err == nil || !strings.Contains(err.Error(), "cod") {
		t.Fatalf("missing var: err=%v", err)
	}
	// Locale aliases and regional tags resolve to en/sw.
	for loc, want := range map[string]string{"english": "en", "en-US": "en", "en_US": "en", "swahili": "sw", "SW-KE": "sw", "kiswahili": "sw"} {
		_, _, used, _, err := reg.Render(ctx, "gck", "otp_verify", loc, map[string]any{"code": "42"})
		if err != nil || used != want {
			t.Fatalf("locale %q: used=%q err=%v want %q", loc, used, err, want)
		}
	}
	// Template codes are matched case-insensitively; tenant is trimmed.
	if _, _, _, _, err := reg.Render(ctx, " gck ", "OTP_VERIFY ", "en", map[string]any{"code": "42"}); err != nil {
		t.Fatalf("uppercase code / padded tenant render: %v", err)
	}
	// Broken syntax is rejected at save time.
	if _, err := reg.Upsert(ctx, &store.Template{TenantID: "gck", Code: "broken", Bodies: map[string]string{"en": "Hi {{.name}"}}); err == nil {
		t.Fatal("expected parse error at upsert")
	}
	// Category typo hints; locale keys normalized.
	if _, err := reg.Upsert(ctx, &store.Template{TenantID: "gck", Code: "x1", Category: "marketng", Bodies: map[string]string{"en": "Hi"}}); err == nil || !strings.Contains(err.Error(), "marketing") {
		t.Fatalf("category typo: err=%v", err)
	}
	saved, err := reg.Upsert(ctx, &store.Template{
		TenantID: "gck", Code: "Promo_Template", Category: "MARKETING",
		Bodies:   map[string]string{"ENGLISH": "Hello {{.name}}", "swahili": "Habari {{.name}}"},
		Subjects: map[string]string{"en-US": "Offer"},
	})
	if err != nil {
		t.Fatalf("normalized upsert: %v", err)
	}
	if saved.Code != "promo_template" || saved.Category != store.CategoryMarketing || saved.Bodies["en"] == "" || saved.Subjects["en"] == "" {
		t.Fatalf("not normalized: %+v", saved)
	}
	// Empty bodies and colliding locales are rejected.
	if _, err := reg.Upsert(ctx, &store.Template{TenantID: "gck", Code: "x2", Bodies: map[string]string{"en": "  "}}); err == nil {
		t.Fatal("expected empty body rejection")
	}
	if _, err := reg.Upsert(ctx, &store.Template{TenantID: "gck", Code: "x3", Bodies: map[string]string{"en": "A", "english": "B"}}); err == nil {
		t.Fatal("expected colliding locale rejection")
	}
	// Nil-safety.
	var nilReg *Registry
	if _, err := nilReg.Upsert(ctx, &store.Template{}); err == nil {
		t.Fatal("nil registry upsert should error")
	}
	if _, _, _, _, err := NewRegistry(nil).Render(ctx, "t", "c", "en", nil); err == nil {
		t.Fatal("nil store render should error")
	}
	if segs, _, cost := CalculateSMSSegments(""); segs != 0 || cost != 0 {
		t.Fatalf("empty segments = %d cost %v", segs, cost)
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
