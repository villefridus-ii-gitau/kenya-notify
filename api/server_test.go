package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/api"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
)

func doJSON(t *testing.T, h http.Handler, method, target string, payload any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if payload != nil {
		_ = json.NewEncoder(&buf).Encode(payload)
	}
	req := httptest.NewRequest(method, target, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestAPIServerMountAndWorkflows(t *testing.T) {
	hub, err := notify.New(notify.Config{AutoMigrate: true, SeedDefaultTemplates: true, SeedTenantID: "gck"})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()

	mux := http.NewServeMux()
	if _, err := api.Mount(mux, hub, api.MountOptions{Prefix: "/api/notify", WhatsAppSecret: "wa_sec", WebhookTenantID: "gck"}); err != nil {
		t.Fatal(err)
	}

	code, health := doJSON(t, mux, http.MethodGet, "/api/notify/health", nil)
	if code != 200 || health["status"] != "ok" {
		t.Fatalf("health: %d %+v", code, health)
	}
	code, typo := doJSON(t, mux, http.MethodGet, "/api/notify/v1/mesages", nil)
	if code != 404 || typo["suggestion"] == nil {
		t.Fatalf("expected smart 404 suggestion, got %d %+v", code, typo)
	}
	uiRec := httptest.NewRecorder()
	mux.ServeHTTP(uiRec, httptest.NewRequest(http.MethodGet, "/api/notify/ui/", nil))
	if uiRec.Code != 200 || !strings.Contains(uiRec.Body.String(), "Kenya Notify Studio") {
		t.Fatalf("UI failed: %d", uiRec.Code)
	}

	code, norm := doJSON(t, mux, http.MethodPost, "/api/notify/v1/phone/normalize", map[string]any{"phone": "0712345678"})
	if code != 200 || norm["e164"] != "+254712345678" {
		t.Fatalf("normalize: %d %+v", code, norm)
	}

	// Render pre-seeded Swahili template & send batch
	code, rnd := doJSON(t, mux, http.MethodPost, "/api/notify/v1/templates/render", map[string]any{
		"tenant_id": "gck", "code": "otp_verify", "locale": "sw", "vars": map[string]any{"code": "9988"},
	})
	if code != 200 || !strings.Contains(rnd["body"].(string), "9988") {
		t.Fatalf("render failed: %d %+v", code, rnd)
	}

	// WhatsApp webhook bad HMAC -> 401, good HMAC -> 200
	whPayload := []byte(`{"tenant_id":"gck","recipient":"+254733001122","text":"STOP"}`)
	badReq := httptest.NewRequest(http.MethodPost, "/api/notify/v1/webhooks/whatsapp", bytes.NewReader(whPayload))
	badReq.Header.Set("X-Hub-Signature-256", "sha256=bad")
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != 401 {
		t.Fatalf("expected 401 on invalid WA HMAC, got %d", badRec.Code)
	}

	goodReq := httptest.NewRequest(http.MethodPost, "/api/notify/v1/webhooks/whatsapp", bytes.NewReader(whPayload))
	goodReq.Header.Set("X-Hub-Signature-256", provider.SignWhatsAppPayload("wa_sec", whPayload))
	goodRec := httptest.NewRecorder()
	mux.ServeHTTP(goodRec, goodReq)
	if goodRec.Code != 200 {
		t.Fatalf("expected 200 on valid WA HMAC, got %d body=%s", goodRec.Code, goodRec.Body.String())
	}

	// Full verify run via HTTP
	code, rep := doJSON(t, mux, http.MethodPost, "/api/notify/v1/verify/run", map[string]any{"tenant_id": "runner-gck"})
	if code != 200 || rep["passed"] != true {
		t.Fatalf("verify/run failed: %d %+v", code, rep)
	}
}

func TestMountReturnsErrorsForConflictingAndInvalidPrefixes(t *testing.T) {
	hub, err := notify.New(notify.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/notify/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	for _, prefix := range []string{"/notify", "/{catchall...}", "/../notify", "/%6eotify", "//"} {
		if _, err := api.Mount(mux, hub, api.MountOptions{Prefix: prefix}); err == nil {
			t.Errorf("expected mount error for %q", prefix)
		}
	}
	code, _ := doJSON(t, mux, http.MethodGet, "/notify/health", nil)
	if code != http.StatusNoContent {
		t.Fatalf("host handler changed after rejected mount: %d", code)
	}
	if _, err := api.Mount(mux, hub, api.MountOptions{Prefix: "services/notifications/"}); err != nil {
		t.Fatal(err)
	}
	code, _ = doJSON(t, mux, http.MethodGet, "/services/notifications/health", nil)
	if code != http.StatusOK {
		t.Fatalf("valid embedded handler: %d", code)
	}
}
