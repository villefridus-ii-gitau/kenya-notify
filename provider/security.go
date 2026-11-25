package provider

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/kenya-notify/kenya-notify/redaction"
)

// MaxResponseBytes bounds the amount of data read from an upstream provider
// response or webhook error body. This prevents a hostile or broken upstream
// from exhausting process memory.
const MaxResponseBytes = 1 << 20 // 1 MiB

// VerifySharedSecret verifies a "sha256=<hex>" HMAC-SHA256 signature in
// constant time. A non-empty secret is mandatory: an unset secret must never
// silently disable authentication (fail closed).
func VerifySharedSecret(secret string, body []byte, header string) bool {
	if secret == "" {
		return false
	}
	hexSig := strings.TrimSpace(header)
	if i := strings.IndexByte(hexSig, ','); i >= 0 { // tolerate comma-separated sigs
		for _, part := range strings.Split(hexSig, ",") {
			if VerifySharedSecret(secret, body, part) {
				return true
			}
		}
		return false
	}
	hexSig = strings.TrimPrefix(hexSig, "sha256=")
	if hexSig == "" {
		return false
	}
	got, err := hex.DecodeString(hexSig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// SignSharedSecret computes a "sha256=<hex>" HMAC-SHA256 signature.
func SignSharedSecret(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// readResponse reads at most MaxResponseBytes+1 bytes from r. It reports an
// error when the limit is exceeded so callers never buffer an unbounded body.
func readResponse(r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxResponseBytes {
		return nil, fmt.Errorf("upstream response exceeds %d bytes", MaxResponseBytes)
	}
	return raw, nil
}

// safeHTTPError builds a provider error without echoing raw upstream bodies,
// which may contain recipient PII or credentials. Output is redacted, collapsed
// to one line and truncated.
func safeHTTPError(name string, status int, body []byte) error {
	msg := redaction.RedactString(string(body))
	msg = strings.Join(strings.Fields(msg), " ")
	const max = 256
	if len(msg) > max {
		msg = msg[:max] + "...(truncated)"
	}
	return fmt.Errorf("%s HTTP %d: %s", name, status, msg)
}
