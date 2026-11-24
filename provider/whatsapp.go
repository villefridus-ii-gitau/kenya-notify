package provider

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kenya-notify/kenya-notify/phone"
	"github.com/kenya-notify/kenya-notify/store"
)

// WhatsAppConfig configures Meta WhatsApp Business Cloud API.
type WhatsAppConfig struct {
	PhoneNumberID string
	AccessToken   string
	AppSecret     string
	BaseURL       string // Default: https://graph.facebook.com/v19.0
	Timeout       time.Duration
}

// WhatsAppCloud sends WhatsApp text messages via Meta Cloud API & verifies X-Hub-Signature-256.
type WhatsAppCloud struct {
	cfg    WhatsAppConfig
	client *http.Client
}

func NewWhatsAppCloud(cfg WhatsAppConfig) *WhatsAppCloud {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://graph.facebook.com/v19.0"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &WhatsAppCloud{cfg: cfg, client: &http.Client{Timeout: cfg.Timeout}}
}

func (w *WhatsAppCloud) Name() string           { return "whatsapp_cloud" }
func (w *WhatsAppCloud) Channel() store.Channel { return store.ChannelWhatsApp }

func (w *WhatsAppCloud) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	_, msisdn, _, err := phone.Normalize(req.Recipient)
	if err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(map[string]any{
		"messaging_product": "whatsapp",
		"to":                msisdn,
		"type":              "text",
		"text":              map[string]any{"body": req.Body},
	})
	endpoint := fmt.Sprintf("%s/%s/messages", strings.TrimRight(w.cfg.BaseURL, "/"), w.cfg.PhoneNumberID)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+w.cfg.AccessToken)
	resp, err := w.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("WhatsApp Cloud HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var out struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(raw, &out)
	msgID := "wamid_" + req.MessageID
	if len(out.Messages) > 0 && out.Messages[0].ID != "" {
		msgID = out.Messages[0].ID
	}
	return &DispatchResult{Provider: "whatsapp_cloud", ProviderMessageID: msgID, Status: "sent"}, nil
}

// VerifyWhatsAppSignature checks Meta's X-Hub-Signature-256 header in constant time.
func VerifyWhatsAppSignature(secret string, body []byte, header string) bool {
	if secret == "" {
		return true
	}
	hexSig := strings.TrimPrefix(strings.TrimSpace(header), "sha256=")
	got, err := hex.DecodeString(hexSig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// SignWhatsAppPayload computes a Meta X-Hub-Signature-256 header value.
func SignWhatsAppPayload(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
