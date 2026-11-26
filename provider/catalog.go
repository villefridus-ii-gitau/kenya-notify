package provider

import (
	"sort"
	"strings"

	"github.com/kenya-notify/kenya-notify/store"
)

// CatalogEntry describes a selectable transport. It powers discovery and
// strict setup validation: Requires are mandatory, Allows is the complete set
// of credential keys the transport accepts (any other key is an error).
type CatalogEntry struct {
	Name     string        `json:"name"`
	Label    string        `json:"label"`
	Channel  store.Channel `json:"channel"`
	Region   string        `json:"region"` // kenya | international | global
	Requires []string      `json:"requires"`
	Allows   []string      `json:"allows"`
	Notes    string        `json:"notes,omitempty"`
}

const (
	RegionKenya         = "kenya"
	RegionInternational = "international"
	RegionGlobal        = "global"
)

var catalog = []CatalogEntry{
	// WhatsApp / Meta (configured via WhatsAppSetup rather than a credential map)
	{Name: "whatsapp_cloud", Label: "Meta WhatsApp Business Cloud API", Channel: store.ChannelWhatsApp, Region: RegionGlobal,
		Requires: []string{"access_token", "phone_number_id"},
		Allows:   []string{"access_token", "phone_number_id", "app_secret", "verify_token", "base_url"},
		Notes:    "Preferred primary channel; approved templates required outside the 24h window."},

	// Kenyan bulk SMS
	{Name: "africastalking", Label: "Africa's Talking", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"username", "api_key"}, Allows: []string{"username", "api_key", "sender_id", "endpoint"},
		Notes: "Higher KES rates; included for existing accounts."},
	{Name: "safaricom_sms", Label: "Safaricom-compatible bulk SMS", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"endpoint"}, Allows: []string{"endpoint", "api_key", "sender_id"}},
	{Name: "textsms", Label: "TextSMS", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"api_key", "partner_id"}, Allows: []string{"api_key", "partner_id", "sender_id", "endpoint"}},
	{Name: "hostpinnacle", Label: "HostPinnacle", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"api_key"}, Allows: []string{"api_key", "sender_id", "endpoint"},
		Notes: "CA-licensed; account-specific endpoint can be overridden."},
	{Name: "hostraha", Label: "Hostraha", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"api_key"}, Allows: []string{"api_key", "sender_id", "endpoint"},
		Notes: "Pan-African gateway; account-specific endpoint can be overridden."},
	{Name: "mobilesasa", Label: "Mobile Sasa", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"api_key"}, Allows: []string{"api_key", "sender_id", "endpoint"},
		Notes: "mbs_ bearer token; Safaricom, Airtel, Telkom, Equitel."},
	{Name: "celcom", Label: "Celcom Africa", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"api_key"}, Allows: []string{"api_key", "sender_id", "endpoint"}},
	{Name: "statum", Label: "Statum", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"username", "password"}, Allows: []string{"username", "password", "sender_id", "endpoint"},
		Notes: "HTTP Basic auth, POST /api/v2/sms."},
	{Name: "mspace", Label: "MSpace", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"api_key", "username"}, Allows: []string{"api_key", "username", "sender_id", "endpoint"}},
	{Name: "talksasa", Label: "TalkSasa", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"api_key"}, Allows: []string{"api_key", "sender_id", "endpoint"}},
	{Name: "bulkit", Label: "Bulkit", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"api_key"}, Allows: []string{"api_key", "sender_id", "endpoint"}},
	{Name: "xcobean", Label: "Xcobean", Channel: store.ChannelSMS, Region: RegionKenya,
		Requires: []string{"api_key"}, Allows: []string{"api_key", "sender_id", "endpoint"}},

	// International SMS
	{Name: "twilio", Label: "Twilio Programmable SMS", Channel: store.ChannelSMS, Region: RegionInternational,
		Requires: []string{"username", "password", "from"},
		Allows:   []string{"username", "password", "from", "endpoint", "status_callback"},
		Notes:    "Username=Account SID, Password=Auth Token, From=Twilio number."},
	{Name: "generic_sms", Label: "Generic HTTP SMS gateway", Channel: store.ChannelSMS, Region: RegionGlobal,
		Requires: []string{"endpoint"}, Allows: nil,
		Notes: "Arbitrary fields are passed through; configure to_field/message_field/format/method."},

	// Email
	{Name: "resend", Label: "Resend", Channel: store.ChannelEmail, Region: RegionInternational,
		Requires: []string{"api_key", "from"}, Allows: []string{"api_key", "from", "endpoint"}},
	{Name: "sendgrid", Label: "SendGrid", Channel: store.ChannelEmail, Region: RegionInternational,
		Requires: []string{"api_key", "from"}, Allows: []string{"api_key", "from", "endpoint"}},
	{Name: "zoho_mail", Label: "Zoho Mail", Channel: store.ChannelEmail, Region: RegionInternational,
		Requires: []string{"api_key", "account_id", "from"},
		Allows:   []string{"api_key", "account_id", "from", "endpoint"},
		Notes:    "domain is a Mailgun credential and is rejected here."},
	{Name: "postmark", Label: "Postmark", Channel: store.ChannelEmail, Region: RegionInternational,
		Requires: []string{"api_key", "from"}, Allows: []string{"api_key", "from", "endpoint"}},
	{Name: "mailgun", Label: "Mailgun", Channel: store.ChannelEmail, Region: RegionInternational,
		Requires: []string{"api_key", "domain", "from"}, Allows: []string{"api_key", "domain", "from", "endpoint"}},
	{Name: "mspace_email", Label: "MSpace Mail", Channel: store.ChannelEmail, Region: RegionKenya,
		Requires: []string{"api_key", "from"}, Allows: []string{"api_key", "from", "endpoint"}},
	{Name: "celcom_email", Label: "Celcom Africa Email", Channel: store.ChannelEmail, Region: RegionKenya,
		Requires: []string{"api_key", "from"}, Allows: []string{"api_key", "from", "endpoint"}},
	{Name: "xcobean_email", Label: "Xcobean Email", Channel: store.ChannelEmail, Region: RegionKenya,
		Requires: []string{"api_key", "from"}, Allows: []string{"api_key", "from", "endpoint"}},
	{Name: "tekhook", Label: "Tekhook", Channel: store.ChannelEmail, Region: RegionKenya,
		Requires: []string{"api_key", "from"}, Allows: []string{"api_key", "from", "endpoint"}},
	{Name: "bulkit_email", Label: "Bulkit Email", Channel: store.ChannelEmail, Region: RegionKenya,
		Requires: []string{"api_key", "from"}, Allows: []string{"api_key", "from", "endpoint"}},
	{Name: "talksasa_email", Label: "TalkSasa Email", Channel: store.ChannelEmail, Region: RegionKenya,
		Requires: []string{"api_key", "from"}, Allows: []string{"api_key", "from", "endpoint"}},
	{Name: "robilworld", Label: "Robil World Email", Channel: store.ChannelEmail, Region: RegionKenya,
		Requires: []string{"api_key", "from"}, Allows: []string{"api_key", "from", "endpoint"}},
	{Name: "smtp", Label: "SMTP relay", Channel: store.ChannelEmail, Region: RegionGlobal,
		Requires: []string{"smtp_addr", "from"},
		Allows:   []string{"smtp_addr", "smtp_username", "smtp_password", "from"}},
	{Name: "email_http", Label: "Generic HTTP email relay", Channel: store.ChannelEmail, Region: RegionGlobal,
		Requires: []string{"endpoint", "from"}, Allows: []string{"endpoint", "api_key", "from"}},
}

// Catalog returns a sorted copy of all selectable providers.
func Catalog() []CatalogEntry {
	out := make([]CatalogEntry, len(catalog))
	copy(out, catalog)
	for i := range out {
		out[i].Requires = append([]string(nil), out[i].Requires...)
		out[i].Allows = append([]string(nil), out[i].Allows...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Channel != out[j].Channel {
			return out[i].Channel < out[j].Channel
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// CatalogChannel filters the catalog by channel ("sms", "email", "whatsapp").
func CatalogChannel(ch store.Channel) []CatalogEntry {
	var out []CatalogEntry
	for _, e := range Catalog() {
		if e.Channel == ch {
			out = append(out, e)
		}
	}
	return out
}

// LookupCatalog finds a provider by canonical name.
func LookupCatalog(name string) (CatalogEntry, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, e := range catalog {
		if e.Name == n {
			return e, true
		}
	}
	return CatalogEntry{}, false
}
