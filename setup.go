package kenyanotify

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kenya-notify/kenya-notify/provider"
)

// WhatsAppSetup is the only primary-channel credential set most applications
// need: a Meta access token plus the WhatsApp phone-number ID.
type WhatsAppSetup struct {
	AccessToken   string // Meta API key (permanent token from Meta Business Suite)
	PhoneNumberID string
	AppSecret     string // used to verify X-Hub-Signature-256 webhooks
	VerifyToken   string // Meta hub.verify_token for the GET challenge
	BaseURL       string // optional Graph API override (sandbox/tests)
}

// ProviderSetup selects one transport by canonical name (see
// provider.Catalog) and supplies its credentials as a string map. Keys are
// case/format insensitive: "api_key", "apiKey" and "APIKEY" are equivalent.
type ProviderSetup struct {
	Name        string
	Credentials map[string]string
}

// SetupConfig is the minimal description of a fully wired notification client.
// Omit SMS or Email to leave that channel unconfigured.
type SetupConfig struct {
	WhatsApp *WhatsAppSetup

	SMS          *ProviderSetup
	SMSFallbacks []ProviderSetup // tried in order if the primary SMS provider fails

	Email          *ProviderSetup
	EmailFallbacks []ProviderSetup

	// Optional HTTP webhook HMAC secrets for the other transports.
	WebhookSecrets WebhookSecrets
}

// SetupError aggregates every configuration problem at once so a user fixing
// a setup sees all missing credentials in a single pass.
type SetupError struct {
	Issues []string
}

func (e *SetupError) Error() string {
	if e == nil || len(e.Issues) == 0 {
		return "kenyanotify: invalid setup"
	}
	sort.Strings(e.Issues)
	return "kenyanotify setup: " + strings.Join(e.Issues, "; ")
}

// Unwrap is intentionally nil: SetupError is a value-level validation report.
func (e *SetupError) Unwrap() error { return nil }

// NewSetup builds a ready-to-use Client from a Meta WhatsApp key and the
// chosen SMS/email providers. All transports are validated before any hub is
// constructed, so misconfiguration fails fast with a complete error report.
// Additional functional options (SQL, templates, rate limits) are applied last.
func NewSetup(cfg SetupConfig, opts ...Option) (*Client, error) {
	var issues []string
	var providers []provider.Provider

	if cfg.WhatsApp != nil {
		wa, err := provider.NewWhatsAppCloudValidated(provider.WhatsAppConfig{
			AccessToken:   cfg.WhatsApp.AccessToken,
			PhoneNumberID: cfg.WhatsApp.PhoneNumberID,
			AppSecret:     cfg.WhatsApp.AppSecret,
			BaseURL:       cfg.WhatsApp.BaseURL,
		})
		if err != nil {
			issues = append(issues, "whatsapp: "+err.Error())
		} else {
			providers = append(providers, wa)
		}
	}

	if cfg.SMS != nil {
		p, err := buildProvider(*cfg.SMS)
		if err != nil {
			issues = append(issues, "sms[0]: "+err.Error())
		} else {
			providers = append(providers, p)
		}
	}
	for i, ps := range cfg.SMSFallbacks {
		p, err := buildProvider(ps)
		if err != nil {
			issues = append(issues, fmt.Sprintf("sms[%d]: %s", i+1, err.Error()))
			continue
		}
		providers = append(providers, p)
	}

	if cfg.Email != nil {
		p, err := buildProvider(*cfg.Email)
		if err != nil {
			issues = append(issues, "email[0]: "+err.Error())
		} else {
			providers = append(providers, p)
		}
	}
	for i, ps := range cfg.EmailFallbacks {
		p, err := buildProvider(ps)
		if err != nil {
			issues = append(issues, fmt.Sprintf("email[%d]: %s", i+1, err.Error()))
			continue
		}
		providers = append(providers, p)
	}

	if len(providers) == 0 && len(issues) == 0 {
		issues = append(issues, "no transports configured: set WhatsApp, SMS and/or Email (see AvailableProviders())")
	}
	if len(issues) > 0 {
		return nil, &SetupError{Issues: issues}
	}

	secrets := cfg.WebhookSecrets
	if cfg.WhatsApp != nil {
		if secrets.WhatsAppAppSecret == "" {
			secrets.WhatsAppAppSecret = cfg.WhatsApp.AppSecret
		}
		if secrets.WhatsAppVerifyToken == "" {
			secrets.WhatsAppVerifyToken = cfg.WhatsApp.VerifyToken
		}
	}
	setupOpts := []Option{WithProviders(providers...), WithWebhookSecrets(secrets)}
	setupOpts = append(setupOpts, opts...)
	return New(setupOpts...)
}

// QuickConfig is the shortest path to a configured client: supply the Meta
// WhatsApp API key, pick an SMS provider and pick an email provider.
// Credentials for each chosen provider are optional maps keyed by the names
// shown in AvailableProviders() (e.g. "api_key", "username", "from").
type QuickConfig struct {
	MetaAPIKey       string
	PhoneNumberID    string
	MetaBaseURL      string // optional Graph API override (sandbox/tests)
	SMSProvider      string
	SMSCredentials   map[string]string
	EmailProvider    string
	EmailCredentials map[string]string
}

// QuickStart wires WhatsApp + the chosen SMS/email transports in one call.
func QuickStart(cfg QuickConfig, opts ...Option) (*Client, error) {
	setup := SetupConfig{}
	if cfg.MetaAPIKey != "" || cfg.PhoneNumberID != "" {
		setup.WhatsApp = &WhatsAppSetup{AccessToken: cfg.MetaAPIKey, PhoneNumberID: cfg.PhoneNumberID, BaseURL: cfg.MetaBaseURL}
	}
	if cfg.SMSProvider != "" {
		setup.SMS = &ProviderSetup{Name: cfg.SMSProvider, Credentials: cfg.SMSCredentials}
	}
	if cfg.EmailProvider != "" {
		setup.Email = &ProviderSetup{Name: cfg.EmailProvider, Credentials: cfg.EmailCredentials}
	}
	return NewSetup(setup, opts...)
}

// AvailableProviders lists every selectable provider name, channel and the
// credential keys it needs.
func AvailableProviders() []provider.CatalogEntry { return provider.Catalog() }

// buildProvider constructs one Provider from a name + credential map.
func buildProvider(ps ProviderSetup) (provider.Provider, error) {
	rawName := strings.TrimSpace(ps.Name)
	if rawName == "" {
		return nil, fmt.Errorf("provider name is required")
	}
	name := provider.CanonicalName(rawName)
	if _, ok := provider.LookupCatalog(rawName); !ok {
		if hint := provider.SuggestProviderName(rawName); hint != "" {
			return nil, fmt.Errorf("unknown provider %q; did you mean %q?", rawName, hint)
		}
		return nil, fmt.Errorf("unknown provider %q (call AvailableProviders() for the list)", rawName)
	}
	c := normalizeCredentials(ps.Credentials)
	if err := validateCredentialKeys(name, c); err != nil {
		return nil, err
	}
	apiKey := first(c, "apikey", "token", "key", "accesstoken")
	partnerID := first(c, "partnerid", "partner")
	username := first(c, "username", "user", "accountsid")
	password := first(c, "password", "secret", "authtoken", "consumersecret")
	from := first(c, "from", "fromemail", "senderemail")
	endpoint := first(c, "endpoint", "url", "baseurl")

	sms := provider.SMSConfig{
		APIKey: apiKey, PartnerID: partnerID, Username: username,
		Password: password, SenderID: first(c, "senderid", "sender", "shortcode"),
		Endpoint: endpoint,
	}
	mail := provider.EmailServiceConfig{
		APIKey: apiKey, Username: username, Password: password, From: from,
		AccountID: first(c, "accountid"), Domain: first(c, "domain"), Endpoint: endpoint,
		SMTPAddr: first(c, "smtpaddr", "smtphost"), SMTPUsername: first(c, "smtpusername"),
		SMTPPassword: first(c, "smtppassword"),
	}

	switch name {
	// SMS
	case "africastalking":
		return provider.NewAfricasTalkingSMSV2(sms)
	case "safaricom_sms":
		return provider.NewSafaricomSMSV2(sms)
	case "textsms":
		return provider.NewTextSMS(sms)
	case "hostpinnacle":
		return provider.NewHostPinnacleSMS(sms)
	case "hostraha":
		return provider.NewHostrahaSMS(sms)
	case "mobilesasa":
		return provider.NewMobileSasaSMS(sms)
	case "celcom":
		return provider.NewCelcomAfricaSMS(sms)
	case "statum":
		return provider.NewStatumSMS(sms)
	case "mspace":
		return provider.NewMSpaceSMS(sms)
	case "talksasa":
		return provider.NewTalkSasaSMS(sms)
	case "bulkit":
		return provider.NewBulkitSMS(sms)
	case "xcobean":
		return provider.NewXcobeanSMS(sms)
	case "twilio":
		return provider.NewTwilioSMS(provider.TwilioConfig{
			AccountSID: username, AuthToken: password, From: from,
			StatusCallback: first(c, "statuscallback"), BaseURL: endpoint,
		})
	case "generic_sms":
		fields := map[string]any{}
		reserved := map[string]bool{
			"endpoint": true, "url": true, "baseurl": true, "apikey": true, "token": true,
			"key": true, "senderid": true, "sender": true, "shortcode": true,
			"tofield": true, "messagefield": true, "format": true, "method": true,
		}
		for k, v := range c {
			if !reserved[k] {
				fields[k] = v
			}
		}
		headers := map[string]string{}
		if apiKey != "" {
			headers["Authorization"] = "Bearer " + apiKey
		}
		return provider.NewGenericSMS(provider.GenericSMSConfig{
			Name: "generic_sms", Endpoint: endpoint, Sender: sms.SenderID,
			ToField: first(c, "tofield"), MessageField: first(c, "messagefield"),
			Format: provider.PayloadFormat(first(c, "format")), Method: first(c, "method"),
			Headers: headers, Fields: fields,
		})

	// Email
	case "resend":
		return provider.NewResendEmail(mail)
	case "sendgrid":
		return provider.NewSendGridEmail(mail)
	case "zoho_mail":
		return provider.NewZohoEmail(mail)
	case "postmark":
		return provider.NewPostmarkEmail(mail)
	case "mailgun":
		return provider.NewMailgunEmail(mail)
	case "mspace_email":
		return provider.NewMSpaceEmail(mail)
	case "celcom_email":
		return provider.NewCelcomEmail(mail)
	case "xcobean_email":
		return provider.NewXcobeanEmail(mail)
	case "tekhook":
		return provider.NewTekhookEmail(mail)
	case "bulkit_email":
		return provider.NewBulkitEmail(mail)
	case "talksasa_email":
		return provider.NewTalkSasaEmail(mail)
	case "robilworld":
		return provider.NewRobilWorldEmail(mail)
	case "smtp":
		return provider.NewSMTPEmail(mail)
	case "email_http":
		return provider.NewHTTPEmail(mail)

	default:
		if hint := provider.SuggestProviderName(rawName); hint != "" {
			return nil, fmt.Errorf("unknown provider %q; did you mean %q?", rawName, hint)
		}
		return nil, fmt.Errorf("unknown provider %q (call AvailableProviders() for the list)", rawName)
	}
}

// normalizeCredentials lowercases keys and strips separators so callers can
// use apiKey, api_key, API-KEY or APIKEY interchangeably.
func normalizeCredentials(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		k = strings.ToLower(k)
		k = strings.NewReplacer("_", "", "-", "", " ", "").Replace(k)
		out[k] = strings.TrimSpace(v)
	}
	return out
}

func first(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return ""
}

// Credential aliases accepted for each canonical key. setup.go uses the same
// aliases when reading values; validation uses them to decide whether a
// required key is present and how to display an unexpected one.
var credentialAliases = map[string]string{
	"apikey": "api_key", "key": "api_key", "token": "api_key", "accesstoken": "api_key", "api_key": "api_key",
	"partnerid": "partner_id", "partner": "partner_id", "partner_id": "partner_id",
	"username": "username", "user": "username", "accountsid": "username",
	"password": "password", "secret": "password", "authtoken": "password", "consumersecret": "password",
	"from": "from", "fromemail": "from", "senderemail": "from",
	"endpoint": "endpoint", "url": "endpoint", "baseurl": "endpoint",
	"senderid": "sender_id", "sender": "sender_id", "shortcode": "sender_id", "sender_id": "sender_id",
	"accountid": "account_id", "account_id": "account_id",
	"domain":   "domain",
	"smtpaddr": "smtp_addr", "smtphost": "smtp_addr", "smtp_addr": "smtp_addr",
	"smtpusername": "smtp_username", "smtp_password": "smtp_password", "smtppassword": "smtp_password",
	"statuscallback": "status_callback", "status_callback": "status_callback",
	"tofield": "to_field", "messagefield": "message_field",
}

var credentialDisplay = map[string]string{
	"api_key": "APIKey", "partner_id": "PartnerID", "username": "Username", "password": "Password",
	"from": "From", "endpoint": "Endpoint", "sender_id": "SenderID", "account_id": "AccountID",
	"domain": "Domain", "smtp_addr": "SMTPAddr", "smtp_username": "SMTPUsername",
	"smtp_password": "SMTPPassword", "status_callback": "StatusCallback",
}

func normCredKey(k string) string {
	return strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(k))
}

func displayCred(k string) string {
	if d, ok := credentialDisplay[k]; ok {
		return d
	}
	return k
}

// hasCredential reports whether c contains a non-empty value for required,
// accepting any of its aliases.
func hasCredential(c map[string]string, required string) bool {
	want := normCredKey(required)
	for alias, canonical := range credentialAliases {
		if normCredKey(canonical) == want && strings.TrimSpace(c[alias]) != "" {
			return true
		}
	}
	return false
}

// providersExpecting lists catalog entries that accept key. It is used to
// produce hints such as "Domain belongs to mailgun" for misplaced credentials.
func providersExpecting(key, exclude string) []string {
	var names []string
	for _, e := range provider.Catalog() {
		if e.Name == exclude {
			continue
		}
		for _, allowed := range e.Allows {
			if normCredKey(allowed) == key && e.Name != "" {
				names = append(names, e.Name)
				break
			}
		}
	}
	return names
}

// knownCredentialKeys is the vocabulary used for "did you mean" hints.
func knownCredentialKeys() []string {
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, canonical := range credentialAliases {
		add(canonical)
	}
	for _, e := range provider.Catalog() {
		for _, k := range e.Allows {
			add(k)
		}
		for _, k := range e.Requires {
			add(k)
		}
	}
	return out
}

// validateCredentialKeys rejects missing required keys AND any credential the
// selected provider does not understand. A key that belongs to a different
// provider produces an explicit hint, so "zoho + domain" fails immediately.
func validateCredentialKeys(name string, c map[string]string) error {
	entry, ok := provider.LookupCatalog(name)
	if !ok {
		return nil // unknown names are reported by buildProvider's switch
	}
	var issues []string
	for _, req := range entry.Requires {
		if !hasCredential(c, normCredKey(req)) {
			issues = append(issues, "missing "+displayCred(req))
		}
	}
	if len(entry.Allows) > 0 {
		allowed := make(map[string]bool, len(entry.Allows))
		for _, a := range entry.Allows {
			allowed[normCredKey(a)] = true
		}
		for key := range c {
			if allowed[key] {
				continue
			}
			canonical := credentialAliases[key]
			if canonical == "" {
				canonical = key
			}
			label := displayCred(canonical)
			msg := fmt.Sprintf("unexpected %s for %s", label, name)
			if hint := provider.SuggestNearest(key, knownCredentialKeys()); hint != "" && hint != canonical {
				msg += fmt.Sprintf("; did you mean %s?", hint)
			}
			if owners := providersExpecting(normCredKey(canonical), name); len(owners) > 0 && len(owners) <= 3 {
				msg += fmt.Sprintf(" (%s is a credential for %s)", label, strings.Join(owners, ", "))
			} else {
				var accepted []string
				for _, a := range entry.Allows {
					accepted = append(accepted, displayCred(a))
				}
				msg += fmt.Sprintf("; accepted: %s", strings.Join(accepted, ", "))
			}
			issues = append(issues, msg)
		}
	}
	if len(issues) > 0 {
		sort.Strings(issues)
		return fmt.Errorf("%s: %s", name, strings.Join(issues, "; "))
	}
	return nil
}
