package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/api"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
)

func TestMisuseAPIValidation(t *testing.T) {
	hub, err := notify.New(notify.Config{AutoMigrate: true, SeedDefaultTemplates: true})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	srv := api.NewServer(hub)

	// Typoed JSON field names are reported by name, not dropped silently.
	rec := doRaw(srv, http.MethodPost, "/v1/messages", []byte(`{"tenant_id":"default","recipent":"0712345678","body":"hi"}`), nil)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "recipent") {
		t.Fatalf("typo field: %d %s", rec.Code, rec.Body.String())
	}
	// Wrong JSON type for a field names the field.
	rec = doRaw(srv, http.MethodPost, "/v1/phone/normalize", []byte(`{"phone":712345678}`), nil)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "phone") {
		t.Fatalf("wrong type: %d %s", rec.Code, rec.Body.String())
	}
	// Trailing second object is rejected.
	rec = doRaw(srv, http.MethodPost, "/v1/phone/normalize", []byte(`{"phone":"0712345678"} {"x":1}`), nil)
	if rec.Code != 400 {
		t.Fatalf("trailing object: %d %s", rec.Code, rec.Body.String())
	}
	// Typoed enum channel in a channel typo gets a suggestion now via engine.
	rec = doRaw(srv, http.MethodPost, "/v1/messages", []byte(`{"tenant_id":"default","recipient":"0712345678","channel":"smss","body":"hi"}`), nil)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "sms") {
		t.Fatalf("channel typo send: %d %s", rec.Code, rec.Body.String())
	}
	// Query-param typos are 400s with hints, not silent empty lists;
	// uppercase valid values are normalized.
	rec = doRaw(srv, http.MethodGet, "/v1/messages?channel=smss", nil, nil)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "did you mean") {
		t.Fatalf("query channel typo: %d %s", rec.Code, rec.Body.String())
	}
	rec = doRaw(srv, http.MethodGet, "/v1/messages?channel=SMS&status=SENT&category=TRANSACTIONAL", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("uppercase query values: %d %s", rec.Code, rec.Body.String())
	}
	rec = doRaw(srv, http.MethodGet, "/v1/messages?status=deliverd", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("status typo query: %d %s", rec.Code, rec.Body.String())
	}
	// Opt-out check: missing params are 400 (not 500); typo channel is 400.
	rec = doRaw(srv, http.MethodGet, "/v1/optouts/check", nil, nil)
	if rec.Code != 400 {
		t.Fatalf("optout check no params: %d %s", rec.Code, rec.Body.String())
	}
	rec = doRaw(srv, http.MethodGet, "/v1/optouts/check?tenant_id=default&recipient=0712345678&channel=smss", nil, nil)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "did you mean") {
		t.Fatalf("optout check typo channel: %d %s", rec.Code, rec.Body.String())
	}
	// Template render: missing template 404, missing var 422 (not 404).
	rec = doRaw(srv, http.MethodPost, "/v1/templates/render", []byte(`{"tenant_id":"default","code":"otp_verfy","vars":{"code":"1"}}`), nil)
	if rec.Code != 404 {
		t.Fatalf("missing template render: %d %s", rec.Code, rec.Body.String())
	}
	rec = doRaw(srv, http.MethodPost, "/v1/templates/render", []byte(`{"tenant_id":"default","code":"otp_verify","vars":{"cod":"1"}}`), nil)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "cod") {
		t.Fatalf("missing var render: %d %s", rec.Code, rec.Body.String())
	}
	// process-scheduled requires an explicit tenant.
	rec = doRaw(srv, http.MethodPost, "/v1/messages/process-scheduled", []byte(`{}`), nil)
	if rec.Code != 400 {
		t.Fatalf("process-scheduled without tenant: %d %s", rec.Code, rec.Body.String())
	}
	// A zero-value Server must not panic.
	var zero api.Server
	rec = httptest.NewRecorder()
	zero.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != 500 {
		t.Fatalf("zero server: %d", rec.Code)
	}
}

func TestMisuseGenericWebhookStatusTypo(t *testing.T) {
	hub, err := notify.New(notify.Config{WebhookSecrets: notify.WebhookSecrets{GenericSecret: "s3cr3t"}})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	srv := api.NewServer(hub)
	payload := []byte(`{"tenant_id":"default","provider":"x","provider_message_id":"m1","status":"deliverd"}`)
	rec := doRaw(srv, http.MethodPost, "/v1/webhooks/generic", payload, map[string]string{
		"X-Kenya-Notify-Signature": provider.SignSharedSecret("s3cr3t", payload),
	})
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "delivered") {
		t.Fatalf("generic webhook status typo: %d %s", rec.Code, rec.Body.String())
	}
	payload = []byte(`{"tenant_id":"default","provider":"x","provider_message_id":"m1","status":"delivered"}`)
	rec = doRaw(srv, http.MethodPost, "/v1/webhooks/generic", payload, map[string]string{
		"X-Kenya-Notify-Signature": provider.SignSharedSecret("s3cr3t", payload),
	})
	if rec.Code == 400 {
		t.Fatalf("valid generic webhook status rejected: %d %s", rec.Code, rec.Body.String())
	}
}
