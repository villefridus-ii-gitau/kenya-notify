package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// TwilioConfig configures Twilio Programmable SMS.
type TwilioConfig struct {
	AccountSID     string
	AuthToken      string
	From           string // Twilio phone number or messaging service SID
	StatusCallback string
	BaseURL        string // default: https://api.twilio.com/2010-04-01/Accounts
	Timeout        time.Duration
}

// TwilioSMS sends SMS via Twilio's Message resource with HTTP Basic auth.
type TwilioSMS struct {
	cfg    TwilioConfig
	client *http.Client
}

// NewTwilioSMS validates credentials and returns a Twilio SMS provider.
func NewTwilioSMS(cfg TwilioConfig) (*TwilioSMS, error) {
	const name = "twilio"
	if strings.TrimSpace(cfg.AccountSID) == "" {
		return nil, configError(name, store.ChannelSMS, "AccountSID is required")
	}
	if strings.TrimSpace(cfg.AuthToken) == "" {
		return nil, configError(name, store.ChannelSMS, "AuthToken is required")
	}
	if strings.TrimSpace(cfg.From) == "" {
		return nil, configError(name, store.ChannelSMS, "From (Twilio number or messaging service SID) is required")
	}
	if cfg.StatusCallback != "" && !validEndpoint(cfg.StatusCallback) {
		return nil, configError(name, store.ChannelSMS, "StatusCallback must be a public HTTPS URL (Twilio calls it from the internet; check for a missing scheme)")
	}
	if cfg.BaseURL != "" && !validEndpoint(cfg.BaseURL) {
		return nil, configError(name, store.ChannelSMS, "BaseURL must use HTTPS or loopback HTTP")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.twilio.com/2010-04-01/Accounts"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &TwilioSMS{cfg: cfg, client: newHTTPClient(cfg.Timeout)}, nil
}

func (t *TwilioSMS) Name() string           { return "twilio" }
func (t *TwilioSMS) Channel() store.Channel { return store.ChannelSMS }

// Send posts to /Accounts/{SID}/Messages.json using form-encoded parameters.
func (t *TwilioSMS) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	if strings.TrimSpace(req.Body) == "" {
		return nil, rejection(t.Name(), store.ChannelSMS, "message body is required", ErrRejected)
	}
	to, err := formatPhone(req.Recipient, "e164")
	if err != nil {
		return nil, &Error{Provider: t.Name(), Channel: store.ChannelSMS, Code: ErrInvalidRecipient, Message: redactedRecipientError(err), Cause: err}
	}
	form := url.Values{}
	form.Set("To", to)
	form.Set("From", t.cfg.From)
	form.Set("Body", req.Body)
	if t.cfg.StatusCallback != "" {
		form.Set("StatusCallback", t.cfg.StatusCallback)
	}
	endpoint := fmt.Sprintf("%s/%s/Messages.json", strings.TrimRight(t.cfg.BaseURL, "/"), url.PathEscape(t.cfg.AccountSID))
	httpReq, err := newHTTPRequest(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, transportError(t.Name(), store.ChannelSMS, err)
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.SetBasicAuth(t.cfg.AccountSID, t.cfg.AuthToken)
	resp, err := t.client.Do(httpReq)
	if err != nil {
		return nil, transportError(t.Name(), store.ChannelSMS, err)
	}
	defer resp.Body.Close()
	raw, err := readResponse(resp.Body)
	if err != nil {
		return nil, &Error{Provider: t.Name(), Channel: store.ChannelSMS, Code: ErrUpstream, Message: err.Error(), Cause: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, httpFailure(t.Name(), store.ChannelSMS, resp.StatusCode, raw)
	}
	var out struct {
		SID          string `json:"sid"`
		Status       string `json:"status"`
		ErrorCode    any    `json:"error_code"`
		ErrorMessage string `json:"error_message"`
		Price        string `json:"price"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, &Error{Provider: t.Name(), Channel: store.ChannelSMS, Code: ErrUpstream, Message: "could not decode Twilio response", Cause: err}
	}
	if strings.EqualFold(out.Status, "failed") || strings.EqualFold(out.Status, "undelivered") {
		reason := out.ErrorMessage
		if reason == "" {
			reason = "Twilio rejected the message (status=" + out.Status + ")"
		}
		return nil, rejection(t.Name(), store.ChannelSMS, reason, twilioErrorCode(out.ErrorCode))
	}
	msgID := out.SID
	if msgID == "" {
		msgID = "tw_" + req.MessageID
	}
	return &DispatchResult{Provider: t.Name(), ProviderMessageID: msgID, Status: "sent", Cost: out.Price}, nil
}

func twilioErrorCode(code any) ErrorCode {
	s := stringify(code)
	if n, err := strconv.Atoi(s); err == nil {
		switch {
		case n == 20003 || n == 20403:
			return ErrAuthentication
		case n == 30007 || n == 30003 || n == 30005:
			return ErrInvalidRecipient
		case n == 30008 || n == 30010:
			return ErrInsufficientFunds
		}
	}
	return ErrRejected
}

// ParseTwilioWebhook normalizes a Twilio status-callback POST into a DeliveryReport.
func ParseTwilioWebhook(form url.Values) *DeliveryReport {
	status := strings.ToLower(formGetCI(form, "MessageStatus"))
	st := store.MessageStatus(status)
	switch status {
	case "delivered":
		st = store.StatusDelivered
	case "sent", "queued", "accepted", "sending":
		st = store.StatusSent
	case "failed", "undelivered", "rejected":
		st = store.StatusFailed
	}
	raw := map[string]any{}
	for k, v := range form {
		if len(v) > 0 {
			raw[k] = v[0]
		}
	}
	errMsg := formGetCI(form, "ErrorMessage")
	if errMsg == "" && formGetCI(form, "ErrorCode") != "" {
		errMsg = "Twilio error " + formGetCI(form, "ErrorCode")
	}
	return &DeliveryReport{
		Provider: "twilio", ProviderMessageID: formGetCI(form, "MessageSid"), Status: st,
		Recipient: formGetCI(form, "To"), FailureReason: errMsg, OccurredAt: time.Now().UTC(), Raw: raw,
	}
}
