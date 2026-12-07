package provider

import (
	"slices"
	"sort"
	"strings"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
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
		Allows:   []string{"smtp_addr", "smtp_port", "smtp_username", "smtp_password", "from"},
		Notes:    "smtp_addr is host:port; smtp_host/smtp_port split form is also accepted."},
	{Name: "email_http", Label: "Generic HTTP email relay", Channel: store.ChannelEmail, Region: RegionGlobal,
		Requires: []string{"endpoint", "from"}, Allows: []string{"endpoint", "api_key", "from"}},
}

// Catalog returns a sorted copy of all selectable providers.
func Catalog() []CatalogEntry {
	out := make([]CatalogEntry, len(catalog))
	for i, entry := range catalog {
		out[i] = cloneCatalogEntry(entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Channel != out[j].Channel {
			return out[i].Channel < out[j].Channel
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func cloneCatalogEntry(entry CatalogEntry) CatalogEntry {
	entry.Requires = slices.Clone(entry.Requires)
	entry.Allows = slices.Clone(entry.Allows)
	return entry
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

// LookupCatalog finds a provider by canonical name. Common spellings, casing,
// punctuation and whitespace are accepted.
func LookupCatalog(name string) (CatalogEntry, bool) {
	n := NormalizeProviderName(name)
	for _, e := range catalog {
		if NormalizeProviderName(e.Name) == n {
			return cloneCatalogEntry(e), true
		}
	}
	return CatalogEntry{}, false
}

// providerAliases maps colloquial or abbreviated names to canonical entries.
var providerAliases = map[string]string{
	"at": "africastalking", "africastalkingsms": "africastalking",
	"safaricom": "safaricom_sms", "saf": "safaricom_sms", "textsmske": "textsms", "textsmskenya": "textsms",
	"celcomafrica": "celcom", "mobilesasa": "mobilesasa",
	"zoho": "zoho_mail", "zohomail": "zoho_mail",
	"whatsapp": "whatsapp_cloud", "whatsappcloud": "whatsapp_cloud", "whatsappbusiness": "whatsapp_cloud",
	"meta": "whatsapp_cloud", "metawhatsapp": "whatsapp_cloud", "metacloud": "whatsapp_cloud", "waba": "whatsapp_cloud",
	"twiliosms": "twilio", "generic": "generic_sms", "httpsms": "generic_sms",
	"email": "email_http", "httemail": "email_http", "genericemail": "email_http", "smtpmail": "smtp", "robil": "robilworld",
}

func foldName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	b := make([]rune, 0, len(s))
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b = append(b, r)
		}
	}
	return string(b)
}

// NormalizeProviderName folds a user-supplied name into a stable lookup key:
// lowercase, no punctuation/whitespace, common aliases resolved. The result
// is the folded form of the canonical catalog name, not the display name.
func NormalizeProviderName(raw string) string {
	s := foldName(raw)
	if alias, ok := providerAliases[s]; ok {
		return foldName(alias)
	}
	return s
}

// CanonicalName returns the catalog's display name for raw (e.g. "safaricom"
// becomes "safaricom_sms"), or the folded key when no entry matches.
func CanonicalName(raw string) string {
	if e, ok := LookupCatalog(raw); ok {
		return e.Name
	}
	return NormalizeProviderName(raw)
}

// SuggestNearest returns the closest candidate to value, or "" when nothing
// is close enough. It powers typo hints for provider and channel names.
// Comparison uses folded forms only (no provider-alias resolution): alias
// resolution would turn the channel candidate "email" into "emailhttp"
// and defeat fuzzy matching for non-provider vocabularies.
func SuggestNearest(value string, candidates []string) string {
	v := foldName(value)
	if v == "" || len(v) > 64 {
		return ""
	}
	best, bestDist := "", 1<<30
	for _, c := range candidates {
		cf := foldName(c)
		if cf == "" {
			continue
		}
		d := levenshtein(v, cf)
		if d < bestDist {
			best, bestDist = c, d
		}
	}
	if best == "" {
		return ""
	}
	threshold := 3
	if len(v)/2 > threshold {
		threshold = len(v) / 2
	}
	if bestDist > threshold {
		return ""
	}
	return best
}

// SuggestProviderName suggests the closest catalog name for a typo.
func SuggestProviderName(name string) string {
	var candidates []string
	for _, e := range catalog {
		candidates = append(candidates, e.Name)
	}
	return SuggestNearest(name, candidates)
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min3(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[lb]
}

func min3(a, b, c int) int {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
}
