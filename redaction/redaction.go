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
	reKRAPIN  = regexp.MustCompile(`(?i)\b[AP]\d{9}[A-Z]\b`)
	reKenID   = regexp.MustCompile(`\b\d{8}\b`)
	reJWT     = regexp.MustCompile(`eyJ[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+`)
	reBearer  = regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._\-]+`)
)

// sensitiveKeys is matched against a normalized key: lower-cased with all
// punctuation removed, so "API-Key", "apiKey" and "api_key" are all covered.
var sensitiveKeys = map[string]bool{
	"otp": true, "pin": true, "krapin": true, "password": true, "passphrase": true,
	"token": true, "accesstoken": true, "refreshtoken": true, "idtoken": true,
	"secret": true, "appsecret": true, "webhooksecret": true, "authorization": true,
	"auth": true, "apikey": true, "clientsecret": true, "nationalid": true,
	"idnumber": true, "id": true, "phone": true, "phonenumber": true, "mobile": true,
	"msisdn": true, "email": true, "emailaddress": true, "name": true,
	"fullname": true, "firstname": true, "lastname": true, "patientname": true,
	"diagnosis": true, "body": true, "text": true, "message": true, "recipient": true,
	"address": true, "cardnumber": true, "cvv": true, "accountnumber": true,
	"dateofbirth": true, "dob": true,
}

func normalizeKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(k)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// RedactString masks inline emails, Kenyan phones, KRA PINs, 8-digit national
// IDs, bearer tokens and JWTs.
func RedactString(s string) string {
	out := reJWT.ReplaceAllString(s, "[REDACTED_TOKEN]")
	out = reBearer.ReplaceAllString(out, "${1}[REDACTED]")
	out = reEmail.ReplaceAllString(out, "[REDACTED_EMAIL]")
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
	case map[string]string:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if sensitiveKeys[normalizeKey(k)] {
				out[k] = "[REDACTED]"
				continue
			}
			out[k] = RedactString(val)
		}
		return out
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
	case []map[string]any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = RedactMap(item)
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
		if sensitiveKeys[normalizeKey(k)] {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = RedactValue(v)
	}
	return out
}
