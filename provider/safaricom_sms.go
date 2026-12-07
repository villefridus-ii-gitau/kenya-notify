package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// SafaricomSMSConfig configures direct Safaricom/Kenyan bulk SMS JSON gateways.
type SafaricomSMSConfig struct {
	Endpoint string
	Token    string
	SenderID string
	Timeout  time.Duration
}

// SafaricomSMS sends SMS via Safaricom-compatible JSON gateway endpoints.
type SafaricomSMS struct {
	cfg    SafaricomSMSConfig
	client *http.Client
}

func NewSafaricomSMS(cfg SafaricomSMSConfig) *SafaricomSMS {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &SafaricomSMS{cfg: cfg, client: newHTTPClient(cfg.Timeout)}
}

func (s *SafaricomSMS) Name() string           { return "safaricom_sms" }
func (s *SafaricomSMS) Channel() store.Channel { return store.ChannelSMS }

func (s *SafaricomSMS) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	if strings.TrimSpace(s.cfg.Endpoint) == "" {
		return nil, configError(s.Name(), store.ChannelSMS, "Endpoint is required")
	}
	if strings.TrimSpace(req.Body) == "" {
		return nil, rejection(s.Name(), store.ChannelSMS, "message body is required", ErrRejected)
	}
	_, msisdn, _, err := phone.Normalize(req.Recipient)
	if err != nil {
		return nil, &Error{Provider: s.Name(), Channel: store.ChannelSMS, Code: ErrInvalidRecipient, Message: redactedRecipientError(err), Cause: err}
	}
	payload, _ := json.Marshal(map[string]any{
		"sender":    s.cfg.SenderID,
		"msisdn":    msisdn,
		"message":   req.Body,
		"reference": req.MessageID,
	})
	httpReq, err := newHTTPRequest(ctx, http.MethodPost, strings.TrimSpace(s.cfg.Endpoint), bytes.NewReader(payload))
	if err != nil {
		return nil, configError(s.Name(), s.Channel(), err.Error())
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if s.cfg.Token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+s.cfg.Token)
	}
	resp, err := s.client.Do(httpReq)
	if err != nil {
		return nil, transportError(s.Name(), s.Channel(), err)
	}
	defer resp.Body.Close()
	raw, err := readResponse(resp.Body)
	if err != nil {
		return nil, &Error{Provider: s.Name(), Channel: store.ChannelSMS, Code: ErrUpstream, Message: "could not read provider response", Cause: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, httpFailure(s.Name(), s.Channel(), resp.StatusCode, raw)
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	msgID, _ := out["message_id"].(string)
	if msgID == "" {
		msgID = "saf_" + req.MessageID
	}
	return &DispatchResult{Provider: "safaricom_sms", ProviderMessageID: msgID, Status: "sent"}, nil
}
