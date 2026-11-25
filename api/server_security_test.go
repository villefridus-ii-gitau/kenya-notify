package api_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kenya-notify/kenya-notify/api"
	"github.com/kenya-notify/kenya-notify/engine"
	"github.com/kenya-notify/kenya-notify/notify"
	"github.com/kenya-notify/kenya-notify/provider"
	"github.com/kenya-notify/kenya-notify/store"
)

func doRaw(h http.Handler, method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestWebhookSecretsBodyLimitAndHeaders(t *testing.T) {
	hub, err := notify.New(notify.Config{
		AutoMigrate: true, SeedDefaultTemplates: true, SeedTenantID: "gck",
		WebhookSecrets: notify.WebhookSecrets{
			AfricasTalkingSecret: "at_secret", GenericSecret: "gen_secret",
			WhatsAppAppSecret: "wa_secret", WhatsAppVerifyToken: "verify-token",
		},
		WebhookMaxBodyBytes: 256,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	srv := api.NewServer(hub)

	// Security headers are applied to every response.
	health := doRaw(srv, http.MethodGet, "/health", nil, nil)
	if health.Code != 200 || health.Header().Get("X-Content-Type-Options") != "nosniff" || health.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("security headers missing: %d %v", health.Code, health.Header())
	}

	// Africa's Talking: unsigned rejected, correctly signed accepted.
	form := url.Values{"id": {"ATX_1"}, "status": {"Delivered"}, "phoneNumber": {"+254712345678"}}
	body := []byte(form.Encode())
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/africastalking?tenant_id=gck", body, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unsigned AT webhook, got %d %s", rec.Code, rec.Body.String())
	}
	sig := map[string]string{"X-Kenya-Notify-Signature": provider.SignSharedSecret("at_secret", body)}
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/africastalking?tenant_id=gck", body, sig); rec.Code != 200 {
		t.Fatalf("expected 200 for signed AT webhook, got %d %s", rec.Code, rec.Body.String())
	}

	// Generic webhook: HMAC over exact raw bytes is required.
	jsonBody := []byte(`{"tenant_id":"gck","provider":"test","status":"delivered"}`)
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/generic", jsonBody, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unsigned generic webhook, got %d", rec.Code)
	}
	wrong := map[string]string{"X-Kenya-Notify-Signature": provider.SignSharedSecret("wrong", jsonBody)}
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/generic", jsonBody, wrong); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad HMAC, got %d", rec.Code)
	}
	good := map[string]string{"X-Kenya-Notify-Signature": provider.SignSharedSecret("gen_secret", jsonBody)}
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/generic", jsonBody, good); rec.Code != 200 {
		t.Fatalf("expected 200 for signed generic webhook, got %d %s", rec.Code, rec.Body.String())
	}

	// Oversized bodies are rejected before JSON parsing (413).
	huge := bytes.Repeat([]byte("x"), 512)
	hugeSig := map[string]string{"X-Kenya-Notify-Signature": provider.SignSharedSecret("gen_secret", huge)}
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/generic", huge, hugeSig); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized body, got %d", rec.Code)
	}
}

func TestWhatsAppVerifyTokenAndSignature(t *testing.T) {
	hub, err := notify.New(notify.Config{
		AutoMigrate: true,
		WebhookSecrets: notify.WebhookSecrets{
			WhatsAppAppSecret: "wa_secret", WhatsAppVerifyToken: "verify-token",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	srv := api.NewServer(hub)

	if rec := doRaw(srv, http.MethodGet, "/v1/webhooks/whatsapp?hub.challenge=abc&hub.verify_token=bad", nil, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bad verify token, got %d", rec.Code)
	}
	if rec := doRaw(srv, http.MethodGet, "/v1/webhooks/whatsapp?hub.challenge=abc&hub.verify_token=verify-token", nil, nil); rec.Code != 200 || rec.Body.String() != "abc" {
		t.Fatalf("expected challenge echo, got %d %q", rec.Code, rec.Body.String())
	}

	body := []byte(`{"tenant_id":"gck","text":"STOP"}`)
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/whatsapp", body, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unsigned WhatsApp webhook, got %d", rec.Code)
	}
	headers := map[string]string{"X-Hub-Signature-256": provider.SignWhatsAppPayload("wa_secret", body)}
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/whatsapp", body, headers); rec.Code != 200 {
		t.Fatalf("expected 200 for signed WhatsApp webhook, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestCrossTenantDeliveryReportRejected(t *testing.T) {
	ctx := context.Background()
	hub, err := notify.New(notify.Config{AutoMigrate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	srv := api.NewServer(hub)

	msg, err := hub.Engine.Send(ctx, engine.SendRequest{
		TenantID: "tenant-a", Recipient: "0712345678", Channel: store.ChannelSMS, Body: "hello",
	})
	if err != nil || msg.ProviderMessageID == "" {
		t.Fatalf("seed send failed: %+v %v", msg, err)
	}

	evil := []byte(`{"tenant_id":"tenant-b","provider":"mock_sms","provider_message_id":"` + msg.ProviderMessageID + `","status":"delivered"}`)
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/generic", evil, nil); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "another tenant") {
		t.Fatalf("expected cross-tenant rejection, got %d %s", rec.Code, rec.Body.String())
	}
	stored, err := hub.Store.GetMessage(ctx, "tenant-a", msg.ID)
	if err != nil || stored.Status != store.StatusSent {
		t.Fatalf("cross-tenant webhook mutated message: %+v %v", stored, err)
	}

	good := []byte(`{"tenant_id":"tenant-a","provider":"mock_sms","provider_message_id":"` + msg.ProviderMessageID + `","status":"delivered"}`)
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/generic", good, nil); rec.Code != 200 {
		t.Fatalf("expected owner webhook accepted, got %d %s", rec.Code, rec.Body.String())
	}
	stored, err = hub.Store.GetMessage(ctx, "tenant-a", msg.ID)
	if err != nil || stored.Status != store.StatusDelivered {
		t.Fatalf("owner webhook did not update message: %+v %v", stored, err)
	}
}
