package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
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
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	want := mac.Sum(nil)
	for part := range strings.SplitSeq(header, ",") {
		sig := strings.TrimPrefix(strings.TrimSpace(part), "sha256=")
		if len(sig) != hex.EncodedLen(sha256.Size) {
			continue
		}
		var got [sha256.Size]byte
		if _, err := hex.Decode(got[:], []byte(sig)); err == nil && hmac.Equal(got[:], want) {
			return true
		}
	}
	return false
}

func newHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	addr, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "http" && (addr.Unmap().IsLoopback() || strings.EqualFold(u.Hostname(), "localhost"))
}

func newHTTPRequest(ctx context.Context, method, endpoint string, body io.Reader) (*http.Request, error) {
	if !validEndpoint(endpoint) {
		return nil, fmt.Errorf("provider endpoint must use HTTPS or loopback HTTP and have no URL credentials")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return http.NewRequestWithContext(ctx, method, endpoint, body)
}

// validHeaderField reports whether name is a syntactically valid HTTP header
// name and value carries no CR/LF (header injection). Used to reject
// misconfigured custom headers at construction time.
func validHeaderField(name, value string) bool {
	if name == "" || strings.ContainsAny(value, "\r\n") {
		return false
	}
	for _, r := range name {
		if !isTokenChar(r) {
			return false
		}
	}
	return true
}

func isTokenChar(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	switch r {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return false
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
