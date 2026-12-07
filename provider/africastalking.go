package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// AfricasTalkingConfig configures Africa's Talking SMS API (production or sandbox).
type AfricasTalkingConfig struct {
	Username string
	APIKey   string
	SenderID string
	BaseURL  string // Default: https://api.africastalking.com
	Timeout  time.Duration
}

// AfricasTalkingSMS implements Provider for Africa's Talking Bulk SMS & DLR/inbound parsing.
type AfricasTalkingSMS struct {
	cfg    AfricasTalkingConfig
	client *http.Client
}

// NewAfricasTalkingSMS creates an Africa's Talking SMS provider.
func NewAfricasTalkingSMS(cfg AfricasTalkingConfig) *AfricasTalkingSMS {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.africastalking.com"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &AfricasTalkingSMS{cfg: cfg, client: newHTTPClient(cfg.Timeout)}
}

func (a *AfricasTalkingSMS) Name() string           { return "africastalking" }
func (a *AfricasTalkingSMS) Channel() store.Channel { return store.ChannelSMS }

// Send transmits an SMS via Africa's Talking POST /version1/messaging.
func (a *AfricasTalkingSMS) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	if strings.TrimSpace(a.cfg.Username) == "" {
		return nil, configError(a.Name(), store.ChannelSMS, "Username is required")
	}
	if strings.TrimSpace(a.cfg.APIKey) == "" {
		return nil, configError(a.Name(), store.ChannelSMS, "APIKey is required")
	}
	if strings.TrimSpace(req.Body) == "" {
		return nil, rejection(a.Name(), a.Channel(), "message body is required", ErrRejected)
	}
	e164, _, _, err := phone.Normalize(req.Recipient)
	if err != nil {
		return nil, &Error{Provider: a.Name(), Channel: a.Channel(), Code: ErrInvalidRecipient, Message: "invalid Kenyan phone number", Cause: err}
	}
	form := url.Values{}
	form.Set("username", a.cfg.Username)
	form.Set("to", e164)
	form.Set("message", req.Body)
	if a.cfg.SenderID != "" {
		form.Set("from", a.cfg.SenderID)
	}

	endpoint := strings.TrimRight(a.cfg.BaseURL, "/") + "/version1/messaging"
	httpReq, err := newHTTPRequest(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, configError(a.Name(), a.Channel(), err.Error())
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("apiKey", a.cfg.APIKey)

	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, transportError(a.Name(), a.Channel(), err)
	}
	defer resp.Body.Close()
	raw, err := readResponse(resp.Body)
	if err != nil {
		return nil, &Error{Provider: a.Name(), Channel: a.Channel(), Code: ErrUpstream, Message: "could not read provider response", Cause: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, httpFailure(a.Name(), a.Channel(), resp.StatusCode, raw)
	}

	var parsed struct {
		SMSMessageData struct {
			Recipients []struct {
				StatusCode int    `json:"statusCode"`
				MessageID  string `json:"messageId"`
				Cost       string `json:"cost"`
			} `json:"Recipients"`
		} `json:"SMSMessageData"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, &Error{Provider: a.Name(), Channel: a.Channel(), Code: ErrUpstream, Message: "could not decode provider response", Cause: err}
	}
	if len(parsed.SMSMessageData.Recipients) == 0 {
		return nil, rejection(a.Name(), a.Channel(), "provider returned no recipient status", ErrUpstream)
	}
	rec := parsed.SMSMessageData.Recipients[0]
	if rec.StatusCode < 100 || rec.StatusCode > 102 {
		code := ErrRejected
		switch rec.StatusCode {
		case 403, 404:
			code = ErrInvalidRecipient
		case 405:
			code = ErrInsufficientFunds
		case 500, 501:
			code = ErrUpstream
		}
		return nil, rejection(a.Name(), a.Channel(), fmt.Sprintf("provider rejected recipient (status %d)", rec.StatusCode), code)
	}
	if rec.MessageID == "" {
		return nil, rejection(a.Name(), a.Channel(), "provider omitted the message ID", ErrUpstream)
	}
	return &DispatchResult{
		Provider:          "africastalking",
		ProviderMessageID: rec.MessageID,
		Status:            "sent",
		Cost:              rec.Cost,
	}, nil
}

// formGetCI reads a form value case-insensitively, so sandbox/manual
// webhooks using "PhoneNumber" or "ID" behave like the canonical keys.
func formGetCI(form url.Values, key string) string {
	if v := form.Get(key); v != "" {
		return v
	}
	for k, vals := range form {
		if strings.EqualFold(k, key) && len(vals) > 0 {
			return vals[0]
		}
	}
	return ""
}

// ParseAfricasTalkingWebhook parses both Africa's Talking DLR (id, status, phoneNumber)
// and inbound two-way SMS webhooks (from, text, id).
func ParseAfricasTalkingWebhook(form url.Values) *DeliveryReport {
	statusRaw := strings.ToLower(strings.TrimSpace(formGetCI(form, "status")))
	var st store.MessageStatus
	var failReason string
	switch statusRaw {
	case "sent", "submitted", "buffered":
		st = store.StatusSent
	case "success", "delivered":
		st = store.StatusDelivered
	case "failed", "rejected", "expired":
		st = store.StatusFailed
		failReason = formGetCI(form, "failureReason")
	}
	raw := map[string]any{}
	for k, v := range form {
		if len(v) > 0 {
			raw[k] = v[0]
		}
	}
	recipient := formGetCI(form, "phoneNumber")
	if recipient == "" {
		recipient = formGetCI(form, "from")
	}
	return &DeliveryReport{
		Provider:          "africastalking",
		ProviderMessageID: formGetCI(form, "id"),
		Status:            st,
		Recipient:         recipient,
		InboundText:       formGetCI(form, "text"),
		FailureReason:     failReason,
		OccurredAt:        time.Now().UTC(),
		Raw:               raw,
	}
}
