package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/kenya-notify/kenya-notify/store"
)

// PushConfig configures an FCM HTTP v1 compatible push relay.
type PushConfig struct {
	Endpoint    string
	BearerToken string
	Timeout     time.Duration
}

// PushProvider delivers mobile/web push notifications.
type PushProvider struct {
	cfg    PushConfig
	client *http.Client
}

func NewPushProvider(cfg PushConfig) *PushProvider {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &PushProvider{cfg: cfg, client: &http.Client{Timeout: cfg.Timeout}}
}

func (p *PushProvider) Name() string           { return "fcm_push" }
func (p *PushProvider) Channel() store.Channel { return store.ChannelPush }

func (p *PushProvider) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	payload, _ := json.Marshal(map[string]any{
		"message": map[string]any{
			"token": req.Recipient,
			"notification": map[string]any{
				"title": req.Subject,
				"body":  req.Body,
			},
			"data": req.Metadata,
		},
	})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.cfg.BearerToken != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.cfg.BearerToken)
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := readResponse(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, safeHTTPError("push", resp.StatusCode, raw)
	}
	return &DispatchResult{Provider: "fcm_push", ProviderMessageID: "fcm_" + req.MessageID, Status: "sent"}, nil
}
