package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

func TestKenyanSMSProviders(t *testing.T) {
	ctx := context.Background()

	t.Run("textsms", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["apikey"] != "key" || body["partnerID"] != "pid" || body["mobile"] != "254712345678" {
				t.Errorf("unexpected payload: %v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"responses": []any{map[string]any{
				"respose-code": 200, "response-description": "Success", "messageid": 8290842,
			}}})
		}))
		defer srv.Close()
		p, err := NewTextSMS(SMSConfig{APIKey: "key", PartnerID: "pid", SenderID: "GCK", Endpoint: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		res, err := p.Send(ctx, DispatchRequest{MessageID: "m1", Recipient: "0712345678", Body: "Habari"})
		if err != nil || res.ProviderMessageID != "8290842" {
			t.Fatalf("textsms: %+v err=%v", res, err)
		}
	})

	t.Run("textsms-rejection", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"responses": []any{map[string]any{
				"respose-code": 1006, "response-description": "Invalid credentials",
			}}})
		}))
		defer srv.Close()
		p, _ := NewTextSMS(SMSConfig{APIKey: "key", PartnerID: "pid", Endpoint: srv.URL})
		_, err := p.Send(ctx, DispatchRequest{MessageID: "m1", Recipient: "0712345678", Body: "Hi"})
		if CodeOf(err) != ErrAuthentication {
			t.Fatalf("expected ErrAuthentication, got %v", err)
		}
	})

	t.Run("statum", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, pass, ok := r.BasicAuth()
			if !ok || user != "ck" || pass != "cs" {
				t.Errorf("bad basic auth %q %q", user, pass)
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["phone_number"] != "254712345678" || body["sender_id"] != "Statum" {
				t.Errorf("unexpected payload: %v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status_code": 200, "description": "Operation successful.", "request_id": "uuid-1"})
		}))
		defer srv.Close()
		p, err := NewStatumSMS(SMSConfig{Username: "ck", Password: "cs", SenderID: "Statum", Endpoint: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		res, err := p.Send(ctx, DispatchRequest{MessageID: "m2", Recipient: "0712345678", Body: "OTP 1234"})
		if err != nil || res.ProviderMessageID != "uuid-1" {
			t.Fatalf("statum: %+v err=%v", res, err)
		}
	})

	t.Run("mobilesasa", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer mbs_token" {
				t.Errorf("bad auth header")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": true, "responseCode": "0200", "messageId": "mbs-1"})
		}))
		defer srv.Close()
		p, err := NewMobileSasaSMS(SMSConfig{APIKey: "mbs_token", SenderID: "MOBILE", Endpoint: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		res, err := p.Send(ctx, DispatchRequest{MessageID: "m3", Recipient: "0712345678", Body: "Hi"})
		if err != nil || res.ProviderMessageID != "mbs-1" {
			t.Fatalf("mobilesasa: %+v err=%v", res, err)
		}
	})

	t.Run("mspace", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("apikey") != "ms_key" {
				t.Errorf("missing apikey header")
			}
			_, _ = io.WriteString(w, `[{"messageId":"12345","status":"successful"}]`)
		}))
		defer srv.Close()
		p, err := NewMSpaceSMS(SMSConfig{APIKey: "ms_key", Username: "user", SenderID: "MSPACE", Endpoint: srv.URL})
		if err != nil {
			t.Fatal(err)
		}
		res, err := p.Send(ctx, DispatchRequest{MessageID: "m4", Recipient: "0712345678", Body: "Hi"})
		if err != nil || res.ProviderMessageID != "12345" {
			t.Fatalf("mspace: %+v err=%v", res, err)
		}
	})
}

func TestTwilioSMS(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "AC123" || pass != "tok" {
			t.Errorf("bad twilio auth")
		}
		_ = r.ParseForm()
		if r.Form.Get("To") != "+254712345678" || r.Form.Get("From") != "+12025550100" {
			t.Errorf("bad twilio form: %v", r.Form)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sid": "SM123", "status": "queued", "price": "-0.0079"})
	}))
	defer srv.Close()
	p, err := NewTwilioSMS(TwilioConfig{AccountSID: "AC123", AuthToken: "tok", From: "+12025550100", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Send(ctx, DispatchRequest{MessageID: "m1", Recipient: "0712345678", Body: "Hello"})
	if err != nil || res.ProviderMessageID != "SM123" || res.Cost != "-0.0079" {
		t.Fatalf("twilio: %+v err=%v", res, err)
	}
	rep := ParseTwilioWebhook(map[string][]string{
		"MessageSid": {"SM123"}, "MessageStatus": {"delivered"}, "To": {"+254712345678"},
	})
	if rep.Status != store.StatusDelivered || rep.Provider != "twilio" {
		t.Fatalf("twilio DLR: %+v", rep)
	}
	if _, err := NewTwilioSMS(TwilioConfig{}); CodeOf(err) != ErrInvalidConfig {
		t.Fatalf("expected invalid config, got %v", err)
	}
}

func TestEmailProviders(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		build  func(string) (Provider, error)
		verify func(*http.Request)
		reply  string
		id     string
	}{
		{
			name: "resend",
			build: func(url string) (Provider, error) {
				return NewResendEmail(EmailServiceConfig{APIKey: "re_key", From: "No Reply <noreply@acme.co.ke>", Endpoint: url})
			},
			verify: func(r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer re_key" {
					t.Error("resend: bad auth")
				}
				var b map[string]any
				_ = json.NewDecoder(r.Body).Decode(&b)
				to, _ := b["to"].([]any)
				if len(to) != 1 || to[0] != "jane@example.co.ke" {
					t.Errorf("resend: bad to %v", b)
				}
			},
			reply: `{"id":"em_1"}`, id: "em_1",
		},
		{
			name: "sendgrid",
			build: func(url string) (Provider, error) {
				return NewSendGridEmail(EmailServiceConfig{APIKey: "sg_key", From: "noreply@acme.co.ke", Endpoint: url})
			},
			verify: func(r *http.Request) {
				var b map[string]any
				_ = json.NewDecoder(r.Body).Decode(&b)
				p, _ := b["personalizations"].([]any)
				if len(p) == 0 {
					t.Errorf("sendgrid: missing personalizations: %v", b)
				}
			},
			reply: `{}`, id: "eml_m1",
		},
		{
			name: "zoho_mail",
			build: func(url string) (Provider, error) {
				return NewZohoEmail(EmailServiceConfig{APIKey: "zo_token", AccountID: "acc1", From: "noreply@acme.co.ke", Endpoint: url})
			},
			verify: func(r *http.Request) {
				if r.Header.Get("Authorization") != "Zoho-oauthtoken zo_token" {
					t.Error("zoho: bad auth")
				}
			},
			reply: `{"status":{"code":200},"data":{"messageId":"zo_1"}}`, id: "zo_1",
		},
		{
			name: "postmark",
			build: func(url string) (Provider, error) {
				return NewPostmarkEmail(EmailServiceConfig{APIKey: "pm_key", From: "noreply@acme.co.ke", Endpoint: url})
			},
			verify: func(r *http.Request) {
				if r.Header.Get("X-Postmark-Server-Token") != "pm_key" {
					t.Error("postmark: bad token")
				}
			},
			reply: `{"ErrorCode":0,"MessageID":"pm_1"}`, id: "pm_1",
		},
		{
			name: "mailgun",
			build: func(url string) (Provider, error) {
				return NewMailgunEmail(EmailServiceConfig{APIKey: "mg_key", Domain: "mg.acme.co.ke", From: "noreply@acme.co.ke", Endpoint: url})
			},
			verify: func(r *http.Request) {
				_ = r.ParseForm()
				if r.Form.Get("to") != "jane@example.co.ke" || r.Form.Get("subject") != "Hello" {
					t.Errorf("mailgun: bad form %v", r.Form)
				}
			},
			reply: `{"id":"mg_1"}`, id: "mg_1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				tc.verify(r)
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, tc.reply)
			}))
			defer srv.Close()
			p, err := tc.build(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			res, err := p.Send(ctx, DispatchRequest{MessageID: "m1", Recipient: "jane@example.co.ke", Subject: "Hello", Body: "Test"})
			if err != nil || res.ProviderMessageID != tc.id {
				t.Fatalf("%s: %+v err=%v", tc.name, res, err)
			}
		})
	}
}

func TestWhatsAppTemplatesAndWebhook(t *testing.T) {
	ctx := context.Background()
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, `{"messages":[{"id":"wamid.abc"}]}`)
	}))
	defer srv.Close()
	wa := NewWhatsAppCloud(WhatsAppConfig{PhoneNumberID: "1001", AccessToken: "tok", BaseURL: srv.URL})
	res, err := wa.SendTemplate(ctx, DispatchRequest{MessageID: "m1", Recipient: "0712345678", Body: "ignored"}, WhatsAppTemplate{
		Name: "order_confirmation", Language: "en", Parameters: []string{"Amina", "INV-9021"},
	})
	if err != nil || res.ProviderMessageID != "wamid.abc" {
		t.Fatalf("whatsapp template: %+v err=%v", res, err)
	}
	if got["type"] != "template" {
		t.Fatalf("expected template type, got %v", got["type"])
	}
	tpl, _ := got["template"].(map[string]any)
	if tpl["name"] != "order_confirmation" {
		t.Fatalf("unexpected template payload: %v", tpl)
	}

	raw := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"1","changes":[{"field":"messages","value":{
		"messaging_product":"whatsapp","metadata":{"display_phone_number":"254700000000","phone_number_id":"1001"},
		"contacts":[{"wa_id":"254712345678","profile":{"name":"Jane"}}],
		"messages":[{"from":"254712345678","id":"wamid.in","timestamp":"1700000000","type":"text","text":{"body":"STOP"}}],
		"statuses":[{"id":"wamid.abc","status":"delivered","timestamp":"1700000001","recipient_id":"254712345678"}]
	}}]}]}`)
	reports, err := ParseWhatsAppWebhook(raw)
	if err != nil || len(reports) != 2 {
		t.Fatalf("webhook reports: %d err=%v", len(reports), err)
	}
	if reports[0].Status != store.StatusDelivered || reports[0].ProviderMessageID != "wamid.abc" {
		t.Fatalf("bad DLR: %+v", reports[0])
	}
	if reports[1].InboundText != "STOP" || reports[1].Recipient != "254712345678" {
		t.Fatalf("bad inbound: %+v", reports[1])
	}
}

func TestProviderNameNormalizationAndSuggestions(t *testing.T) {
	cases := map[string]string{
		"Africa's Talking": "africastalking",
		"  TextSMS ":       "textsms",
		"WHATSAPP":         "whatsappcloud",
		"zoho":             "zohomail",
		"meta":             "whatsappcloud",
		"safaricom":        "safaricomsms",
	}
	for raw, want := range cases {
		if got := NormalizeProviderName(raw); got != want {
			t.Errorf("NormalizeProviderName(%q) = %q, want %q", raw, got, want)
		}
		if _, ok := LookupCatalog(raw); !ok {
			t.Errorf("LookupCatalog(%q) should resolve", raw)
		}
	}
	for raw, want := range map[string]string{"zoho": "zoho_mail", "safaricom": "safaricom_sms", "meta": "whatsapp_cloud"} {
		if got := CanonicalName(raw); got != want {
			t.Errorf("CanonicalName(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := SuggestProviderName("txtsms"); got != "textsms" {
		t.Errorf("suggest txtsms = %q", got)
	}
	if got := SuggestProviderName("resnd"); got != "resend" {
		t.Errorf("suggest resnd = %q", got)
	}
	if got := SuggestProviderName("completely-unrelated"); got != "" {
		t.Errorf("unexpected suggestion: %q", got)
	}
}

func TestResolveWhatsAppPhoneNumberID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer meta_key" {
			t.Error("missing Meta bearer token")
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"104591827364510","verified_name":"Acme"}]}`)
	}))
	defer srv.Close()
	id, err := ResolveWhatsAppPhoneNumberID(context.Background(), "meta_key", srv.URL)
	if err != nil || id != "104591827364510" {
		t.Fatalf("resolve phone number id: %q err=%v", id, err)
	}
}

func TestMisconfiguredProvidersFailClosed(t *testing.T) {
	ctx := context.Background()
	if _, err := NewGenericSMS(GenericSMSConfig{Name: "gw", Endpoint: "https://example.com"}); CodeOf(err) != ErrInvalidConfig {
		t.Fatalf("generic gateway without message/to fields: %v", err)
	}
	at := NewAfricasTalkingSMS(AfricasTalkingConfig{})
	if _, err := at.Send(ctx, DispatchRequest{Recipient: "0712345678", Body: "x"}); CodeOf(err) != ErrInvalidConfig {
		t.Fatalf("Africa's Talking without credentials: %v", err)
	}
	saf := NewSafaricomSMS(SafaricomSMSConfig{})
	if _, err := saf.Send(ctx, DispatchRequest{Recipient: "0712345678", Body: "x"}); CodeOf(err) != ErrInvalidConfig {
		t.Fatalf("Safaricom without endpoint: %v", err)
	}
	em := NewEmailProvider(EmailConfig{HTTPEndpoint: "https://example.com"})
	if _, err := em.Send(ctx, DispatchRequest{Recipient: "jane@example.co.ke", Body: "x"}); CodeOf(err) != ErrInvalidConfig {
		t.Fatalf("email without From: %v", err)
	}
}

func TestStructuredProviderErrors(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		status int
		code   ErrorCode
		retry  bool
	}{
		{401, ErrAuthentication, false},
		{429, ErrRateLimited, true},
		{503, ErrUnavailable, true},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, "failed for 0712345678")
		}))
		p, _ := NewGenericSMS(GenericSMSConfig{Name: "test_gw", Endpoint: srv.URL, ToField: "to", MessageField: "message"})
		_, err := p.Send(ctx, DispatchRequest{MessageID: "m1", Recipient: "0712345678", Body: "Hi"})
		srv.Close()
		var pe *Error
		if !errors.As(err, &pe) || pe.Code != tc.code || pe.Retryable != tc.retry {
			t.Fatalf("status %d: expected %v retry=%v, got %v", tc.status, tc.code, tc.retry, err)
		}
		if strings.Contains(err.Error(), "0712345678") {
			t.Fatalf("PII leaked in error: %v", err)
		}
	}
}
