package provider

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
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
	return &EmailProvider{cfg: cfg, client: newHTTPClient(cfg.Timeout)}
}

func (e *EmailProvider) Name() string           { return "email" }
func (e *EmailProvider) Channel() store.Channel { return store.ChannelEmail }

func (e *EmailProvider) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	from, err := mail.ParseAddress(e.cfg.From)
	if err != nil {
		return nil, configError(e.Name(), store.ChannelEmail, "a valid From address is required")
	}
	to, err := mail.ParseAddress(req.Recipient)
	if err != nil || strings.ContainsAny(req.Recipient, "\r\n") {
		return nil, rejection(e.Name(), store.ChannelEmail, "invalid email recipient", ErrInvalidRecipient)
	}
	subj := req.Subject
	if strings.ContainsAny(subj, "\r\n") {
		return nil, rejection(e.Name(), store.ChannelEmail, "invalid email subject", ErrRejected)
	}
	if subj == "" {
		subj = "Notification"
	}
	if strings.TrimSpace(req.Body) == "" {
		return nil, rejection(e.Name(), store.ChannelEmail, "message body is required", ErrRejected)
	}
	if e.cfg.HTTPEndpoint != "" {
		payload, _ := json.Marshal(map[string]any{
			"from":    e.cfg.From,
			"to":      []string{to.Address},
			"subject": subj,
			"text":    req.Body,
		})
		httpReq, err := newHTTPRequest(ctx, http.MethodPost, e.cfg.HTTPEndpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, configError(e.Name(), store.ChannelEmail, err.Error())
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if e.cfg.APIKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+e.cfg.APIKey)
		}
		resp, err := e.client.Do(httpReq)
		if err != nil {
			return nil, transportError(e.Name(), store.ChannelEmail, err)
		}
		defer resp.Body.Close()
		raw, err := readResponse(resp.Body)
		if err != nil {
			return nil, &Error{Provider: e.Name(), Channel: store.ChannelEmail, Code: ErrUpstream, Message: "could not read email provider response", Cause: err}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, httpFailure(e.Name(), store.ChannelEmail, resp.StatusCode, raw)
		}
		return &DispatchResult{Provider: "email_http", ProviderMessageID: "eml_" + req.MessageID, Status: "sent"}, nil
	}
	if e.cfg.SMTPAddr != "" {
		if err := e.sendSMTP(ctx, from, to, subj, req.Body); err != nil {
			return nil, transportError("email_smtp", store.ChannelEmail, err)
		}
		return &DispatchResult{Provider: "email_smtp", ProviderMessageID: "smtp_" + req.MessageID, Status: "sent"}, nil
	}
	return nil, fmt.Errorf("email provider requires HTTPEndpoint or SMTPAddr")
}

func (e *EmailProvider) sendSMTP(ctx context.Context, from, to *mail.Address, subject, body string) error {
	host, _, err := net.SplitHostPort(e.cfg.SMTPAddr)
	if err != nil {
		return fmt.Errorf("SMTP address must be host:port")
	}
	ctx, cancel := context.WithTimeout(ctx, e.cfg.Timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", e.cfg.SMTPAddr)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
		return err
	}
	if e.cfg.SMTPUsername != "" {
		if err := client.Auth(smtp.PlainAuth("", e.cfg.SMTPUsername, e.cfg.SMTPPassword, host)); err != nil {
			return err
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return err
	}
	if err := client.Rcpt(to.Address); err != nil {
		return err
	}
	data, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(data, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n",
		from, to, mime.QEncoding.Encode("UTF-8", subject)); err != nil {
		return err
	}
	encoded := quotedprintable.NewWriter(data)
	if _, err := encoded.Write([]byte(body)); err != nil {
		return err
	}
	if err := encoded.Close(); err != nil {
		return err
	}
	// Closing DATA waits for the relay to accept the message.
	return data.Close()
}
