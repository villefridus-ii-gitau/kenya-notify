package redaction

import (
	"strings"
	"testing"
)

func TestNormalizedSensitiveKeys(t *testing.T) {
	in := map[string]any{
		"API-Key": "secret_value", "apiKey": "secret_value", "access_token": "jwt",
		"NationalID": "12345678", "full_name": "Jane Wanjiku",
		"safe": "call 0712345678 or jane@example.co.ke",
	}
	out := RedactMap(in)
	for _, k := range []string{"API-Key", "apiKey", "access_token", "NationalID", "full_name"} {
		if out[k] != "[REDACTED]" {
			t.Fatalf("key %q not redacted: %v", k, out[k])
		}
	}
	got := out["safe"].(string)
	if strings.Contains(got, "0712345678") || strings.Contains(got, "jane@example.co.ke") {
		t.Fatalf("inline PII leaked: %q", got)
	}
	if in["API-Key"] != "secret_value" {
		t.Fatal("RedactMap mutated its input")
	}
}

func TestNestedRedaction(t *testing.T) {
	in := map[string]any{
		"nested": map[string]string{"phone": "0712345678", "note": "PIN 1234"},
		"list":   []any{map[string]any{"otp": "998877"}, "ID 12345678"},
	}
	out := RedactValue(in).(map[string]any)
	nested := out["nested"].(map[string]any)
	if nested["phone"] != "[REDACTED]" {
		t.Fatalf("nested map redaction failed: %+v", nested)
	}
	list := out["list"].([]any)
	if list[0].(map[string]any)["otp"] != "[REDACTED]" || !strings.Contains(list[1].(string), "[REDACTED_ID]") {
		t.Fatalf("slice redaction failed: %+v", list)
	}
}

func TestTokenRedaction(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.abcdefghij"
	out := RedactString("Authorization: Bearer " + jwt)
	if strings.Contains(out, jwt) || !strings.Contains(out, "[REDACTED_TOKEN]") {
		t.Fatalf("token leaked: %q", out)
	}
}
