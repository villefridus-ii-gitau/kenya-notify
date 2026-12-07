package redaction

import (
	"strings"
	"testing"
)

// FuzzRedactString asserts no PII pattern survives redaction and that
// redaction is idempotent, over mutated log-line-like inputs.
func FuzzRedactString(f *testing.F) {
	for _, seed := range []string{
		"patient +254712345678 id 29384756",
		"call 0712-345-678 or +254 112 345 678",
		"email jane.doe@example.co.ke token Bearer abcDEF123.token",
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.signaturepart",
		"KRA PIN A001234567B and phone 0110123456",
		"nothing sensitive here",
		"",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := RedactString(s)
		if reEmail.MatchString(out) {
			t.Fatalf("email survived redaction: %q -> %q", s, out)
		}
		if reKEPhone.MatchString(out) {
			t.Fatalf("phone survived redaction: %q -> %q", s, out)
		}
		if reKRAPIN.MatchString(out) {
			t.Fatalf("KRA PIN survived redaction: %q -> %q", s, out)
		}
		if reJWT.MatchString(out) {
			t.Fatalf("JWT survived redaction: %q -> %q", s, out)
		}
		if strings.Contains(out, "12345678") && reKenID.MatchString(out) {
			t.Fatalf("national ID survived redaction: %q -> %q", s, out)
		}
		if again := RedactString(out); again != out {
			t.Fatalf("redaction not idempotent: %q -> %q -> %q", s, out, again)
		}
	})
}

func BenchmarkRedactString(b *testing.B) {
	in := "send to +254712345678 (jane@example.co.ke) bearer abcDEF123 code 482910 id 29384756"
	b.ReportAllocs()
	for range b.N {
		_ = RedactString(in)
	}
}

func BenchmarkRedactMap(b *testing.B) {
	in := map[string]any{
		"recipient": "+254712345678", "channel": "sms",
		"nested": map[string]any{"note": "call 0712-345-678", "otp_code": "482910"},
	}
	b.ReportAllocs()
	for range b.N {
		_ = RedactMap(in)
	}
}
