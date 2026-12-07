// Package redaction recursively masks Kenya PII/PHI fields and telecom tokens
// before audit logging or diagnostics under Kenya DPA 2019 §§25 & 41.
package redaction

import (
	"regexp"
	"strings"
)

var (
	reEmail = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	// Separator-aware so formatted numbers ("0712-345-678", "+254 712 345 678",
	// "0712.345.678") are masked too, not just the contiguous form.
	reKEPhone = regexp.MustCompile(`(\+254|254|0)[\s.\-]?[71]\d{2}(?:[\s.\-]?\d{3}){2}\b`)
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
	"otpcode": true, "verificationcode": true, "confirmationcode": true, "otppin": true,
	"secretkey": true, "authkey": true, "accesskey": true, "signature": true, "signkey": true,
	"waid": true, "chatid": true, "deviceid": true, "sessionid": true,
}

// sensitiveKeySubstrings catch compound key names that an exact-match set
// would miss ("session_token", "api_secret", "client_secret_key", ...).
var sensitiveKeySubstrings = []string{"token", "secret", "password", "passphrase", "apikey", "privatekey", "credential"}

// isSensitiveKey reports whether a map key names a value that must never be
// stored in logs/audit details.
func isSensitiveKey(k string) bool {
	n := normalizeKey(k)
	if sensitiveKeys[n] {
		return true
	}
	for _, sub := range sensitiveKeySubstrings {
		if strings.Contains(n, sub) {
			return true
		}
	}
	return false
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
	out = replaceRepeated(reEmail, "[REDACTED_EMAIL]", out)
	out = replaceRepeated(reKEPhone, "[REDACTED_PHONE]", out)
	out = reKRAPIN.ReplaceAllString(out, "[REDACTED_KRA_PIN]")
	out = replaceRepeated(reKenID, "[REDACTED_ID]", out)
	return out
}

// replaceRepeated applies a replacement until the pattern no longer
// matches (capped). A single ReplaceAll pass is non-overlapping, so in a
// long digit string (or two numbers written back-to-back) redacting the
// first match can leave an overlapping second match in the remainder —
// found by fuzzing. Each pass strictly removes matched characters while
// the replacement text contains none of the pattern's digits/symbols, so
// this terminates; the cap is a belt-and-braces bound for adversarial
// megabyte-sized digit soup.
func replaceRepeated(re *regexp.Regexp, repl, s string) string {
	for range 32 {
		if !re.MatchString(s) {
			return s
		}
		s = re.ReplaceAllString(s, repl)
	}
	return s
}

// maxRedactDepth bounds recursion so a cyclic or absurdly nested value
// cannot overflow the stack.
const maxRedactDepth = 24

// RedactValue recursively redacts maps, slices, and strings.
func RedactValue(v any) any {
	return redactValue(v, 0)
}

func redactValue(v any, depth int) any {
	if depth > maxRedactDepth {
		return "[TRUNCATED]"
	}
	switch x := v.(type) {
	case map[string]any:
		return redactMap(x, depth)
	case map[string]string:
		return redactStringMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = redactValue(item, depth+1)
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
			out[i] = redactValue(item, depth+1)
		}
		return out
	case []map[string]string:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = redactStringMap(item)
		}
		return out
	case string:
		return RedactString(x)
	default:
		return v
	}
}

func redactStringMap(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, val := range m {
		if isSensitiveKey(k) {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = RedactString(val)
	}
	return out
}

// RedactMap returns a sanitized deep copy of m safe for immutable audit storage.
func RedactMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	return redactMap(m, 0)
}

func redactMap(m map[string]any, depth int) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if isSensitiveKey(k) {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = redactValue(v, depth+1)
	}
	return out
}
