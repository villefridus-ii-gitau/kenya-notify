package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kenya-notify/kenya-notify/phone"
	"github.com/kenya-notify/kenya-notify/store"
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
	return &AfricasTalkingSMS{cfg: cfg, client: &http.Client{Timeout: cfg.Timeout}}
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
	e164, _, _, err := phone.Normalize(req.Recipient)
	if err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("username", a.cfg.Username)
	form.Set("to", e164)
	form.Set("message", req.Body)
	if a.cfg.SenderID != "" {
		form.Set("from", a.cfg.SenderID)
	}

	endpoint := strings.TrimRight(a.cfg.BaseURL, "/") + "/version1/messaging"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("apiKey", a.cfg.APIKey)

	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := readResponse(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, safeHTTPError("Africa's Talking", resp.StatusCode, raw)
	}

	var parsed struct {
		SMSMessageData struct {
			Recipients []struct {
				StatusCode int    `json:"statusCode"`
				Status     string `json:"status"`
				MessageID  string `json:"messageId"`
				Cost       string `json:"cost"`
			} `json:"Recipients"`
		} `json:"SMSMessageData"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decoding Africa's Talking response: %w", err)
	}
	if len(parsed.SMSMessageData.Recipients) == 0 {
		return nil, fmt.Errorf("Africa's Talking returned no recipient status")
	}
	rec := parsed.SMSMessageData.Recipients[0]
	if rec.StatusCode >= 400 {
		return nil, fmt.Errorf("Africa's Talking rejected recipient: %s (%d)", rec.Status, rec.StatusCode)
	}
	return &DispatchResult{
		Provider:          "africastalking",
		ProviderMessageID: rec.MessageID,
		Status:            "sent",
		Cost:              rec.Cost,
	}, nil
}

// ParseAfricasTalkingWebhook parses both Africa's Talking DLR (id, status, phoneNumber)
// and inbound two-way SMS webhooks (from, text, id).
func ParseAfricasTalkingWebhook(form url.Values) *DeliveryReport {
	statusRaw := strings.ToLower(form.Get("status"))
	st := store.StatusDelivered
	var failReason string
	switch statusRaw {
	case "sent", "submitted":
		st = store.StatusSent
	case "failed", "rejected":
		st = store.StatusFailed
		failReason = form.Get("failureReason")
	}
	raw := map[string]any{}
	for k, v := range form {
		if len(v) > 0 {
			raw[k] = v[0]
		}
	}
	recipient := form.Get("phoneNumber")
	if recipient == "" {
		recipient = form.Get("from")
	}
	return &DeliveryReport{
		Provider:          "africastalking",
		ProviderMessageID: form.Get("id"),
		Status:            st,
		Recipient:         recipient,
		InboundText:       form.Get("text"),
		FailureReason:     failReason,
		OccurredAt:        time.Now().UTC(),
		Raw:               raw,
	}
}
