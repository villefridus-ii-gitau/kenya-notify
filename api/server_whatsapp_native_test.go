package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
)

func TestNativeWhatsAppWebhookIngestion(t *testing.T) {
	hub, err := notify.New(notify.Config{AutoMigrate: true, WebhookSecrets: notify.WebhookSecrets{WhatsAppAppSecret: "appsec"}})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	srv := NewServer(hub)

	raw := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"1","changes":[{"field":"messages","value":{
		"messaging_product":"whatsapp","metadata":{"display_phone_number":"254700000000","phone_number_id":"1001"},
		"contacts":[{"wa_id":"254712345678","profile":{"name":"Jane"}}],
		"messages":[{"from":"254712345678","id":"wamid.in","timestamp":"1700000000","type":"text","text":{"body":"STOP"}}]
	}}]}]}`)
	req := httptest.NewRequest(http.MethodPost, routesPathWebhookWhatsApp(), bytes.NewReader(raw))
	req.Header.Set("X-Hub-Signature-256", provider.SignWhatsAppPayload("appsec", raw))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body=%s", rec.Code, rec.Body.String())
	}
	opted, _, err := hub.Guard.IsOptedOut(context.Background(), "default", "254712345678", "all")
	if err != nil || !opted {
		t.Fatalf("STOP keyword did not record opt-out: opted=%v err=%v", opted, err)
	}
}

func routesPathWebhookWhatsApp() string { return "/v1/webhooks/whatsapp" }
