package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/redaction"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// PayloadFormat selects how an HTTP SMS gateway expects its request body.
type PayloadFormat string

const (
	PayloadJSON  PayloadFormat = "json"
	PayloadForm  PayloadFormat = "form"
	PayloadQuery PayloadFormat = "query"
)

// GenericSMSConfig describes an HTTP(S) SMS gateway. It is the single engine
// behind the named Kenyan and international SMS providers: only field names,
// auth headers and response paths differ between carriers.
type GenericSMSConfig struct {
	Name     string // provider name used in results and errors
	Endpoint string // full send URL
	Sender   string // branded sender ID / shortcode sent to the gateway
	Method   string // POST (default) or GET
	Format   PayloadFormat

	// PhoneFormat controls the recipient value sent upstream: "e164" (default),
	// "msisdn" (2547...) or "local" (07...). Invalid values fail closed.
	PhoneFormat string

	// Headers are sent verbatim; put the exact Authorization/apiKey value here.
	Headers map[string]string
	// Fields are static body/query parameters. String values may contain the
	// placeholders {to}, {message}, {sender} and {message_id}.
	Fields map[string]any

	// ToField, MessageField and SenderField are the dynamic parameter names.
	// An empty name omits that parameter.
	ToField      string
	MessageField string
	SenderField  string

	// IDPaths are dot-separated JSON paths tried in order for the upstream
	// message ID (numeric array indices are supported, e.g. responses.0.messageid).
	IDPaths []string
	// StatusPath + SuccessValues implement API-level success checks on an HTTP 2xx
	// response (e.g. status_code == 200 or status == true).
	StatusPath    string
	SuccessValues []string
	// FailurePaths are dot-separated JSON paths searched for an error description.
	FailurePaths []string
	// CostPath optionally extracts the charged cost from the response.
	CostPath string

	Timeout time.Duration
}

// GenericSMS is a configurable HTTP SMS provider with structured, redacted errors.
type GenericSMS struct {
	cfg    GenericSMSConfig
	client *http.Client
}

// NewGenericSMS validates cfg and returns a ready provider.
func NewGenericSMS(cfg GenericSMSConfig) (*GenericSMS, error) {
	cfg.Format = PayloadFormat(strings.ToLower(strings.TrimSpace(string(cfg.Format))))
	cfg.PhoneFormat = strings.ToLower(strings.TrimSpace(cfg.PhoneFormat))
	p := &GenericSMS{cfg: cfg}
	if err := p.validate(); err != nil {
		return nil, err
	}
	if cfg.Timeout <= 0 {
		p.cfg.Timeout = 15 * time.Second
	}
	if p.cfg.Method == "" {
		p.cfg.Method = http.MethodPost
	}
	if p.cfg.Format == "" {
		p.cfg.Format = PayloadJSON
	}
	if p.cfg.PhoneFormat == "" {
		p.cfg.PhoneFormat = "e164"
	}
	if len(p.cfg.IDPaths) == 0 {
		p.cfg.IDPaths = []string{"messageId", "message_id", "id", "data.id", "responses.0.messageid", "0.messageId"}
	}
	if len(p.cfg.FailurePaths) == 0 {
		p.cfg.FailurePaths = []string{"error", "error_message", "message", "description", "response-description", "responses.0.response-description"}
	}
	p.client = newHTTPClient(p.cfg.Timeout)
	return p, nil
}

func (g *GenericSMS) validate() error {
	if strings.TrimSpace(g.cfg.Name) == "" {
		return configError("generic_sms", store.ChannelSMS, "provider name is required")
	}
	if strings.TrimSpace(g.cfg.Endpoint) == "" {
		return configError(g.cfg.Name, store.ChannelSMS, "endpoint is required")
	}
	if !validEndpoint(g.cfg.Endpoint) {
		return configError(g.cfg.Name, store.ChannelSMS, "endpoint must use HTTPS or loopback HTTP")
	}
	m := strings.ToUpper(g.cfg.Method)
	if m != "" && m != http.MethodPost && m != http.MethodGet {
		return configError(g.cfg.Name, store.ChannelSMS, fmt.Sprintf("unsupported HTTP method %q", g.cfg.Method))
	}
	switch g.cfg.Format {
	case "", PayloadJSON, PayloadForm, PayloadQuery:
	default:
		return configError(g.cfg.Name, store.ChannelSMS, fmt.Sprintf("unsupported payload format %q", g.cfg.Format))
	}
	switch g.cfg.PhoneFormat {
	case "", "e164", "msisdn", "local":
	default:
		return configError(g.cfg.Name, store.ChannelSMS, fmt.Sprintf("unsupported phone format %q", g.cfg.PhoneFormat))
	}
	for name, value := range g.cfg.Headers {
		if !validHeaderField(name, value) {
			return configError(g.cfg.Name, store.ChannelSMS, fmt.Sprintf("invalid custom header %q (header names must be HTTP tokens and values must not contain newlines)", name))
		}
	}
	if g.cfg.MessageField == "" && !hasPlaceholder(g.cfg.Fields, "{message}") {
		return configError(g.cfg.Name, store.ChannelSMS, "MessageField or a field containing {message} is required")
	}
	if g.cfg.ToField == "" && !hasPlaceholder(g.cfg.Fields, "{to}") {
		return configError(g.cfg.Name, store.ChannelSMS, "ToField or a field containing {to} is required")
	}
	return nil
}

func hasPlaceholder(fields map[string]any, token string) bool {
	for _, v := range fields {
		if s, ok := v.(string); ok && strings.Contains(s, token) {
			return true
		}
	}
	return false
}

func (g *GenericSMS) Name() string           { return g.cfg.Name }
func (g *GenericSMS) Channel() store.Channel { return store.ChannelSMS }

// Send delivers one SMS through the configured gateway.
func (g *GenericSMS) Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error) {
	if err := g.validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Body) == "" {
		return nil, rejection(g.cfg.Name, store.ChannelSMS, "message body is required", ErrRejected)
	}
	recipient, err := formatPhone(req.Recipient, g.cfg.PhoneFormat)
	if err != nil {
		return nil, &Error{Provider: g.cfg.Name, Channel: store.ChannelSMS, Code: ErrInvalidRecipient, Message: redactedRecipientError(err), Cause: err}
	}
	vars := map[string]string{
		"{to}":         recipient,
		"{message}":    req.Body,
		"{sender}":     g.sender(),
		"{message_id}": req.MessageID,
	}
	fields := cloneFields(g.cfg.Fields)
	if g.cfg.ToField != "" {
		fields[g.cfg.ToField] = recipient
	}
	if g.cfg.MessageField != "" {
		fields[g.cfg.MessageField] = req.Body
	}
	if g.cfg.SenderField != "" && g.sender() != "" {
		fields[g.cfg.SenderField] = g.sender()
	}
	for k, v := range fields {
		fields[k] = substituteValue(v, vars)
	}

	endpoint := g.cfg.Endpoint
	method := strings.ToUpper(g.cfg.Method)
	if method == "" {
		method = http.MethodPost
	}
	var bodyReader io.Reader
	contentType := ""
	switch g.cfg.Format {
	case PayloadForm:
		values := url.Values{}
		for k, v := range fields {
			values.Set(k, stringify(v))
		}
		bodyReader = strings.NewReader(values.Encode())
		contentType = "application/x-www-form-urlencoded"
	case PayloadQuery:
		u, err := url.Parse(endpoint)
		if err != nil {
			return nil, configError(g.cfg.Name, store.ChannelSMS, "invalid endpoint URL")
		}
		q := u.Query()
		for k, v := range fields {
			q.Set(k, stringify(v))
		}
		u.RawQuery = q.Encode()
		endpoint = u.String()
	default:
		raw, err := json.Marshal(fields)
		if err != nil {
			return nil, configError(g.cfg.Name, store.ChannelSMS, "could not encode JSON payload")
		}
		bodyReader = bytes.NewReader(raw)
		contentType = "application/json"
	}

	httpReq, err := newHTTPRequest(ctx, method, endpoint, bodyReader)
	if err != nil {
		return nil, transportError(g.cfg.Name, store.ChannelSMS, err)
	}
	if contentType != "" {
		httpReq.Header.Set("Content-Type", contentType)
	}
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range g.cfg.Headers {
		httpReq.Header.Set(k, substitute(v, vars))
	}

	resp, err := g.client.Do(httpReq)
	if err != nil {
		return nil, transportError(g.cfg.Name, store.ChannelSMS, err)
	}
	defer resp.Body.Close()
	raw, err := readResponse(resp.Body)
	if err != nil {
		return nil, &Error{Provider: g.cfg.Name, Channel: store.ChannelSMS, Code: ErrUpstream, Message: err.Error(), Cause: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, httpFailure(g.cfg.Name, store.ChannelSMS, resp.StatusCode, raw)
	}

	obj := decodeJSONObject(raw)
	if g.cfg.StatusPath != "" && len(g.cfg.SuccessValues) > 0 {
		value, ok := lookupPath(obj, g.cfg.StatusPath)
		if !ok || !oneOf(stringify(value), g.cfg.SuccessValues) {
			reason := firstPath(obj, g.cfg.FailurePaths)
			if reason == "" {
				reason = fmt.Sprintf("gateway rejected request (status=%s)", stringify(value))
			}
			return nil, rejection(g.cfg.Name, store.ChannelSMS, reason, classifyGatewayCode(reason))
		}
	}
	msgID := "sms_" + req.MessageID
	for _, path := range g.cfg.IDPaths {
		if value, ok := lookupPath(obj, path); ok && stringify(value) != "" {
			msgID = stringify(value)
			break
		}
	}
	res := &DispatchResult{Provider: g.cfg.Name, ProviderMessageID: msgID, Status: "sent"}
	if g.cfg.CostPath != "" {
		if value, ok := lookupPath(obj, g.cfg.CostPath); ok {
			res.Cost = stringify(value)
		}
	}
	return res, nil
}

func (g *GenericSMS) sender() string { return g.cfg.Sender }

// --- helpers -------------------------------------------------------------

func formatPhone(raw, format string) (string, error) {
	e164, msisdn, _, err := phone.Normalize(raw)
	if err != nil {
		return "", err
	}
	switch format {
	case "msisdn":
		return msisdn, nil
	case "local":
		return "0" + msisdn[3:], nil
	default:
		return e164, nil
	}
}

func redactedRecipientError(err error) string {
	msg := redaction.RedactString(err.Error())
	if len(msg) > 160 {
		msg = msg[:160] + "...(truncated)"
	}
	return msg
}

func cloneFields(src map[string]any) map[string]any {
	out := make(map[string]any, len(src)+3)
	for k, v := range src {
		out[k] = v
	}
	return out
}

func substitute(s string, vars map[string]string) string {
	for token, value := range vars {
		s = strings.ReplaceAll(s, token, value)
	}
	return s
}

// substituteValue applies placeholder replacement recursively so providers can
// declare nested payloads (SendGrid personalizations, for example).
func substituteValue(v any, vars map[string]string) any {
	switch x := v.(type) {
	case string:
		return substitute(x, vars)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = substituteValue(val, vars)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = substituteValue(val, vars)
		}
		return out
	default:
		return v
	}
}

func stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case json.Number:
		return string(x)
	default:
		return fmt.Sprint(x)
	}
}

func oneOf(value string, allowed []string) bool {
	for _, a := range allowed {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(a)) {
			return true
		}
	}
	return false
}

// decodeJSONObject accepts both object and single-element array responses
// (MSpace returns a one-element array). Arrays are indexed as "0", "1", ...
func decodeJSONObject(raw []byte) map[string]any {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj
	}
	var arr []any
	if err := json.Unmarshal(raw, &arr); err == nil {
		out := make(map[string]any, len(arr))
		for i, v := range arr {
			out[strconv.Itoa(i)] = v
		}
		return out
	}
	return map[string]any{}
}

// lookupPath resolves dot-separated JSON paths with numeric array indices.
func lookupPath(root map[string]any, path string) (any, bool) {
	if path == "" {
		return nil, false
	}
	var current any = root
	for _, part := range strings.Split(path, ".") {
		switch node := current.(type) {
		case map[string]any:
			v, ok := node[part]
			if !ok {
				return nil, false
			}
			current = v
		case []any:
			idx, err := strconv.Atoi(part)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			current = node[idx]
		default:
			return nil, false
		}
	}
	return current, true
}

func firstPath(obj map[string]any, paths []string) string {
	for _, path := range paths {
		if value, ok := lookupPath(obj, path); ok && stringify(value) != "" {
			return stringify(value)
		}
	}
	return ""
}

// classifyGatewayCode maps common Kenyan gateway error descriptions to codes.
func classifyGatewayCode(reason string) ErrorCode {
	r := strings.ToLower(reason)
	switch {
	case strings.Contains(r, "credential") || strings.Contains(r, "api key") || strings.Contains(r, "apikey") || strings.Contains(r, "unauthor"):
		return ErrAuthentication
	case strings.Contains(r, "balance") || strings.Contains(r, "credit") || strings.Contains(r, "fund"):
		return ErrInsufficientFunds
	case strings.Contains(r, "invalid mobile") || strings.Contains(r, "invalid phone") || strings.Contains(r, "invalid number"):
		return ErrInvalidRecipient
	case strings.Contains(r, "rate") || strings.Contains(r, "throttl"):
		return ErrRateLimited
	default:
		return ErrRejected
	}
}

// WebhookFieldMap maps a provider's JSON DLR payload onto a DeliveryReport.
type WebhookFieldMap struct {
	IDPath        string
	StatusPath    string
	RecipientPath string
	TextPath      string
	FailurePath   string
	StatusSuccess []string // values meaning delivered
	StatusFailed  []string // values meaning failed
}

// ParseJSONWebhook parses an arbitrary JSON DLR/inbound webhook using mapped
// paths. It never returns an error: a malformed payload yields an empty report
// rather than letting an upstream failure crash the webhook handler.
func ParseJSONWebhook(name string, raw []byte, m WebhookFieldMap) *DeliveryReport {
	obj := decodeJSONObject(raw)
	rep := &DeliveryReport{
		Provider:          name,
		ProviderMessageID: firstPath(obj, []string{m.IDPath}),
		Recipient:         firstPath(obj, []string{m.RecipientPath}),
		InboundText:       firstPath(obj, []string{m.TextPath}),
		FailureReason:     firstPath(obj, []string{m.FailurePath}),
		OccurredAt:        timeNowUTC(),
		Raw:               obj,
	}
	statusRaw := firstPath(obj, []string{m.StatusPath})
	status := store.MessageStatus(statusRaw)
	if oneOf(statusRaw, m.StatusSuccess) {
		status = store.StatusDelivered
	} else if oneOf(statusRaw, m.StatusFailed) {
		status = store.StatusFailed
	}
	rep.Status = status
	return rep
}

func timeNowUTC() time.Time { return time.Now().UTC() }
