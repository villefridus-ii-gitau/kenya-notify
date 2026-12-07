package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/api"
	"github.com/villefridus-ii-gitau/kenya-notify/engine"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

func TestIdempotencyConflictAndPrivateFingerprint(t *testing.T) {
	hub, err := notify.New(notify.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	srv := api.NewServer(hub)
	send := func(body string) *httptest.ResponseRecorder {
		data, err := json.Marshal(engine.SendRequest{
			TenantID: "tenant", Recipient: "0712345678", Body: body, IdempotencyKey: "one-send",
		})
		if err != nil {
			t.Fatal(err)
		}
		return doRaw(srv, http.MethodPost, "/v1/messages", data, nil)
	}
	reply := send("original text")
	var msg store.Message
	if reply.Code != http.StatusCreated || json.Unmarshal(reply.Body.Bytes(), &msg) != nil || msg.ID == "" ||
		strings.Contains(reply.Body.String(), "idempotency_fingerprint") {
		t.Fatalf("original send: %d %s", reply.Code, reply.Body)
	}
	for _, target := range []string{
		"/v1/messages?tenant_id=tenant",
		"/v1/messages/" + msg.ID + "?tenant_id=tenant",
	} {
		reply = doRaw(srv, http.MethodGet, target, nil, nil)
		if reply.Code != http.StatusOK || strings.Contains(reply.Body.String(), "idempotency_fingerprint") {
			t.Fatalf("message lookup: %d %s", reply.Code, reply.Body)
		}
	}
	reply = send("changed text")
	if reply.Code != http.StatusConflict || strings.Contains(reply.Body.String(), "original text") {
		t.Fatalf("conflicting send: %d %s", reply.Code, reply.Body)
	}
	if hub.Mocks[store.ChannelSMS].SentCount() != 1 {
		t.Fatal("expected exactly one dispatch")
	}
}

func TestLiveAPIRequiresAuthorizationAndSandboxVerificationIsIsolated(t *testing.T) {
	sms := provider.NewMockProvider(store.ChannelSMS, "test_live_sms")
	hub, err := notify.New(notify.Config{Providers: []provider.Provider{sms}})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	path := "/v1/messages"
	send := []byte(`{"tenant_id":"test","recipient":"0712345678","body":"hello"}`)
	if rec := doRaw(api.NewServer(hub), http.MethodPost, path, send, nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("live API without an access control configuration: %d", rec.Code)
	}
	mux := http.NewServeMux()
	if _, err := api.Mount(mux, hub, api.MountOptions{Prefix: "/notify", HTTPBearerToken: "test-token"}); err != nil {
		t.Fatal(err)
	}
	if rec := doRaw(mux, http.MethodPost, "/notify"+path, send, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated send: %d %s", rec.Code, rec.Body.String())
	}
	authorized := map[string]string{"Authorization": "Bearer test-token"}
	if rec := doRaw(mux, http.MethodPost, "/notify"+path, send, authorized); rec.Code != http.StatusCreated {
		t.Fatalf("authenticated send: %d %s", rec.Code, rec.Body.String())
	}
	rec := doRaw(mux, http.MethodPost, "/notify/v1/verify/run", nil, authorized)
	var result struct{ Passed bool }
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &result) != nil || !result.Passed || sms.SentCount() != 1 {
		t.Fatalf("verification result: %d %s, live sends: %d", rec.Code, rec.Body.String(), sms.SentCount())
	}
	for _, path := range []string{"/notify/v1/webhooks/generic", "/notify/v1/webhooks/africastalking", "/notify/v1/webhooks/whatsapp"} {
		if rec := doRaw(mux, http.MethodPost, path, []byte("{}"), nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("callback with no configured secret: %s returned %d", path, rec.Code)
		}
	}
}

func TestJSONLimitsAndPagination(t *testing.T) {
	hub, err := notify.New(notify.Config{WebhookMaxBodyBytes: 128})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	srv := api.NewServer(hub)
	for _, path := range []string{"/v1/messages", "/v1/messages/process-scheduled", "/v1/verify/run"} {
		rec := doRaw(srv, http.MethodPost, path, []byte("{} {}"), nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("trailing JSON for %s: %d", path, rec.Code)
		}
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(bytes.Repeat([]byte{' '}, 129)))
	request.ContentLength = -1
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, request)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("streamed body limit: %d", rec.Code)
	}
	for _, body := range []string{"first", "second"} {
		requestBody, _ := json.Marshal(engine.SendRequest{TenantID: "test", Recipient: "0712345678", Body: body})
		if rec := doRaw(srv, http.MethodPost, "/v1/messages", requestBody, nil); rec.Code != http.StatusCreated {
			t.Fatalf("seed send: %d %s", rec.Code, rec.Body.String())
		}
	}
	var page struct {
		Messages   []*store.Message
		NextOffset int `json:"next_offset"`
	}
	// Both messages are created within the same clock tick on some
	// platforms (notably Windows), so the (created_at, id) ordering need
	// not match insertion order. The pagination contract is: exactly one
	// message per page, next_offset advances, pages are disjoint and
	// together cover both messages.
	rec = doRaw(srv, http.MethodGet, "/v1/messages?tenant_id=test&limit=1", nil, nil)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &page) != nil ||
		len(page.Messages) != 1 || page.NextOffset != 1 {
		t.Fatalf("first page: %d %s", rec.Code, rec.Body.String())
	}
	firstBody := page.Messages[0].Body
	if firstBody != "first" && firstBody != "second" {
		t.Fatalf("first page: unexpected body %q", firstBody)
	}
	page.NextOffset = 0
	page.Messages = nil
	rec = doRaw(srv, http.MethodGet, "/v1/messages?tenant_id=test&limit=1&offset=1", nil, nil)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &page) != nil ||
		len(page.Messages) != 1 || page.NextOffset != 0 {
		t.Fatalf("last page: %d %s", rec.Code, rec.Body.String())
	}
	other := "second"
	if firstBody == "second" {
		other = "first"
	}
	if page.Messages[0].Body != other {
		t.Fatalf("last page: want the other message %q after %q, got %q (%s)", other, firstBody, page.Messages[0].Body, rec.Body.String())
	}
}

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
			TenantID:             "gck",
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
	form := url.Values{"id": {"ATX_1"}, "text": {"STOP"}, "from": {"+254712345678"}}
	body := []byte(form.Encode())
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/africastalking?tenant_id=gck", body, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unsigned AT webhook, got %d %s", rec.Code, rec.Body.String())
	}
	sig := map[string]string{"X-Kenya-Notify-Signature": provider.SignSharedSecret("at_secret", body)}
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/africastalking?tenant_id=gck", body, sig); rec.Code != 200 {
		t.Fatalf("expected 200 for signed AT webhook, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := doRaw(srv, http.MethodPost, "/v1/webhooks/africastalking?tenant_id=other", body, sig); rec.Code != http.StatusBadRequest {
		t.Fatalf("callback tenant mismatch: %d %s", rec.Code, rec.Body.String())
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
			TenantID:          "gck",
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
	if rec := doRaw(srv, http.MethodGet, "/v1/webhooks/whatsapp?hub.mode=subscribe&hub.challenge=abc&hub.verify_token=verify-token", nil, nil); rec.Code != 200 || rec.Body.String() != "abc" {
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

func TestDeliveryReportsAreScopedAndMonotonic(t *testing.T) {
	ctx := context.Background()
	hub, err := notify.New(notify.Config{WebhookSecrets: notify.WebhookSecrets{GenericSecret: "test-secret"}})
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

	deliver := func(tenant, name string, status store.MessageStatus, want int) {
		t.Helper()
		body := []byte(`{"tenant_id":"` + tenant + `","provider":"` + name + `","provider_message_id":"` + msg.ProviderMessageID + `","status":"` + string(status) + `"}`)
		signature := map[string]string{"X-Kenya-Notify-Signature": provider.SignSharedSecret("test-secret", body)}
		rec := doRaw(srv, http.MethodPost, "/v1/webhooks/generic", body, signature)
		if rec.Code != want || (want == 200 && rec.Body.String() != "{\"accepted\":1}\n") {
			t.Fatalf("receipt acknowledgement: %d %s", rec.Code, rec.Body.String())
		}
	}
	deliver("tenant-b", msg.Provider, store.StatusDelivered, http.StatusServiceUnavailable)
	deliver("tenant-a", "unrelated-provider", store.StatusDelivered, http.StatusServiceUnavailable)
	stored, err := hub.Store.GetMessage(ctx, "tenant-a", msg.ID)
	if err != nil || stored.Status != store.StatusSent {
		t.Fatalf("cross-tenant webhook mutated message: %+v %v", stored, err)
	}

	deliver("tenant-a", msg.Provider, store.StatusRead, http.StatusOK)
	deliver("tenant-a", msg.Provider, store.StatusDelivered, http.StatusOK)
	deliver("tenant-a", msg.Provider, store.StatusFailed, http.StatusOK)
	stored, err = hub.Store.GetMessage(ctx, "tenant-a", msg.ID)
	if err != nil || stored.Status != store.StatusRead || stored.DeliveredAt == nil {
		t.Fatalf("receipt failed to advance or regressed: %+v %v", stored, err)
	}
}
