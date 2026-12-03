package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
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
	err := httpFailure("relay", store.ChannelSMS, 502, raw)
	msg := err.Error()
	if strings.Contains(msg, "0712345678") || strings.Contains(msg, "jane@example.co.ke") {
		t.Fatalf("PII in upstream error: %s", msg)
	}
	if len(msg) > 340 || !strings.Contains(msg, "truncated") {
		t.Fatalf("error not truncated: %d bytes: %s", len(msg), msg)
	}
}

func TestProviderDoesNotFollowRedirects(t *testing.T) {
	var redirected atomic.Bool
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Store(true)
	}))
	defer destination.Close()
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer gateway.Close()
	p := NewEmailProvider(EmailConfig{
		From: "test@example.com", HTTPEndpoint: gateway.URL, APIKey: "test-key",
	})
	if _, err := p.Send(context.Background(), DispatchRequest{Recipient: "recipient@example.com", Body: "test"}); err == nil || redirected.Load() {
		t.Fatalf("redirect handling: %v, contacted redirect destination: %t", err, redirected.Load())
	}
	if validEndpoint("http://example.com/send") || !validEndpoint("https://example.com/send") {
		t.Fatal("wrong policy for remote provider URLs")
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
