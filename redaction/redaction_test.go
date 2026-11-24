package redaction

import (
	"strings"
	"testing"
)

func TestKenyaNotifyPIIRedaction(t *testing.T) {
	in := map[string]any{
		"recipient": "Patient +254712345678 ID 29384756 KRA A001234567B",
		"otp":       "482910",
		"body":      "Your OTP code is 482910",
		"email":     "jane@example.ke",
		"nested": map[string]any{
			"channel": "sms",
			"note":    "Notify 0722112233 at dpo@gck.co.ke",
		},
	}
	out := RedactMap(in)
	if out["otp"] != "[REDACTED]" || out["body"] != "[REDACTED]" || out["email"] != "[REDACTED]" {
		t.Fatalf("expected sensitive keys redacted: %+v", out)
	}
	rec, _ := out["recipient"].(string)
	if strings.Contains(rec, "254712345678") || strings.Contains(rec, "29384756") || strings.Contains(rec, "A001234567B") {
		t.Fatalf("expected inline Kenya PII redacted, got %q", rec)
	}
	nested := out["nested"].(map[string]any)
	if nested["channel"] != "sms" || strings.Contains(nested["note"].(string), "0722112233") {
		t.Fatalf("unexpected nested redaction: %+v", nested)
	}
}
