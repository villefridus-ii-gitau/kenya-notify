// Package redaction recursively masks Kenya PII/PHI fields and telecom tokens
// before audit logging or diagnostics under Kenya DPA 2019 §§25 & 41.
package redaction

import (
	"regexp"
	"strings"
)

var (
	reEmail   = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reKEPhone = regexp.MustCompile(`(\+?254|0)(7|1)\d{8}\b`)
	reKRAPIN  = regexp.MustCompile(`\b[AP]\d{9}[A-Z]\b`)
	reKenID   = regexp.MustCompile(`\b\d{8}\b`)
)

var sensitiveKeys = map[string]bool{
	"otp": true, "pin": true, "password": true, "token": true, "secret": true,
	"api_key": true, "apikey": true, "authorization": true, "national_id": true,
	"id_number": true, "phone": true, "mobile": true, "email": true, "name": true,
	"full_name": true, "patient_name": true, "diagnosis": true, "body": true,
}

// RedactString masks inline emails, Kenyan phones, KRA PINs, and 8-digit national IDs.
func RedactString(s string) string {
	out := reEmail.ReplaceAllString(s, "[REDACTED_EMAIL]")
	out = reKEPhone.ReplaceAllString(out, "[REDACTED_PHONE]")
	out = reKRAPIN.ReplaceAllString(out, "[REDACTED_KRA_PIN]")
	out = reKenID.ReplaceAllString(out, "[REDACTED_ID]")
	return out
}

// RedactValue recursively redacts maps, slices, and strings.
func RedactValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return RedactMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = RedactValue(item)
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, item := range x {
			out[i] = RedactString(item)
		}
		return out
	case string:
		return RedactString(x)
	default:
		return v
	}
}

// RedactMap returns a sanitized deep copy of m safe for immutable audit storage.
func RedactMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if sensitiveKeys[strings.ToLower(strings.TrimSpace(k))] {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = RedactValue(v)
	}
	return out
}
