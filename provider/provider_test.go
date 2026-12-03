package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

func TestHTTPProvidersAndWebhooks(t *testing.T) {
	ctx := context.Background()

	// 1. Africa's Talking SMS + DLR webhook
	atSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("apiKey") != "at_key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"SMSMessageData": map[string]any{
				"Recipients": []map[string]any{
					{"statusCode": 101, "status": "Success", "messageId": "ATXid_991", "cost": "KES 0.80"},
				},
			},
		})
	}))
	defer atSrv.Close()

	at := NewAfricasTalkingSMS(AfricasTalkingConfig{Username: "sandbox", APIKey: "at_key", SenderID: "GCK", BaseURL: atSrv.URL})
	res, err := at.Send(ctx, DispatchRequest{MessageID: "m1", Channel: store.ChannelSMS, Recipient: "0712345678", Body: "Hello"})
	if err != nil || res.ProviderMessageID != "ATXid_991" {
		t.Fatalf("AT Send failed: %+v err=%v", res, err)
	}
	dlr := ParseAfricasTalkingWebhook(url.Values{"id": {"ATXid_991"}, "status": {"Delivered"}, "phoneNumber": {"+254712345678"}})
	if dlr.Status != store.StatusDelivered || dlr.ProviderMessageID != "ATXid_991" {
		t.Fatalf("AT DLR parse failed: %+v", dlr)
	}

	// 2. Safaricom SMS, WhatsApp Cloud + HMAC, Email HTTP, Push HTTP
	genericOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message_id": "ok_1",
			"messages":   []map[string]any{{"id": "wamid.123"}},
		})
	}))
	defer genericOK.Close()

	saf := NewSafaricomSMS(SafaricomSMSConfig{Endpoint: genericOK.URL, Token: "tok", SenderID: "GCK"})
	if r, err := saf.Send(ctx, DispatchRequest{MessageID: "m2", Recipient: "0712345678", Body: "Hi"}); err != nil || r.ProviderMessageID != "ok_1" {
		t.Fatalf("Safaricom Send: %+v err=%v", r, err)
	}

	wa := NewWhatsAppCloud(WhatsAppConfig{PhoneNumberID: "1001", AccessToken: "wa_tok", AppSecret: "sec", BaseURL: genericOK.URL})
	if r, err := wa.Send(ctx, DispatchRequest{MessageID: "m3", Recipient: "0712345678", Body: "Hi WA"}); err != nil || r.ProviderMessageID != "wamid.123" {
		t.Fatalf("WhatsApp Send: %+v err=%v", r, err)
	}
	sig := SignWhatsAppPayload("sec", []byte(`{"entry":[]}`))
	if !VerifyWhatsAppSignature("sec", []byte(`{"entry":[]}`), sig) || VerifyWhatsAppSignature("sec", []byte(`{"entry":[]}`), "sha256=deadbeef") {
		t.Fatalf("WhatsApp HMAC verify failed")
	}

	em := NewEmailProvider(EmailConfig{From: "noreply@gck.co.ke", HTTPEndpoint: genericOK.URL})
	if _, err := em.Send(ctx, DispatchRequest{MessageID: "m4", Recipient: "jane@example.ke", Subject: "Hi", Body: "Test"}); err != nil {
		t.Fatalf("Email Send failed: %v", err)
	}
	ps := NewPushProvider(PushConfig{Endpoint: genericOK.URL})
	if _, err := ps.Send(ctx, DispatchRequest{MessageID: "m5", Recipient: "fcm_tok_1", Subject: "Hi", Body: "Test"}); err != nil {
		t.Fatalf("Push Send failed: %v", err)
	}
}
