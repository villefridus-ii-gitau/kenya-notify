package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/smtp"
	"strings"
	"time"

	"github.com/kenya-notify/kenya-notify/store"
)

// EmailConfig configures either an HTTP email relay (Resend/Postmark/SES relay) or SMTP server.
type EmailConfig struct {
	From         string
	HTTPEndpoint string
	APIKey       string
	SMTPAddr     string
	SMTPUsername string
	SMTPPassword string
	Timeout      time.Duration
}

// EmailProvider sends email notifications.
type EmailProvider struct {
	cfg    EmailConfig
	client *http.Client
}

func NewEmailProvider(cfg EmailConfig) *EmailProvider {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &EmailProvider{cfg: cfg, client: &http.Client{Timeout: cfg.Timeout}}
}

func (e *EmailProvider) Name() string           { return "email" }
func (e *EmailProvider) Channel() store.Channel { return store.ChannelEmail }

func (e *EmailProvider) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	if strings.TrimSpace(e.cfg.From) == "" {
		return nil, configError(e.Name(), store.ChannelEmail, "From address is required")
	}
	if !strings.Contains(req.Recipient, "@") {
		return nil, fmt.Errorf("invalid email recipient %q", req.Recipient)
	}
	subj := req.Subject
	if subj == "" {
		subj = "Notification"
	}
	if e.cfg.HTTPEndpoint != "" {
		payload, _ := json.Marshal(map[string]any{
			"from":    e.cfg.From,
			"to":      []string{req.Recipient},
			"subject": subj,
			"text":    req.Body,
		})
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, e.cfg.HTTPEndpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if e.cfg.APIKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+e.cfg.APIKey)
		}
		resp, err := e.client.Do(httpReq)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		raw, err := readResponse(resp.Body)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, safeHTTPError("email", resp.StatusCode, raw)
		}
		return &DispatchResult{Provider: "email_http", ProviderMessageID: "eml_" + req.MessageID, Status: "sent"}, nil
	}
	if e.cfg.SMTPAddr != "" {
		var auth smtp.Auth
		if e.cfg.SMTPUsername != "" {
			host := strings.Split(e.cfg.SMTPAddr, ":")[0]
			auth = smtp.PlainAuth("", e.cfg.SMTPUsername, e.cfg.SMTPPassword, host)
		}
		msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\n\r\n%s\r\n", e.cfg.From, req.Recipient, subj, req.Body)
		if err := smtp.SendMail(e.cfg.SMTPAddr, auth, e.cfg.From, []string{req.Recipient}, []byte(msg)); err != nil {
			return nil, err
		}
		return &DispatchResult{Provider: "email_smtp", ProviderMessageID: "smtp_" + req.MessageID, Status: "sent"}, nil
	}
	return nil, fmt.Errorf("email provider requires HTTPEndpoint or SMTPAddr")
}
