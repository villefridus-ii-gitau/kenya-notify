package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// WhatsAppConfig configures Meta WhatsApp Business Cloud API.
type WhatsAppConfig struct {
	PhoneNumberID string
	AccessToken   string
	AppSecret     string
	BaseURL       string // Default: https://graph.facebook.com/v26.0
	Timeout       time.Duration
}

// WhatsAppTemplate describes an approved Meta template message. Use templates
// for the first message to a customer (outside the 24-hour service window).
type WhatsAppTemplate struct {
	Name       string
	Language   string           // default: en
	Components []map[string]any // optional header/button components
	Parameters []string         // ordered body placeholders {{1}}, {{2}}, ...
}

// WhatsAppSendOptions selects the native Meta message type.
type WhatsAppSendOptions struct {
	Template   *WhatsAppTemplate
	Buttons    []string // up to 3 quick-reply buttons (24-hour window only)
	PreviewURL bool
	ReplyToWID string
}

// WhatsAppCloud sends WhatsApp messages via Meta's native Cloud API and
// verifies X-Hub-Signature-256 webhooks.
type WhatsAppCloud struct {
	cfg    WhatsAppConfig
	client *http.Client
}

// NewWhatsAppCloud builds a Meta Cloud API provider. Credentials are checked
// on first Send; NewWhatsAppCloudValidated checks them eagerly for setup flows.
func NewWhatsAppCloud(cfg WhatsAppConfig) *WhatsAppCloud {
	cfg.AccessToken = strings.TrimSpace(cfg.AccessToken)
	cfg.PhoneNumberID = strings.TrimSpace(cfg.PhoneNumberID)
	cfg.BaseURL = strings.TrimSpace(cfg.BaseURL)
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://graph.facebook.com/v26.0"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &WhatsAppCloud{cfg: cfg, client: newHTTPClient(cfg.Timeout)}
}

// NewWhatsAppCloudValidated returns a provider only when Meta credentials are set.
func NewWhatsAppCloudValidated(cfg WhatsAppConfig) (*WhatsAppCloud, error) {
	w := NewWhatsAppCloud(cfg)
	if err := w.validate(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *WhatsAppCloud) validate() error {
	var issues []string
	phoneID := strings.TrimSpace(w.cfg.PhoneNumberID)
	if phoneID == "" {
		issues = append(issues, "PhoneNumberID is required")
	} else if !isAllDigits(phoneID) {
		issues = append(issues, fmt.Sprintf("PhoneNumberID %q must be numeric only (it is the digits-only ID from Meta Business settings, not a phone number or token)", phoneID))
	}
	if strings.TrimSpace(w.cfg.AccessToken) == "" {
		issues = append(issues, "AccessToken (Meta API key) is required")
	} else if strings.ContainsFunc(w.cfg.AccessToken, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }) {
		issues = append(issues, "AccessToken contains whitespace (it was probably copied with surrounding text or a line break; paste only the token itself)")
	}
	if !validEndpoint(w.cfg.BaseURL) {
		issues = append(issues, "BaseURL must use HTTPS or loopback HTTP")
	} else if strings.HasSuffix(strings.TrimRight(strings.TrimSpace(w.cfg.BaseURL), "/"), "/messages") {
		issues = append(issues, "BaseURL must not end with /messages (the phone-number ID and /messages path are appended automatically)")
	}
	if len(issues) > 0 {
		return configError(w.Name(), store.ChannelWhatsApp, strings.Join(issues, "; "))
	}
	return nil
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

func (w *WhatsAppCloud) Name() string           { return "whatsapp_cloud" }
func (w *WhatsAppCloud) Channel() store.Channel { return store.ChannelWhatsApp }

// Send delivers a plain-text WhatsApp message (only inside the 24-hour window).
func (w *WhatsAppCloud) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	return w.SendWithOptions(ctx, req, WhatsAppSendOptions{})
}

// SendTemplate sends an approved Meta template message (valid at any time).
func (w *WhatsAppCloud) SendTemplate(ctx context.Context, req DispatchRequest, tpl WhatsAppTemplate) (*DispatchResult, error) {
	return w.SendWithOptions(ctx, req, WhatsAppSendOptions{Template: &tpl})
}

// SendWithOptions builds the full native Meta /{phone-number-id}/messages payload.
func (w *WhatsAppCloud) SendWithOptions(ctx context.Context, req DispatchRequest, opts WhatsAppSendOptions) (*DispatchResult, error) {
	if err := w.validate(); err != nil {
		return nil, err
	}
	_, msisdn, _, err := phone.Normalize(req.Recipient)
	if err != nil {
		return nil, &Error{Provider: w.Name(), Channel: store.ChannelWhatsApp, Code: ErrInvalidRecipient, Message: redactedRecipientError(err), Cause: err}
	}
	payload := map[string]any{
		"messaging_product": "whatsapp",
		"to":                msisdn,
	}

	switch {
	case opts.Template != nil && strings.TrimSpace(opts.Template.Name) == "":
		return nil, configError(w.Name(), store.ChannelWhatsApp, "template name is required when sending a WhatsApp template (got an empty Template.Name; falling back to plain text would fail outside the 24-hour window)")

	case opts.Template != nil && strings.TrimSpace(opts.Template.Name) != "":
		lang := opts.Template.Language
		if lang == "" {
			lang = "en"
		}
		tpl := map[string]any{"name": opts.Template.Name, "language": map[string]any{"code": lang}}
		if len(opts.Template.Parameters) > 0 || len(opts.Template.Components) > 0 {
			components := make([]map[string]any, 0, len(opts.Template.Components)+1)
			components = append(components, opts.Template.Components...)
			if len(opts.Template.Parameters) > 0 {
				params := make([]any, 0, len(opts.Template.Parameters))
				for _, p := range opts.Template.Parameters {
					params = append(params, map[string]any{"type": "text", "text": p})
				}
				components = append(components, map[string]any{"type": "body", "parameters": params})
			}
			tpl["components"] = components
		}
		payload["type"] = "template"
		payload["template"] = tpl

	case len(opts.Buttons) > 0:
		if len(opts.Buttons) > 3 {
			return nil, configError(w.Name(), store.ChannelWhatsApp, fmt.Sprintf("WhatsApp quick-reply supports at most 3 buttons (got %d); remove the extras instead of having them silently dropped", len(opts.Buttons)))
		}
		if strings.TrimSpace(req.Body) == "" {
			return nil, rejection(w.Name(), store.ChannelWhatsApp, "message body is required for an interactive WhatsApp message", ErrRejected)
		}
		if utf8.RuneCountInString(req.Body) > 1024 {
			return nil, configError(w.Name(), store.ChannelWhatsApp, "interactive WhatsApp body text exceeds the 1024 character limit")
		}
		buttons := make([]map[string]any, 0, 3)
		for i, label := range opts.Buttons {
			if strings.TrimSpace(label) == "" {
				return nil, configError(w.Name(), store.ChannelWhatsApp, fmt.Sprintf("button %d label is blank; WhatsApp requires a title for every button", i+1))
			}
			if utf8.RuneCountInString(label) > 20 {
				return nil, configError(w.Name(), store.ChannelWhatsApp, fmt.Sprintf("button %d label %q exceeds WhatsApp's 20 character title limit", i+1, label))
			}
			buttons = append(buttons, map[string]any{"type": "reply", "reply": map[string]any{"id": strconv.Itoa(i + 1), "title": label}})
		}
		payload["type"] = "interactive"
		payload["interactive"] = map[string]any{
			"type":   "button",
			"body":   map[string]any{"text": req.Body},
			"action": map[string]any{"buttons": buttons},
		}

	default:
		if strings.TrimSpace(req.Body) == "" {
			return nil, rejection(w.Name(), store.ChannelWhatsApp, "message body is required", ErrRejected)
		}
		if utf8.RuneCountInString(req.Body) > 4096 {
			return nil, configError(w.Name(), store.ChannelWhatsApp, "WhatsApp text body exceeds the 4096 character limit; split the message or use a template")
		}
		text := map[string]any{"body": req.Body, "preview_url": opts.PreviewURL}
		payload["type"] = "text"
		payload["text"] = text
	}
	if opts.ReplyToWID != "" {
		payload["context"] = map[string]any{"message_id": opts.ReplyToWID}
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, configError(w.Name(), store.ChannelWhatsApp, "could not encode WhatsApp payload")
	}
	endpoint := fmt.Sprintf("%s/%s/messages", strings.TrimRight(w.cfg.BaseURL, "/"), w.cfg.PhoneNumberID)
	httpReq, err := newHTTPRequest(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, transportError(w.Name(), store.ChannelWhatsApp, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+w.cfg.AccessToken)
	resp, err := w.client.Do(httpReq)
	if err != nil {
		return nil, transportError(w.Name(), store.ChannelWhatsApp, err)
	}
	defer resp.Body.Close()
	body, err := readResponse(resp.Body)
	if err != nil {
		return nil, &Error{Provider: w.Name(), Channel: store.ChannelWhatsApp, Code: ErrUpstream, Message: err.Error(), Cause: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, httpFailure(w.Name(), store.ChannelWhatsApp, resp.StatusCode, body)
	}
	var out struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
		Error struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &out)
	if out.Error.Message != "" {
		return nil, rejection(w.Name(), store.ChannelWhatsApp, out.Error.Message, whatsAppErrorCode(out.Error.Code))
	}
	msgID := "wamid_" + req.MessageID
	if len(out.Messages) > 0 && out.Messages[0].ID != "" {
		msgID = out.Messages[0].ID
	}
	return &DispatchResult{Provider: w.Name(), ProviderMessageID: msgID, Status: "sent"}, nil
}

func whatsAppErrorCode(code int) ErrorCode {
	switch code {
	case 190, 193:
		return ErrAuthentication
	case 131047:
		return ErrRejected // 24-hour window violation: use a template
	case 131026:
		return ErrInvalidRecipient
	case 131042:
		return ErrInsufficientFunds
	default:
		return ErrRejected
	}
}

// --- native Meta webhook parsing ------------------------------------------

// ParseWhatsAppWebhook converts a real Meta Cloud webhook payload into
// normalized delivery reports (status updates and/or inbound customer replies).
// Meta batches multiple changes in one POST; every event is returned.
func ParseWhatsAppWebhook(raw []byte) ([]*DeliveryReport, error) {
	var body struct {
		Object string `json:"object"`
		Entry  []struct {
			ID      string `json:"id"`
			Changes []struct {
				Field string `json:"field"`
				Value struct {
					MessagingProduct string `json:"messaging_product"`
					Metadata         struct {
						DisplayName   string `json:"display_phone_number"`
						PhoneNumberID string `json:"phone_number_id"`
					} `json:"metadata"`
					Contacts []struct {
						WAID    string `json:"wa_id"`
						Profile struct {
							Name string `json:"name"`
						} `json:"profile"`
					} `json:"contacts"`
					Messages []struct {
						From      string `json:"from"`
						ID        string `json:"id"`
						Timestamp string `json:"timestamp"`
						Type      string `json:"type"`
						Text      struct {
							Body string `json:"body"`
						} `json:"text"`
						Button struct {
							Text string `json:"text"`
						} `json:"button"`
						Interactive struct {
							ButtonReply struct {
								Title string `json:"title"`
							} `json:"button_reply"`
						} `json:"interactive"`
					} `json:"messages"`
					Statuses []struct {
						ID          string `json:"id"`
						Status      string `json:"status"`
						Timestamp   string `json:"timestamp"`
						RecipientID string `json:"recipient_id"`
						Errors      []struct {
							Title string `json:"title"`
						} `json:"errors"`
					} `json:"statuses"`
				} `json:"value"`
			} `json:"changes"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("decoding WhatsApp webhook: %w", err)
	}
	now := time.Now().UTC()
	var reports []*DeliveryReport
	for _, entry := range body.Entry {
		for _, change := range entry.Changes {
			val := change.Value
			names := map[string]string{}
			for _, c := range val.Contacts {
				names[c.WAID] = c.Profile.Name
			}
			for _, s := range val.Statuses {
				st := whatsAppStatus(s.Status)
				reason := ""
				for _, e := range s.Errors {
					if e.Title != "" {
						reason = e.Title
						break
					}
				}
				reports = append(reports, &DeliveryReport{
					Provider: w_name(), ProviderMessageID: s.ID, Status: st,
					Recipient: s.RecipientID, FailureReason: reason, OccurredAt: parseMetaTime(s.Timestamp, now),
					Raw: map[string]any{
						"phone_number_id":      val.Metadata.PhoneNumberID,
						"display_phone_number": val.Metadata.DisplayName,
						"status":               s.Status,
					},
				})
			}
			for _, m := range val.Messages {
				text := m.Text.Body
				switch m.Type {
				case "button":
					text = m.Button.Text
				case "interactive":
					text = m.Interactive.ButtonReply.Title
				}
				reports = append(reports, &DeliveryReport{
					Provider: w_name(), ProviderMessageID: m.ID,
					Recipient: m.From, InboundText: text, OccurredAt: parseMetaTime(m.Timestamp, now),
					Raw: map[string]any{
						"phone_number_id": val.Metadata.PhoneNumberID,
						"contact_name":    names[m.From],
						"type":            m.Type,
					},
				})
			}
		}
	}
	return reports, nil
}

func w_name() string { return "whatsapp_cloud" }

func whatsAppStatus(raw string) store.MessageStatus {
	switch strings.ToLower(raw) {
	case "sent":
		return store.StatusSent
	case "delivered":
		return store.StatusDelivered
	case "read":
		return store.StatusRead
	case "failed", "undelivered":
		return store.StatusFailed
	default:
		return store.MessageStatus(strings.ToLower(raw))
	}
}

func parseMetaTime(raw string, fallback time.Time) time.Time {
	if raw == "" {
		return fallback
	}
	if sec, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Unix(sec, 0).UTC()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC()
	}
	return fallback
}

// ResolveWhatsAppPhoneNumberID discovers the first accessible WABA phone
// number ID from a Meta access token. Use it when the caller has only the key:
//
//	id, err := provider.ResolveWhatsAppPhoneNumberID(ctx, token, "")
//	client, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{MetaAPIKey: token, PhoneNumberID: id, ...})
func ResolveWhatsAppPhoneNumberID(ctx context.Context, accessToken, baseURL string) (string, error) {
	if strings.TrimSpace(accessToken) == "" {
		return "", configError("whatsapp_cloud", store.ChannelWhatsApp, "AccessToken (Meta API key) is required")
	}
	if baseURL == "" {
		baseURL = "https://graph.facebook.com/v26.0"
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/me/phone_numbers?fields=id,verified_name"
	httpReq, err := newHTTPRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", transportError("whatsapp_cloud", store.ChannelWhatsApp, err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+accessToken)
	client := newHTTPClient(15 * time.Second)
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", transportError("whatsapp_cloud", store.ChannelWhatsApp, err)
	}
	defer resp.Body.Close()
	raw, err := readResponse(resp.Body)
	if err != nil {
		return "", &Error{Provider: "whatsapp_cloud", Channel: store.ChannelWhatsApp, Code: ErrUpstream, Message: err.Error(), Cause: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", httpFailure("whatsapp_cloud", store.ChannelWhatsApp, resp.StatusCode, raw)
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", &Error{Provider: "whatsapp_cloud", Channel: store.ChannelWhatsApp, Code: ErrUpstream, Message: "could not decode Meta phone-number response", Cause: err}
	}
	if len(out.Data) == 0 || out.Data[0].ID == "" {
		return "", configError("whatsapp_cloud", store.ChannelWhatsApp, "no WhatsApp phone number found for this access token")
	}
	return out.Data[0].ID, nil
}

// VerifyWhatsAppSignature checks Meta's X-Hub-Signature-256 header in constant
// time. Unlike a permissive implementation, an empty secret is rejected: a
// misconfigured deployment must not accept unsigned webhooks.
func VerifyWhatsAppSignature(secret string, body []byte, header string) bool {
	return VerifySharedSecret(secret, body, header)
}

// SignWhatsAppPayload computes a Meta X-Hub-Signature-256 header value.
func SignWhatsAppPayload(secret string, body []byte) string {
	return SignSharedSecret(secret, body)
}
