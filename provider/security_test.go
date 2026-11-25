package provider

import (
	"strings"
	"testing"
)

func TestSharedSecretFailsClosed(t *testing.T) {
	body := []byte(`{"event":"delivered"}`)
	sig := SignSharedSecret("topsecret", body)
	if !VerifySharedSecret("topsecret", body, sig) {
		t.Fatal("valid signature rejected")
	}
	if VerifySharedSecret("topsecret", body, "sha256=deadbeef") {
		t.Fatal("invalid signature accepted")
	}
	if VerifySharedSecret("", body, sig) {
		t.Fatal("empty secret must fail closed")
	}
	// Comma-separated signatures (as sent by some gateways) are accepted.
	if !VerifySharedSecret("topsecret", body, "sha256=bad, "+sig) {
		t.Fatal("comma-separated signature rejected")
	}
}

func TestSafeHTTPErrorRedactsAndTruncates(t *testing.T) {
	raw := []byte(`failed for 0712345678 jane@example.co.ke apiKey=supersecret ` + strings.Repeat("x", 500))
	err := safeHTTPError("relay", 502, raw)
	msg := err.Error()
	if strings.Contains(msg, "0712345678") || strings.Contains(msg, "jane@example.co.ke") {
		t.Fatalf("PII in upstream error: %s", msg)
	}
	if len(msg) > 340 || !strings.Contains(msg, "truncated") {
		t.Fatalf("error not truncated: %d bytes: %s", len(msg), msg)
	}
}

func TestReadResponseBoundsMemory(t *testing.T) {
	if _, err := readResponse(strings.NewReader(strings.Repeat("x", MaxResponseBytes+10))); err == nil {
		t.Fatal("expected oversized upstream body to be rejected")
	}
	raw, err := readResponse(strings.NewReader("small"))
	if err != nil || string(raw) != "small" {
		t.Fatalf("readResponse: %q %v", raw, err)
	}
}
