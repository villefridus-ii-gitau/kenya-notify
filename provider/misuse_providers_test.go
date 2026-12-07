package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

func okServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"abc","messageId":"abc","status":true,"sid":"SM1"}`))
	}))
}

func TestMisuseProviderConstruction(t *testing.T) {
	// Email From must be a mailbox, checked at construction.
	if _, err := NewResendEmail(EmailServiceConfig{APIKey: "k", From: "noreply@"}); err == nil || !strings.Contains(err.Error(), "From") {
		t.Fatalf("bad From accepted: %v", err)
	}
	if _, err := NewResendEmail(EmailServiceConfig{APIKey: "k", From: "Acme <noreply@acme.co.ke>"}); err != nil {
		t.Fatalf("display-name From rejected: %v", err)
	}
	// SMTP address must be host:port with a real port.
	if _, err := NewSMTPEmail(EmailServiceConfig{From: "a@b.co", SMTPAddr: "smtp.example.com"}); err == nil || !strings.Contains(err.Error(), "host:port") {
		t.Fatalf("portless SMTPAddr accepted: %v", err)
	}
	if _, err := NewSMTPEmail(EmailServiceConfig{From: "a@b.co", SMTPAddr: "smtp.example.com:99999"}); err == nil {
		t.Fatal("bogus SMTP port accepted")
	}
	if _, err := NewSMTPEmail(EmailServiceConfig{From: "a@b.co", SMTPAddr: "smtp.example.com:587"}); err != nil {
		t.Fatalf("good SMTPAddr rejected: %v", err)
	}
	// HTTP email endpoint scheme.
	if _, err := NewHTTPEmail(EmailServiceConfig{From: "a@b.co", Endpoint: "gateway.local/send"}); err == nil {
		t.Fatal("scheme-less endpoint accepted")
	}
	// Twilio callback must be a public-looking URL.
	if _, err := NewTwilioSMS(TwilioConfig{AccountSID: "AC1", AuthToken: "t", From: "+254700000000", StatusCallback: "http://hooks.example.com/x"}); err == nil {
		t.Fatal("plain-http Twilio callback accepted")
	}
	// Generic email format typo must not silently become JSON.
	if _, err := NewGenericEmail(GenericEmailConfig{Name: "g", Endpoint: "https://example.com/send", Format: "from"}); err == nil || !strings.Contains(err.Error(), "format") {
		t.Fatalf("bad format accepted: %v", err)
	}
	// Header injection via custom headers is rejected.
	bad := "Bearer x\r\nInjected: 1"
	if _, err := NewGenericSMS(GenericSMSConfig{Name: "g", Endpoint: "https://example.com/sms", ToField: "to", MessageField: "m", Headers: map[string]string{"Authorization": bad}}); err == nil {
		t.Fatal("CRLF header accepted")
	}
	// Format/phone-format casing is normalized instead of rejected.
	if _, err := NewGenericSMS(GenericSMSConfig{Name: "g", Endpoint: "https://example.com/sms", ToField: "to", MessageField: "m", Format: "JSON", PhoneFormat: "MSISDN"}); err != nil {
		t.Fatalf("uppercase format rejected: %v", err)
	}
	// WhatsApp credential shape checks.
	for name, cfg := range map[string]WhatsAppConfig{
		"non-numeric phone id": {PhoneNumberID: "0712-345", AccessToken: "toktoktok"},
		"token with spaces":    {PhoneNumberID: "12345", AccessToken: "tok tok"},
		"base url with suffix": {PhoneNumberID: "12345", AccessToken: "toktoktok", BaseURL: "https://graph.facebook.com/v26.0/12345/messages"},
	} {
		if _, err := NewWhatsAppCloudValidated(cfg); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestMisuseProviderSendGuards(t *testing.T) {
	srv := okServer()
	defer srv.Close()
	ctx := context.Background()

	gs, err := NewGenericSMS(GenericSMSConfig{Name: "g", Endpoint: srv.URL, ToField: "to", MessageField: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gs.Send(ctx, DispatchRequest{Recipient: "0712345678", Body: "  "}); err == nil || !strings.Contains(err.Error(), "body") {
		t.Fatalf("empty SMS body: %v", err)
	}
	// Nil context must be usable (converted to Background centrally).
	//nolint:staticcheck // SA1012 intentional nil-context misuse test: providers must not panic
	res, err := gs.Send(nil, DispatchRequest{Recipient: "0712345678", Body: "hi"})
	if err != nil || res == nil {
		t.Fatalf("nil ctx send: %v", err)
	}

	ge, err := NewGenericEmail(GenericEmailConfig{Name: "e", Endpoint: srv.URL, Fields: map[string]any{"from": "a@b.co", "to": "{to}"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ge.Send(ctx, DispatchRequest{Recipient: "not-an-email", Body: "hi"}); err == nil {
		t.Fatal("invalid email recipient accepted by GenericEmail")
	}
	if _, err := ge.Send(ctx, DispatchRequest{Recipient: "a@@b.co", Body: "hi"}); err == nil {
		t.Fatal("double-@ recipient accepted by GenericEmail")
	}

	wa := NewWhatsAppCloud(WhatsAppConfig{PhoneNumberID: "12345", AccessToken: "toktoktok", BaseURL: srv.URL})
	if _, err := wa.SendWithOptions(ctx, DispatchRequest{Recipient: "0712345678", Body: "hi"}, WhatsAppSendOptions{Template: &WhatsAppTemplate{}}); err == nil || !strings.Contains(err.Error(), "template name") {
		t.Fatalf("empty template name fell through: %v", err)
	}
	if _, err := wa.SendWithOptions(ctx, DispatchRequest{Recipient: "0712345678", Body: "hi"}, WhatsAppSendOptions{Buttons: []string{"a", "b", "c", "d"}}); err == nil || !strings.Contains(err.Error(), "at most 3") {
		t.Fatalf("4 buttons silently truncated or accepted: %v", err)
	}
	if _, err := wa.SendWithOptions(ctx, DispatchRequest{Recipient: "0712345678", Body: "hi"}, WhatsAppSendOptions{Buttons: []string{strings.Repeat("x", 21)}}); err == nil {
		t.Fatal("over-long button label accepted")
	}
	if _, err := wa.Send(ctx, DispatchRequest{Recipient: "0712345678", Body: ""}); err == nil {
		t.Fatal("empty WhatsApp text accepted")
	}

	pp := NewPushProvider(PushConfig{Endpoint: srv.URL})
	if _, err := pp.Send(ctx, DispatchRequest{Body: "hi"}); err == nil {
		t.Fatal("empty push token accepted")
	}

	// Mock provider: nil receiver and cancelled context are errors, not panics.
	var nilMock *MockProvider
	if _, err := nilMock.Send(ctx, DispatchRequest{}); err == nil {
		t.Fatal("nil mock Send should error")
	}
	if nilMock.SentCount() != 0 || nilMock.Name() != "mock" {
		t.Fatal("nil mock accessors should be safe")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	mc := NewMockProvider(store.ChannelSMS, "m")
	if _, err := mc.Send(cancelled, DispatchRequest{Recipient: "0712345678", Body: "hi"}); err == nil {
		t.Fatal("cancelled-ctx mock send should fail")
	}
	_ = time.Now()
}
