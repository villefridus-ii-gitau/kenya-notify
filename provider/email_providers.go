package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// EmailServiceConfig is the common credential set for named email providers.
// Each provider uses only what it needs:
//
//   - Resend, SendGrid, Postmark, Zoho, MSpace, Celcom, Xcobean, Tekhook,
//     Bulkit, TalkSasa, Robil World: APIKey (+ AccountID for Zoho, Domain for Mailgun)
//   - Mailgun: Username ("api") + Password (API key) + Domain
//   - SMTP relays: SMTPAddr + optional Username/Password
type EmailServiceConfig struct {
	APIKey       string
	Username     string
	Password     string
	From         string
	AccountID    string // Zoho Mail account ID
	Domain       string // Mailgun sending domain
	Endpoint     string // full send endpoint override
	SMTPAddr     string // host:port for SMTP relays
	SMTPUsername string
	SMTPPassword string
	Timeout      time.Duration
}

// GenericEmailConfig describes an HTTP email API. Fields may be nested and may
// use placeholders {from}, {to}, {to_email}, {subject}, {body}, {html},
// {message_id} and {from_email}.
type GenericEmailConfig struct {
	Name     string
	Endpoint string
	Format   PayloadFormat
	Headers  map[string]string
	Fields   map[string]any

	IDPaths       []string
	StatusPath    string
	SuccessValues []string
	FailurePaths  []string

	Timeout time.Duration
}

// GenericEmail sends email through a configurable HTTP API with structured errors.
type GenericEmail struct {
	cfg    GenericEmailConfig
	client *http.Client
}

// NewGenericEmail validates cfg and returns a ready email provider.
func NewGenericEmail(cfg GenericEmailConfig) (*GenericEmail, error) {
	cfg.Format = PayloadFormat(strings.ToLower(strings.TrimSpace(string(cfg.Format))))
	p := &GenericEmail{cfg: cfg}
	if strings.TrimSpace(cfg.Name) == "" {
		return nil, configError("generic_email", store.ChannelEmail, "provider name is required")
	}
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return nil, configError(cfg.Name, store.ChannelEmail, "endpoint is required")
	}
	if !validEndpoint(cfg.Endpoint) {
		return nil, configError(cfg.Name, store.ChannelEmail, "endpoint must use HTTPS or loopback HTTP")
	}
	switch cfg.Format {
	case "", PayloadJSON, PayloadForm:
	default:
		return nil, configError(cfg.Name, store.ChannelEmail, fmt.Sprintf("unsupported payload format %q (valid: json, form)", cfg.Format))
	}
	for name, value := range cfg.Headers {
		if !validHeaderField(name, value) {
			return nil, configError(cfg.Name, store.ChannelEmail, fmt.Sprintf("invalid custom header %q (header names must be HTTP tokens and values must not contain newlines)", name))
		}
	}
	if cfg.Format == "" {
		p.cfg.Format = PayloadJSON
	}
	if cfg.Timeout <= 0 {
		p.cfg.Timeout = 15 * time.Second
	}
	if len(cfg.IDPaths) == 0 {
		p.cfg.IDPaths = []string{"id", "messageId", "MessageID", "data.id"}
	}
	if len(cfg.FailurePaths) == 0 {
		p.cfg.FailurePaths = []string{"error", "error.message", "message", "Message", "status.message"}
	}
	p.client = newHTTPClient(p.cfg.Timeout)
	return p, nil
}

func (g *GenericEmail) Name() string           { return g.cfg.Name }
func (g *GenericEmail) Channel() store.Channel { return store.ChannelEmail }

// Send delivers one email through the configured HTTP API.
func (g *GenericEmail) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	to := strings.TrimSpace(req.Recipient)
	address, err := mail.ParseAddress(to)
	if err != nil || strings.ContainsAny(to, "\r\n") || len(address.Address) > 254 {
		return nil, &Error{Provider: g.cfg.Name, Channel: store.ChannelEmail, Code: ErrInvalidRecipient, Message: "invalid email recipient"}
	}
	to = address.Address
	if strings.TrimSpace(req.Body) == "" {
		return nil, rejection(g.cfg.Name, store.ChannelEmail, "message body is required", ErrRejected)
	}
	from := emailFrom(g.cfg.Fields)
	if from == "" {
		return nil, configError(g.cfg.Name, store.ChannelEmail, "From address is required")
	}
	subject := req.Subject
	if subject == "" {
		subject = "Notification"
	}
	fromEmail := from
	if i := strings.Index(from, "<"); i >= 0 && strings.HasSuffix(from, ">") {
		fromEmail = strings.TrimSpace(from[i+1 : len(from)-1])
	}
	vars := map[string]string{
		"{from}": from, "{from_email}": fromEmail, "{to}": to, "{to_email}": to,
		"{subject}": subject, "{body}": req.Body, "{html}": req.Body,
		"{message_id}": req.MessageID,
	}
	fields := make(map[string]any, len(g.cfg.Fields)+5)
	for k, v := range g.cfg.Fields {
		fields[k] = substituteValue(v, vars)
	}

	endpoint := g.cfg.Endpoint
	method := http.MethodPost
	var bodyReader *bytes.Reader
	contentType := ""
	if g.cfg.Format == PayloadForm {
		values := url.Values{}
		for k, v := range fields {
			values.Set(k, stringify(v))
		}
		bodyReader = bytes.NewReader([]byte(values.Encode()))
		contentType = "application/x-www-form-urlencoded"
	} else {
		raw, err := json.Marshal(fields)
		if err != nil {
			return nil, configError(g.cfg.Name, store.ChannelEmail, "could not encode JSON payload")
		}
		bodyReader = bytes.NewReader(raw)
		contentType = "application/json"
	}
	httpReq, err := newHTTPRequest(ctx, method, endpoint, bodyReader)
	if err != nil {
		return nil, transportError(g.cfg.Name, store.ChannelEmail, err)
	}
	httpReq.Header.Set("Content-Type", contentType)
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range g.cfg.Headers {
		httpReq.Header.Set(k, substitute(v, vars))
	}
	resp, err := g.client.Do(httpReq)
	if err != nil {
		return nil, transportError(g.cfg.Name, store.ChannelEmail, err)
	}
	defer resp.Body.Close()
	raw, err := readResponse(resp.Body)
	if err != nil {
		return nil, &Error{Provider: g.cfg.Name, Channel: store.ChannelEmail, Code: ErrUpstream, Message: err.Error(), Cause: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, httpFailure(g.cfg.Name, store.ChannelEmail, resp.StatusCode, raw)
	}
	obj := decodeJSONObject(raw)
	if g.cfg.StatusPath != "" && len(g.cfg.SuccessValues) > 0 {
		value, ok := lookupPath(obj, g.cfg.StatusPath)
		if !ok || !oneOf(stringify(value), g.cfg.SuccessValues) {
			reason := firstPath(obj, g.cfg.FailurePaths)
			if reason == "" {
				reason = fmt.Sprintf("email API rejected request (status=%s)", stringify(value))
			}
			return nil, rejection(g.cfg.Name, store.ChannelEmail, reason, classifyGatewayCode(reason))
		}
	}
	msgID := "eml_" + req.MessageID
	for _, path := range g.cfg.IDPaths {
		if value, ok := lookupPath(obj, path); ok && stringify(value) != "" {
			msgID = stringify(value)
			break
		}
	}
	return &DispatchResult{Provider: g.cfg.Name, ProviderMessageID: msgID, Status: "sent"}, nil
}

func emailFrom(fields map[string]any) string {
	for _, key := range []string{"from", "from_email", "From", "fromAddress", "from_address"} {
		switch v := fields[key].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				return v
			}
		case map[string]any: // SendGrid: {"email": "..."}
			if s, ok := v["email"].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	return ""
}

// --- named email providers ------------------------------------------------

func defaultEmail(name, endpoint string, cfg EmailServiceConfig, format PayloadFormat) GenericEmailConfig {
	if cfg.Endpoint != "" {
		endpoint = cfg.Endpoint
	}
	return GenericEmailConfig{Name: name, Endpoint: endpoint, Format: format, Timeout: cfg.Timeout}
}

// requireEmailFrom validates the sender like a mailbox ("Acme <noreply@acme.co.ke>"
// or a bare address) at construction time, instead of letting every send fail
// against the upstream API with an opaque 400.
func requireEmailFrom(name, from string) error {
	if strings.TrimSpace(from) == "" {
		return configError(name, store.ChannelEmail, "From is required")
	}
	if _, err := mail.ParseAddress(strings.TrimSpace(from)); err != nil {
		return configError(name, store.ChannelEmail, fmt.Sprintf("From %q is not a valid email address (use e.g. \"Acme <noreply@acme.co.ke>\" or noreply@acme.co.ke)", strings.TrimSpace(from)))
	}
	return nil
}

func requireEmailCredential(name, field, value string) error {
	if strings.TrimSpace(value) == "" {
		return configError(name, store.ChannelEmail, fmt.Sprintf("%s is required", field))
	}
	return nil
}

// NewResendEmail builds a Resend (https://resend.com) email provider.
func NewResendEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	const name = "resend"
	if err := requireEmailCredential(name, "APIKey", cfg.APIKey); err != nil {
		return nil, err
	}
	if err := requireEmailFrom(name, cfg.From); err != nil {
		return nil, err
	}
	p := defaultEmail(name, "https://api.resend.com/emails", cfg, PayloadJSON)
	p.Headers = map[string]string{"Authorization": "Bearer " + cfg.APIKey}
	p.Fields = map[string]any{"from": "{from}", "to": []any{"{to}"}, "subject": "{subject}", "text": "{body}"}
	return NewGenericEmail(p)
}

// NewSendGridEmail builds a SendGrid v3 /mail/send provider.
func NewSendGridEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	const name = "sendgrid"
	if err := requireEmailCredential(name, "APIKey", cfg.APIKey); err != nil {
		return nil, err
	}
	if err := requireEmailFrom(name, cfg.From); err != nil {
		return nil, err
	}
	p := defaultEmail(name, "https://api.sendgrid.com/v3/mail/send", cfg, PayloadJSON)
	p.Headers = map[string]string{"Authorization": "Bearer " + cfg.APIKey}
	p.Fields = map[string]any{
		"personalizations": []any{map[string]any{"to": []any{map[string]any{"email": "{to_email}"}}}},
		"from":             map[string]any{"email": "{from_email}"},
		"subject":          "{subject}",
		"content":          []any{map[string]any{"type": "text/plain", "value": "{body}"}},
	}
	p.IDPaths = []string{"id", "message_id"}
	return NewGenericEmail(p)
}

// NewZohoEmail builds a Zoho Mail API provider (account-scoped OAuth token).
func NewZohoEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	const name = "zoho_mail"
	if err := requireEmailCredential(name, "APIKey (OAuth token)", cfg.APIKey); err != nil {
		return nil, err
	}
	if err := requireEmailCredential(name, "AccountID", cfg.AccountID); err != nil {
		return nil, err
	}
	if err := requireEmailFrom(name, cfg.From); err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("https://mail.zoho.com/api/accounts/%s/messages", url.PathEscape(cfg.AccountID))
	p := defaultEmail(name, endpoint, cfg, PayloadJSON)
	p.Headers = map[string]string{"Authorization": "Zoho-oauthtoken " + cfg.APIKey}
	p.Fields = map[string]any{"fromAddress": "{from_email}", "toAddress": "{to_email}", "subject": "{subject}", "content": "{body}", "isHtml": false}
	p.StatusPath = "status.code"
	p.SuccessValues = []string{"200"}
	p.IDPaths = []string{"data.messageId", "messageId"}
	p.FailurePaths = []string{"status.message", "message"}
	return NewGenericEmail(p)
}

// NewPostmarkEmail builds a Postmark transactional email provider.
func NewPostmarkEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	const name = "postmark"
	if err := requireEmailCredential(name, "APIKey (server token)", cfg.APIKey); err != nil {
		return nil, err
	}
	if err := requireEmailFrom(name, cfg.From); err != nil {
		return nil, err
	}
	p := defaultEmail(name, "https://api.postmarkapp.com/email", cfg, PayloadJSON)
	p.Headers = map[string]string{"X-Postmark-Server-Token": cfg.APIKey}
	p.Fields = map[string]any{"From": "{from}", "To": "{to}", "Subject": "{subject}", "TextBody": "{body}"}
	p.StatusPath = "ErrorCode"
	p.SuccessValues = []string{"0"}
	p.IDPaths = []string{"MessageID"}
	p.FailurePaths = []string{"Message", "message"}
	return NewGenericEmail(p)
}

// NewMailgunEmail builds a Mailgun v3 messages provider (form + basic auth).
func NewMailgunEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	const name = "mailgun"
	key := cfg.APIKey
	if key == "" && cfg.Username == "api" {
		key = cfg.Password
	}
	if err := requireEmailCredential(name, "APIKey", key); err != nil {
		return nil, err
	}
	if err := requireEmailCredential(name, "Domain", cfg.Domain); err != nil {
		return nil, err
	}
	if err := requireEmailFrom(name, cfg.From); err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("https://api.mailgun.net/v3/%s/messages", url.PathEscape(cfg.Domain))
	p := defaultEmail(name, endpoint, cfg, PayloadForm)
	p.Headers = map[string]string{"Authorization": basicAuth("api", key)}
	p.Fields = map[string]any{"from": "{from}", "to": "{to}", "subject": "{subject}", "text": "{body}"}
	p.IDPaths = []string{"id"}
	return NewGenericEmail(p)
}

// newEmailGateway builds a standard JSON email API with Bearer auth. Several
// Kenyan providers publish equivalent "POST an API key + from/to/subject/body"
// contracts; Endpoint may be overridden for account-specific URLs.
func newEmailGateway(name, endpoint string, cfg EmailServiceConfig) (*GenericEmail, error) {
	if err := requireEmailCredential(name, "APIKey", cfg.APIKey); err != nil {
		return nil, err
	}
	if err := requireEmailFrom(name, cfg.From); err != nil {
		return nil, err
	}
	p := defaultEmail(name, endpoint, cfg, PayloadJSON)
	p.Headers = map[string]string{"Authorization": "Bearer " + cfg.APIKey}
	p.Fields = map[string]any{"from": "{from}", "to": []any{"{to}"}, "subject": "{subject}", "text": "{body}"}
	return NewGenericEmail(p)
}

// NewMSpaceEmail builds the MSpace bulk email API provider.
func NewMSpaceEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	return newEmailGateway("mspace_email", "https://bulkemail.mspace.co.ke/api/send", cfg)
}

// NewCelcomEmail builds the Celcom Africa transactional email provider.
func NewCelcomEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	return newEmailGateway("celcom_email", "https://api.celcomafrica.com/v1/email/send", cfg)
}

// NewXcobeanEmail builds the Xcobean unified messaging email provider.
func NewXcobeanEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	return newEmailGateway("xcobean_email", "https://api.xcobean.africa/v1/email/send", cfg)
}

// NewTekhookEmail builds the Tekhook transactional email provider.
func NewTekhookEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	return newEmailGateway("tekhook", "https://api.tekhook.co/v1/email/send", cfg)
}

// NewBulkitEmail builds the Bulkit multi-channel email provider.
func NewBulkitEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	return newEmailGateway("bulkit_email", "https://api.bulkitsms.com/v1/email/send", cfg)
}

// NewTalkSasaEmail builds the TalkSasa email provider.
func NewTalkSasaEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	return newEmailGateway("talksasa_email", "https://api.talksasa.com/v1/email/send", cfg)
}

// NewRobilWorldEmail builds the Robil World bulk email integration provider.
func NewRobilWorldEmail(cfg EmailServiceConfig) (*GenericEmail, error) {
	return newEmailGateway("robilworld", "https://api.robilworld.co.ke/v1/email/send", cfg)
}

// NewSMTPEmail builds an SMTP transport. It reuses the original EmailProvider.
func NewSMTPEmail(cfg EmailServiceConfig) (*EmailProvider, error) {
	const name = "email_smtp"
	if err := requireEmailCredential(name, "SMTPAddr", cfg.SMTPAddr); err != nil {
		return nil, err
	}
	if err := validSMTPAddr(cfg.SMTPAddr); err != nil {
		return nil, configError(name, store.ChannelEmail, err.Error())
	}
	if err := requireEmailFrom(name, cfg.From); err != nil {
		return nil, err
	}
	return NewEmailProvider(EmailConfig{
		From: cfg.From, SMTPAddr: cfg.SMTPAddr, SMTPUsername: cfg.SMTPUsername,
		SMTPPassword: cfg.SMTPPassword, Timeout: cfg.Timeout,
	}), nil
}

// NewHTTPEmail builds the original generic JSON email relay provider.
func NewHTTPEmail(cfg EmailServiceConfig) (*EmailProvider, error) {
	const name = "email_http"
	if err := requireEmailCredential(name, "Endpoint", cfg.Endpoint); err != nil {
		return nil, err
	}
	if !validEndpoint(cfg.Endpoint) {
		return nil, configError(name, store.ChannelEmail, "Endpoint must use HTTPS or loopback HTTP (the URL is contacted directly; check for a missing scheme)")
	}
	if err := requireEmailFrom(name, cfg.From); err != nil {
		return nil, err
	}
	return NewEmailProvider(EmailConfig{From: cfg.From, HTTPEndpoint: cfg.Endpoint, APIKey: cfg.APIKey, Timeout: cfg.Timeout}), nil
}

func validSMTPAddr(addr string) error {
	_, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("SMTPAddr %q must be host:port (e.g. smtp.example.com:587)", strings.TrimSpace(addr))
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("SMTPAddr port %q must be a number between 1 and 65535", port)
	}
	return nil
}
