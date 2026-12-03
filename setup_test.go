package kenyanotify_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	kn "github.com/villefridus-ii-gitau/kenya-notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
)

func TestQuickStartWiresChosenProviders(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sms":
			_ = json.NewEncoder(w).Encode(map[string]any{"responses": []any{map[string]any{
				"respose-code": 200, "messageid": 98765,
			}}})
		case "/email":
			_, _ = io.WriteString(w, `{"id":"email_1"}`)
		default:
			_, _ = io.WriteString(w, `{"messages":[{"id":"wamid.1"}]}`)
		}
	}))
	defer srv.Close()

	c, err := kn.QuickStart(kn.QuickConfig{
		MetaAPIKey:    "meta_token",
		PhoneNumberID: "1001",
		MetaBaseURL:   srv.URL,
		SMSProvider:   "textsms",
		SMSCredentials: map[string]string{
			"api_key": "k", "partner_id": "p", "sender_id": "GCK", "endpoint": srv.URL + "/sms",
		},
		EmailProvider: "resend",
		EmailCredentials: map[string]string{
			"api_key": "rk", "from": "noreply@acme.co.ke", "endpoint": srv.URL + "/email",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	msg, err := c.Send(ctx, kn.SendOptions{To: "0712345678", Body: "Habari", Channel: kn.ChannelSMS})
	if err != nil || msg.Provider != "textsms" {
		t.Fatalf("SMS via setup: %+v err=%v", msg, err)
	}
	mail, err := c.Send(ctx, kn.SendOptions{To: "jane@example.co.ke", Subject: "Hi", Body: "Hello", Channel: kn.ChannelEmail})
	if err != nil || mail.Provider != "resend" {
		t.Fatalf("Email via setup: %+v err=%v", mail, err)
	}
	wa, err := c.Send(ctx, kn.SendOptions{To: "0712345678", Body: "WhatsApp hello", Channel: kn.ChannelWhatsApp})
	if err != nil || wa.Provider != "whatsapp_cloud" {
		t.Fatalf("WhatsApp via setup: %+v err=%v", wa, err)
	}
}

func TestSetupAggregatesConfigurationErrors(t *testing.T) {
	_, err := kn.NewSetup(kn.SetupConfig{
		WhatsApp: &kn.WhatsAppSetup{},
		SMS:      &kn.ProviderSetup{Name: "textsms", Credentials: map[string]string{"api_key": "k"}},
		Email:    &kn.ProviderSetup{Name: "not_a_provider"},
	})
	var se *kn.SetupError
	if !errors.As(err, &se) || len(se.Issues) != 3 {
		t.Fatalf("expected 3 setup issues, got %v", err)
	}
	msg := err.Error()
	for _, want := range []string{"AccessToken", "PartnerID", "unknown provider"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("setup error missing %q: %s", want, msg)
		}
	}
}

func TestSetupRejectsMisplacedCredentials(t *testing.T) {
	t.Run("zoho with mailgun domain", func(t *testing.T) {
		_, err := kn.NewSetup(kn.SetupConfig{Email: &kn.ProviderSetup{
			Name: "zoho_mail",
			Credentials: map[string]string{
				"api_key": "tok", "account_id": "acc", "from": "noreply@acme.co.ke", "domain": "mg.acme.co.ke",
			},
		}})
		if err == nil || !strings.Contains(err.Error(), "Domain") || !strings.Contains(err.Error(), "mailgun") {
			t.Fatalf("expected domain/misplaced-credential error, got %v", err)
		}
	})

	t.Run("mailgun with zoho account id", func(t *testing.T) {
		_, err := kn.NewSetup(kn.SetupConfig{Email: &kn.ProviderSetup{
			Name: "mailgun",
			Credentials: map[string]string{
				"api_key": "tok", "domain": "mg.acme.co.ke", "from": "noreply@acme.co.ke", "account_id": "acc",
			},
		}})
		if err == nil || !strings.Contains(err.Error(), "AccountID") {
			t.Fatalf("expected account_id error, got %v", err)
		}
	})

	t.Run("unknown key lists accepted credentials", func(t *testing.T) {
		_, err := kn.NewSetup(kn.SetupConfig{Email: &kn.ProviderSetup{
			Name: "resend",
			Credentials: map[string]string{
				"api_key": "tok", "from": "noreply@acme.co.ke", "foobar": "x",
			},
		}})
		if err == nil || !strings.Contains(err.Error(), "foobar") || !strings.Contains(err.Error(), "accepted") {
			t.Fatalf("expected unknown-key error, got %v", err)
		}
	})

	t.Run("correct credentials still pass", func(t *testing.T) {
		c, err := kn.NewSetup(kn.SetupConfig{Email: &kn.ProviderSetup{
			Name: "zoho_mail",
			Credentials: map[string]string{
				"api_key": "tok", "account_id": "acc", "from": "noreply@acme.co.ke",
			},
		}})
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	})
}

func TestSetupRejectsWrongChannelsAndConflictingAliases(t *testing.T) {
	setup := kn.SetupConfig{
		SMS: &kn.ProviderSetup{Name: "resend"},
		EmailFallbacks: []kn.ProviderSetup{
			{Name: "textsms"},
			{Name: "resend", Credentials: map[string]string{
				"api_key": "first-test-value", "token": "second-test-value",
			}},
		},
	}
	_, err := kn.NewSetup(setup)
	var configErr *kn.SetupError
	if !errors.As(err, &configErr) || len(configErr.Issues) != 3 {
		t.Fatalf("expected separate validation issues, got %v", err)
	}
	for _, want := range []string{"expected sms", "expected email", "conflicting credential values for APIKey"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("setup error missing %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "test-value") {
		t.Fatalf("setup error contains a credential value: %v", err)
	}

	c, err := kn.QuickStart(kn.QuickConfig{
		EmailProvider: "resend",
		EmailCredentials: map[string]string{
			"access-token": "fixture", "sender-email": "sender@example.com",
		},
	})
	if err != nil {
		t.Fatalf("documented aliases: %v", err)
	}
	defer c.Close()
}

func TestCatalogLookupDoesNotExposeGlobalCredentials(t *testing.T) {
	entry, ok := provider.LookupCatalog("resend")
	if !ok {
		t.Fatal("resend entry is missing")
	}
	entry.Requires[0] = "bad-field"
	entry.Allows[0] = "bad-field"
	next, _ := provider.LookupCatalog("resend")
	if next.Requires[0] != "api_key" || next.Allows[0] != "api_key" {
		t.Fatalf("catalog lookup was affected by a caller: %+v", next)
	}
}

func TestProviderCatalogCoversRequestedVendors(t *testing.T) {
	want := []string{
		"whatsapp_cloud", "africastalking", "textsms", "hostpinnacle", "hostraha",
		"mobilesasa", "celcom", "statum", "mspace", "twilio", "talksasa", "bulkit",
		"xcobean", "generic_sms", "resend", "sendgrid", "zoho_mail", "postmark",
		"mailgun", "mspace_email", "celcom_email", "tekhook", "robilworld", "smtp",
	}
	entries := provider.Catalog()
	got := map[string]bool{}
	for _, e := range entries {
		got[e.Name] = true
	}
	for _, name := range want {
		if !got[name] {
			t.Errorf("catalog missing %q", name)
		}
	}
	if len(provider.CatalogChannel("sms")) < 10 {
		t.Errorf("expected a broad SMS catalog, got %d", len(provider.CatalogChannel("sms")))
	}
}
