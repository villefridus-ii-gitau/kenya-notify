// Package api exposes Kenya Notify over HTTP/JSON alongside the embedded
// Kenya Notify Studio UI and one-line Mount onto any host *http.ServeMux.
package api

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
	"github.com/villefridus-ii-gitau/kenya-notify/engine"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/routes"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/templates"
	"github.com/villefridus-ii-gitau/kenya-notify/ui"
	"github.com/villefridus-ii-gitau/kenya-notify/verify"
)

// DefaultMaxBodyBytes bounds request bodies (webhooks, sends, templates).
const DefaultMaxBodyBytes int64 = 1 << 20 // 1 MiB

const maxBatchMessages = 100

// MountOptions configures mounting Kenya Notify onto an existing *http.ServeMux.
type MountOptions struct {
	Prefix               string // Optional prefix such as "/api/notify"
	WhatsAppSecret       string // Meta X-Hub-Signature-256 secret
	WhatsAppVerifyToken  string // Meta hub.verify_token for the GET challenge
	AfricasTalkingSecret string // HMAC secret for Africa's Talking webhooks
	GenericSecret        string // HMAC secret for generic JSON webhooks
	WebhookTenantID      string // Tenant bound to the Meta and Africa's Talking endpoints
	HTTPBearerToken      string // Administrative API credential, inherited from the hub by default
	TrustHTTPMiddleware  bool   // Host middleware authenticates the embedded API
	MaxBodyBytes         int64  // Request body limit (default 1 MiB)
}

// Server exposes Kenya Notify REST endpoints & Studio UI.
type Server struct {
	Hub                  *notify.NotifyHub
	WhatsAppSecret       string
	WhatsAppVerifyToken  string
	AfricasTalkingSecret string
	GenericSecret        string
	webhookTenant        string
	tokenHash            [sha256.Size]byte
	requireToken         bool
	trustHost            bool
	maxBodyBytes         int64
	mux                  *http.ServeMux
	handler              http.Handler
}

// NewServer constructs an HTTP Server bound to hub. Webhook secrets are
// inherited from hub.WebhookSecrets unless overridden in MountOptions.
func NewServer(hub *notify.NotifyHub) *Server {
	s := &Server{Hub: hub, maxBodyBytes: DefaultMaxBodyBytes, webhookTenant: "default", mux: http.NewServeMux()}
	if hub != nil {
		s.WhatsAppSecret = hub.WebhookSecrets.WhatsAppAppSecret
		s.WhatsAppVerifyToken = hub.WebhookSecrets.WhatsAppVerifyToken
		s.AfricasTalkingSecret = hub.WebhookSecrets.AfricasTalkingSecret
		s.GenericSecret = hub.WebhookSecrets.GenericSecret
		if hub.WebhookSecrets.TenantID != "" {
			s.webhookTenant = hub.WebhookSecrets.TenantID
		}
		s.setBearerToken(hub.HTTPBearerToken)
		s.trustHost = hub.TrustHTTPMiddleware || len(hub.Mocks) > 0
		if hub.WebhookMaxBodyBytes > 0 {
			s.maxBodyBytes = hub.WebhookMaxBodyBytes
		}
	}
	s.registerRoutes()
	s.handler = s.securityHeaders(recoverPanics(s.authorize(s.limitBody(http.NewCrossOriginProtection().Handler(s.mux)))))
	return s
}

// Mount attaches Kenya Notify endpoints onto mux under opts.Prefix.
func Mount(mux *http.ServeMux, hub *notify.NotifyHub, opts MountOptions) (*Server, error) {
	if mux == nil || hub == nil {
		return nil, fmt.Errorf("mux and hub are required")
	}
	if opts.MaxBodyBytes < 0 {
		return nil, fmt.Errorf("kenya-notify: MaxBodyBytes must not be negative (got %d); use 0 for the 1 MiB default", opts.MaxBodyBytes)
	}
	rawPrefix := strings.TrimSpace(opts.Prefix)
	prefix := routes.NormalizePrefix(rawPrefix)
	if (prefix == "" && rawPrefix != "" && rawPrefix != "/") ||
		(prefix != "" && path.Clean(prefix) != prefix) ||
		strings.ContainsAny(prefix, "{}%?#\\") ||
		strings.ContainsFunc(prefix, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return nil, fmt.Errorf("kenya-notify: mount prefix must be a literal URL path")
	}
	srv := NewServer(hub)
	if opts.WhatsAppSecret != "" {
		srv.WhatsAppSecret = opts.WhatsAppSecret
	}
	if opts.WhatsAppVerifyToken != "" {
		srv.WhatsAppVerifyToken = opts.WhatsAppVerifyToken
	}
	if opts.AfricasTalkingSecret != "" {
		srv.AfricasTalkingSecret = opts.AfricasTalkingSecret
	}
	if opts.GenericSecret != "" {
		srv.GenericSecret = opts.GenericSecret
	}
	if opts.WebhookTenantID != "" {
		srv.webhookTenant = opts.WebhookTenantID
	}
	if opts.HTTPBearerToken != "" {
		srv.setBearerToken(opts.HTTPBearerToken)
	}
	if opts.TrustHTTPMiddleware {
		srv.trustHost = true
	}
	if opts.MaxBodyBytes > 0 {
		srv.maxBodyBytes = opts.MaxBodyBytes
	}
	var handler http.Handler = srv
	if prefix != "" {
		handler = http.StripPrefix(prefix, srv)
	}
	if err := registerMount(mux, prefix+"/", handler); err != nil {
		return nil, err
	}
	return srv, nil
}

func registerMount(mux *http.ServeMux, pattern string, handler http.Handler) (err error) {
	// ServeMux reports a registration conflict by panicking.
	defer func() {
		if conflict := recover(); conflict != nil {
			err = fmt.Errorf("kenya-notify: cannot mount %q: %v", pattern, conflict)
		}
	}()
	mux.Handle(pattern, handler)
	return nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.Hub == nil || s.handler == nil {
		writeError(w, http.StatusInternalServerError, "kenya-notify: server has no hub (construct it with api.NewServer or Mount)")
		return
	}
	s.handler.ServeHTTP(w, r)
}

func (s *Server) setBearerToken(token string) {
	if token = strings.TrimSpace(token); token != "" {
		s.tokenHash = sha256.Sum256([]byte(token))
		s.requireToken = true
	}
}

func publicPath(path string) bool {
	switch path {
	case routes.PathHealth, routes.PathWebhookAfricasTalking, routes.PathWebhookWhatsApp, routes.PathWebhookGeneric, "/", "/ui", routes.PathUI, routes.PathUI + "studio.js":
		return true
	default:
		return false
	}
}

func (s *Server) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !publicPath(r.URL.Path) {
			switch {
			case s.requireToken:
				scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
				hash := sha256.Sum256([]byte(strings.TrimSpace(token)))
				if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(s.tokenHash[:], hash[:]) != 1 {
					w.Header().Set("WWW-Authenticate", "Bearer")
					writeError(w, http.StatusUnauthorized, "a valid bearer token is required")
					return
				}
			case !s.trustHost:
				writeError(w, http.StatusServiceUnavailable, "administrative API authentication is not configured")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// limitBody caps request bodies so an unauthenticated caller cannot exhaust
// memory with an oversized payload.
func (s *Server) limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && s.maxBodyBytes > 0 {
			if r.ContentLength > s.maxBodyBytes {
				writeError(w, http.StatusRequestEntityTooLarge, "request body exceeds configured limit")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// recoverPanics converts a handler panic into a generic 500 response without
// leaking stack traces or PII to the caller.
func recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.ErrorContext(r.Context(), "notification HTTP handler panicked")
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// readBody reads a (size-limited) request body and maps oversized bodies to 413.
func (s *Server) readBody(r *http.Request) ([]byte, int, error) {
	if r.Body == nil {
		return nil, 0, nil
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, http.StatusRequestEntityTooLarge, err
		}
		return nil, http.StatusBadRequest, err
	}
	return raw, 0, nil
}

func (s *Server) decodeJSON(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) bool {
	raw, status, err := s.readBody(r)
	if err != nil {
		writeError(w, status, http.StatusText(status))
		return false
	}
	if len(raw) == 0 && allowEmpty {
		return true
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		writeError(w, http.StatusBadRequest, "expected a valid JSON object")
		return false
	}
	// Strict decoding: a misspelled field name ("recipent") is reported by
	// name instead of being silently dropped and surfacing later as a
	// confusing missing-recipient error.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, decodeErrorMessage(err))
		return false
	}
	if dec.More() {
		writeError(w, http.StatusBadRequest, "expected a single JSON object")
		return false
	}
	return true
}

func decodeErrorMessage(err error) string {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		if typeErr.Field != "" {
			return fmt.Sprintf("invalid value type for field %q", typeErr.Field)
		}
		return "invalid JSON value type"
	}
	if strings.HasPrefix(err.Error(), "json: unknown field ") {
		return err.Error()
	}
	return "expected a valid JSON object"
}

var (
	validChannelsAPI   = []string{"sms", "whatsapp", "email", "push"}
	validCategoriesAPI = []string{"transactional", "service", "marketing", "emergency"}
	validStatusesAPI   = []string{"queued", "scheduled", "sending", "sent", "delivered", "read", "failed", "blocked"}
)

// unknownQueryValue builds a 400 message for a typoed enum query parameter.
func unknownQueryValue(kind, value string, valid []string) string {
	if hint := provider.SuggestNearest(value, valid); hint != "" {
		return fmt.Sprintf("unknown %s %q; did you mean %q? (valid: %s)", kind, value, hint, strings.Join(valid, ", "))
	}
	return fmt.Sprintf("unknown %s %q (valid: %s)", kind, value, strings.Join(valid, ", "))
}

// verifyWebhook checks the HMAC-SHA256 shared secret on raw body bytes.
func verifyWebhook(secret string, r *http.Request, raw []byte) bool {
	return provider.VerifySharedSecret(secret, raw, r.Header.Get("X-Kenya-Notify-Signature"))
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET "+routes.PathHealth, s.handleHealth)
	s.mux.HandleFunc("GET "+routes.PathRoutes, s.handleRoutes)
	s.mux.HandleFunc(routes.PathPhoneNormalize, s.handlePhoneNormalize)
	s.mux.HandleFunc(routes.PathMessages, s.handleMessages)
	s.mux.HandleFunc(routes.PathMessagesBatch, s.handleMessagesBatch)
	s.mux.HandleFunc(routes.PathMessagesProcessSched, s.handleProcessScheduled)
	s.mux.HandleFunc(routes.PathMessages+"/{id}", s.handleMessageItem)

	s.mux.HandleFunc(routes.PathTemplates, s.handleTemplates)
	s.mux.HandleFunc(routes.PathTemplatesRender, s.handleTemplatesRender)

	s.mux.HandleFunc(routes.PathOptOuts, s.handleOptOuts)
	s.mux.HandleFunc("GET "+routes.PathOptOutsCheck, s.handleOptOutCheck)

	s.mux.HandleFunc(routes.PathWebhookAfricasTalking, s.handleAfricasTalkingWebhook)
	s.mux.HandleFunc(routes.PathWebhookWhatsApp, s.handleWhatsAppWebhook)
	s.mux.HandleFunc(routes.PathWebhookGeneric, s.handleGenericWebhook)

	s.mux.HandleFunc("GET "+routes.PathAudit, s.handleAuditList)
	s.mux.HandleFunc("GET "+routes.PathAuditVerify, s.handleAuditVerify)
	s.mux.HandleFunc(routes.PathVerifyRun, s.handleVerifyRun)

	s.mux.HandleFunc("GET "+routes.PathUI+"{$}", s.handleUI)
	s.mux.HandleFunc("GET "+routes.PathUI+"studio.js", s.handleStudioScript)
	s.mux.HandleFunc("/", s.handleFallback)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"service": "kenya-notify",
	})
}

func (s *Server) handleRoutes(w http.ResponseWriter, r *http.Request) {
	list, err := routes.ResolvePredefined(r.URL.Query().Get("category"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"routes": list})
}

func (s *Server) handlePhoneNormalize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var body struct {
		Phone string `json:"phone"`
	}
	if !s.decodeJSON(w, r, &body, false) {
		return
	}
	e164, msisdn, carrier, err := phone.Normalize(body.Phone)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"e164": e164, "msisdn": msisdn, "carrier": carrier, "masked": phone.Mask(e164),
	})
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		f, ok := pageFilter(w, q)
		if !ok {
			return
		}
		f.Recipient = q.Get("recipient")
		if raw := strings.TrimSpace(q.Get("channel")); raw != "" {
			ch := store.Channel(strings.ToLower(raw))
			if !ch.Valid() {
				writeError(w, http.StatusBadRequest, unknownQueryValue("channel", raw, validChannelsAPI))
				return
			}
			f.Channel = ch
		}
		if raw := strings.TrimSpace(q.Get("status")); raw != "" {
			st := store.MessageStatus(strings.ToLower(raw))
			if !validStatus(st) {
				writeError(w, http.StatusBadRequest, unknownQueryValue("status", raw, validStatusesAPI))
				return
			}
			f.Status = st
		}
		if raw := strings.TrimSpace(q.Get("category")); raw != "" {
			cat := store.Category(strings.ToLower(raw))
			if !cat.Valid() {
				writeError(w, http.StatusBadRequest, unknownQueryValue("category", raw, validCategoriesAPI))
				return
			}
			f.Category = cat
		}
		list, err := s.Hub.Store.ListMessages(r.Context(), f)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal storage or service error")
			return
		}
		writePage(w, "messages", messageResponses(list), f)
	case http.MethodPost:
		var req engine.SendRequest
		if !s.decodeJSON(w, r, &req, false) {
			return
		}
		msg, err := s.Hub.Engine.Send(r.Context(), req)
		if err != nil {
			status := http.StatusBadGateway
			message := "delivery failed"
			switch {
			case errors.Is(err, engine.ErrIdempotencyConflict):
				writeError(w, http.StatusConflict, err.Error())
				return
			case errors.Is(err, engine.ErrPersistence):
				writeError(w, http.StatusInternalServerError, "internal storage or service error")
				return
			case errors.Is(err, engine.ErrInvalidRequest), errors.Is(err, store.ErrNotFound),
				errors.Is(err, templates.ErrInvalidTemplate),
				errors.Is(err, compliance.ErrRecipientOptedOut),
				errors.Is(err, compliance.ErrQuietHoursBlocked),
				errors.Is(err, phone.ErrInvalidKenyanPhone):
				status = http.StatusUnprocessableEntity
				message = err.Error()
			case errors.Is(err, compliance.ErrRateLimitExceeded):
				status = http.StatusTooManyRequests
				message = err.Error()
			}
			writeJSON(w, status, map[string]any{"error": message, "message": messageResponse(msg)})
			return
		}
		writeJSON(w, http.StatusCreated, messageResponse(msg))
	default:
		writeError(w, http.StatusMethodNotAllowed, "GET or POST required")
	}
}

func (s *Server) handleMessagesBatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var body struct {
		Messages []engine.SendRequest `json:"messages"`
	}
	if !s.decodeJSON(w, r, &body, false) {
		return
	}
	if len(body.Messages) == 0 || len(body.Messages) > maxBatchMessages {
		writeError(w, http.StatusBadRequest, "messages must contain 1 to 100 items")
		return
	}
	msgs, okCnt, failCnt := s.Hub.Engine.SendBatch(r.Context(), body.Messages)
	writeJSON(w, http.StatusOK, map[string]any{"messages": messageResponses(msgs), "succeeded": okCnt, "failed": failCnt})
}

func (s *Server) handleProcessScheduled(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var body struct {
		TenantID string `json:"tenant_id"`
	}
	if !s.decodeJSON(w, r, &body, true) {
		return
	}
	// An empty tenant would flush scheduled messages for every tenant;
	// require an explicit one so a forgotten field cannot fan out.
	if strings.TrimSpace(body.TenantID) == "" {
		writeError(w, http.StatusBadRequest, "tenant_id is required")
		return
	}
	n, err := s.Hub.Engine.ProcessScheduled(r.Context(), strings.TrimSpace(body.TenantID), time.Now().UTC())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal storage or service error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dispatched": n})
}

func (s *Server) handleMessageItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	id := r.PathValue("id")
	msg, err := s.Hub.Store.GetMessage(r.Context(), r.URL.Query().Get("tenant_id"), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "message not found")
		} else {
			writeError(w, http.StatusInternalServerError, "internal storage or service error")
		}
		return
	}
	writeJSON(w, http.StatusOK, messageResponse(msg))
}

// The outer field shadows the stored fingerprint when encoding the API response.
type httpMessage struct {
	*store.Message
	Fingerprint *string `json:"idempotency_fingerprint,omitempty"`
}

func messageResponse(msg *store.Message) *httpMessage {
	if msg == nil {
		return nil
	}
	return &httpMessage{Message: msg}
}

func messageResponses(msgs []*store.Message) []httpMessage {
	out := make([]httpMessage, len(msgs))
	for i, msg := range msgs {
		out[i] = httpMessage{Message: msg}
	}
	return out
}

func (s *Server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.Hub.Store.ListTemplates(r.Context(), r.URL.Query().Get("tenant_id"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal storage or service error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"templates": list})
	case http.MethodPost:
		var tpl store.Template
		if !s.decodeJSON(w, r, &tpl, false) {
			return
		}
		saved, err := s.Hub.Templates.Upsert(r.Context(), &tpl)
		if err != nil {
			switch {
			case errors.Is(err, store.ErrTemplateConflict):
				writeError(w, http.StatusConflict, err.Error())
			case errors.Is(err, templates.ErrInvalidTemplate):
				writeError(w, http.StatusBadRequest, err.Error())
			default:
				writeError(w, http.StatusInternalServerError, "could not save template")
			}
			return
		}
		writeJSON(w, http.StatusCreated, saved)
	default:
		writeError(w, http.StatusMethodNotAllowed, "GET or POST required")
	}
}

func (s *Server) handleTemplatesRender(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var body struct {
		TenantID string         `json:"tenant_id"`
		Code     string         `json:"code"`
		Locale   string         `json:"locale"`
		Vars     map[string]any `json:"vars"`
	}
	if !s.decodeJSON(w, r, &body, false) {
		return
	}
	subj, txt, usedLoc, cat, err := s.Hub.Templates.Render(r.Context(), body.TenantID, body.Code, body.Locale, body.Vars)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, templates.ErrInvalidTemplate):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "could not render template")
		}
		return
	}
	segs, enc, cost := templates.CalculateSMSSegments(txt)
	writeJSON(w, http.StatusOK, map[string]any{
		"subject": subj, "body": txt, "locale": usedLoc, "category": cat,
		"segments": segs, "encoding": enc, "estimated_cost_kes": cost,
	})
}

func (s *Server) handleOptOuts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.Hub.Store.ListOptOuts(r.Context(), r.URL.Query().Get("tenant_id"), r.URL.Query().Get("recipient"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal storage or service error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"optouts": list})
	case http.MethodPost:
		var body struct {
			TenantID  string `json:"tenant_id"`
			Recipient string `json:"recipient"`
			Channel   string `json:"channel"`
			Keyword   string `json:"keyword"`
			Reason    string `json:"reason"`
		}
		if !s.decodeJSON(w, r, &body, false) {
			return
		}
		rec, err := s.Hub.Guard.RecordOptOut(r.Context(), body.TenantID, body.Recipient, body.Channel, body.Keyword, body.Reason)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, rec)
	case http.MethodDelete:
		q := r.URL.Query()
		if err := s.Hub.Guard.RemoveOptOut(r.Context(), q.Get("tenant_id"), q.Get("recipient"), q.Get("channel")); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
	default:
		writeError(w, http.StatusMethodNotAllowed, "GET, POST, or DELETE required")
	}
}

func (s *Server) handleOptOutCheck(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tenantID := strings.TrimSpace(q.Get("tenant_id"))
	recipient := strings.TrimSpace(q.Get("recipient"))
	channel := strings.ToLower(strings.TrimSpace(q.Get("channel")))
	if tenantID == "" || recipient == "" {
		writeError(w, http.StatusBadRequest, "tenant_id and recipient are required")
		return
	}
	if channel != "" && channel != "all" && !store.Channel(channel).Valid() {
		writeError(w, http.StatusBadRequest, unknownQueryValue("channel", q.Get("channel"), validChannelsAPI))
		return
	}
	opted, rec, err := s.Hub.Guard.IsOptedOut(r.Context(), tenantID, recipient, channel)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal storage or service error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"opted_out": opted, "record": rec})
}

func (s *Server) handleAfricasTalkingWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	raw, status, err := s.readBody(r)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	if !verifyWebhook(s.AfricasTalkingSecret, r, raw) {
		writeError(w, http.StatusUnauthorized, "invalid Africa's Talking webhook signature")
		return
	}
	if !s.validWebhookTenant(w, r, "") {
		return
	}
	form, err := url.ParseQuery(string(raw))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid Africa's Talking form data")
		return
	}
	s.ingestWebhook(w, r, s.webhookTenant, provider.ParseAfricasTalkingWebhook(form))
}

func (s *Server) handleWhatsAppWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		want := sha256.Sum256([]byte(s.WhatsAppVerifyToken))
		got := sha256.Sum256([]byte(q.Get("hub.verify_token")))
		if s.WhatsAppVerifyToken == "" || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
			writeError(w, http.StatusForbidden, "invalid WhatsApp verification token")
			return
		}
		if q.Get("hub.mode") != "subscribe" || q.Get("hub.challenge") == "" {
			writeError(w, http.StatusBadRequest, "invalid WhatsApp verification challenge")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, q.Get("hub.challenge"))
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "GET or POST required")
		return
	}
	raw, status, err := s.readBody(r)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	if !provider.VerifyWhatsAppSignature(s.WhatsAppSecret, raw, r.Header.Get("X-Hub-Signature-256")) {
		writeError(w, http.StatusUnauthorized, "invalid WhatsApp X-Hub-Signature-256")
		return
	}
	var body struct {
		TenantID          string          `json:"tenant_id"`
		ProviderMessageID string          `json:"provider_message_id"`
		Status            string          `json:"status"`
		Recipient         string          `json:"recipient"`
		Text              string          `json:"text"`
		Object            string          `json:"object"`
		Entry             json.RawMessage `json:"entry"`
	}
	if json.Unmarshal(raw, &body) != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		writeError(w, http.StatusBadRequest, "invalid WhatsApp webhook JSON")
		return
	}
	if !s.validWebhookTenant(w, r, body.TenantID) {
		return
	}

	// Native Meta Cloud webhooks wrap one or more status/inbound events in
	// "entry[].changes[].value". Parse every event instead of assuming a flat
	// test payload.
	if body.Object == "whatsapp_business_account" || len(body.Entry) > 0 {
		reports, err := provider.ParseWhatsAppWebhook(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		pending := false
		for _, rep := range reports {
			_, _, err := s.Hub.Engine.IngestDeliveryReport(r.Context(), s.webhookTenant, rep)
			if errors.Is(err, engine.ErrReceiptPending) {
				pending = true
				continue
			}
			if err != nil {
				writeWebhookError(w, err)
				return
			}
		}
		if pending {
			writeWebhookError(w, engine.ErrReceiptPending)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"accepted": len(reports)})
		return
	}

	msgStatus := store.MessageStatus(strings.ToLower(strings.TrimSpace(body.Status)))
	if msgStatus != "" && !validStatus(msgStatus) {
		writeError(w, http.StatusBadRequest, unknownQueryValue("status", body.Status, validStatusesAPI))
		return
	}
	s.ingestWebhook(w, r, s.webhookTenant, &provider.DeliveryReport{
		Provider: "whatsapp_cloud", ProviderMessageID: body.ProviderMessageID,
		Status: msgStatus, Recipient: body.Recipient, InboundText: body.Text,
		OccurredAt: time.Now().UTC(),
	})
}

func (s *Server) validWebhookTenant(w http.ResponseWriter, r *http.Request, tenant string) bool {
	queryTenant := r.URL.Query().Get("tenant_id")
	if (tenant != "" && tenant != s.webhookTenant) || (queryTenant != "" && queryTenant != s.webhookTenant) {
		writeError(w, http.StatusBadRequest, "callback tenant does not match the configured tenant")
		return false
	}
	return true
}

func (s *Server) handleGenericWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var body struct {
		TenantID          string `json:"tenant_id"`
		Provider          string `json:"provider"`
		ProviderMessageID string `json:"provider_message_id"`
		Status            string `json:"status"`
		Recipient         string `json:"recipient"`
		InboundText       string `json:"inbound_text"`
		FailureReason     string `json:"failure_reason"`
	}
	raw, status, readErr := s.readBody(r)
	if readErr != nil {
		writeError(w, status, readErr.Error())
		return
	}
	if !verifyWebhook(s.GenericSecret, r, raw) {
		writeError(w, http.StatusUnauthorized, "invalid generic webhook signature")
		return
	}
	if json.Unmarshal(raw, &body) != nil || body.TenantID == "" || body.Provider == "" {
		writeError(w, http.StatusBadRequest, "webhook requires tenant_id and provider")
		return
	}
	msgStatus := store.MessageStatus(strings.ToLower(strings.TrimSpace(body.Status)))
	if msgStatus != "" && !validStatus(msgStatus) {
		writeError(w, http.StatusBadRequest, unknownQueryValue("status", body.Status, validStatusesAPI))
		return
	}
	s.ingestWebhook(w, r, body.TenantID, &provider.DeliveryReport{
		Provider: body.Provider, ProviderMessageID: body.ProviderMessageID,
		Status: msgStatus, Recipient: body.Recipient,
		InboundText: body.InboundText, FailureReason: body.FailureReason, OccurredAt: time.Now().UTC(),
	})
}

func (s *Server) ingestWebhook(w http.ResponseWriter, r *http.Request, tenant string, report *provider.DeliveryReport) {
	if _, _, err := s.Hub.Engine.IngestDeliveryReport(r.Context(), tenant, report); err != nil {
		writeWebhookError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accepted": 1})
}

func writeWebhookError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, engine.ErrReceiptPending):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "delivery receipt has no matching dispatch")
	case errors.Is(err, engine.ErrInvalidRequest):
		writeError(w, http.StatusBadRequest, "invalid delivery report")
	default:
		writeError(w, http.StatusInternalServerError, "could not persist delivery report")
	}
}

func (s *Server) handleAuditList(w http.ResponseWriter, r *http.Request) {
	f, ok := pageFilter(w, r.URL.Query())
	if !ok {
		return
	}
	list, err := s.Hub.Audit.List(r.Context(), f)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal storage or service error")
		return
	}
	writePage(w, "entries", list, f)
}

func (s *Server) handleAuditVerify(w http.ResponseWriter, r *http.Request) {
	tenantID := r.URL.Query().Get("tenant_id")
	if tenantID == "" {
		tenantID = "default"
	}
	ver, err := s.Hub.Audit.VerifyChain(r.Context(), tenantID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal storage or service error")
		return
	}
	writeJSON(w, http.StatusOK, ver)
}

func (s *Server) handleVerifyRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var body struct {
		TenantID string `json:"tenant_id"`
	}
	if !s.decodeJSON(w, r, &body, true) {
		return
	}
	if body.TenantID == "" {
		body.TenantID = "verify-notify"
	}
	hub, err := notify.New(notify.Config{WebhookSecrets: notify.WebhookSecrets{
		TenantID: body.TenantID, AfricasTalkingSecret: rand.Text(),
	}})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not initialize verification sandbox")
		return
	}
	defer hub.Close()
	rep, err := verify.NewRunner(verify.Options{Handler: NewServer(hub), Hub: hub, TenantID: body.TenantID}).RunAll(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal storage or service error")
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, ui.IndexHTML)
}

func (s *Server) handleStudioScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	_, _ = io.WriteString(w, ui.StudioJS)
}

func (s *Server) handleFallback(w http.ResponseWriter, r *http.Request) {
	if (r.URL.Path == "/" || r.URL.Path == "/ui") && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		w.Header().Set("Location", "ui/")
		w.WriteHeader(http.StatusTemporaryRedirect)
		return
	}
	all := routes.AllRoutes()
	candidates := make([]string, 0, len(all))
	for _, rt := range all {
		candidates = append(candidates, rt.Path)
	}
	resp := map[string]any{
		"error":                     "route not found",
		"available_routes_endpoint": routes.PathRoutes,
	}
	if sug := routes.SuggestClosestPath(r.URL.Path, candidates); sug != "" {
		resp["suggestion"] = sug
	}
	writeJSON(w, http.StatusNotFound, resp)
}

func validStatus(st store.MessageStatus) bool {
	switch st {
	case store.StatusQueued, store.StatusScheduled, store.StatusSending, store.StatusSent,
		store.StatusDelivered, store.StatusRead, store.StatusFailed, store.StatusBlocked:
		return true
	default:
		return false
	}
}

func pageFilter(w http.ResponseWriter, q url.Values) (store.Filter, bool) {
	f := store.Filter{TenantID: q.Get("tenant_id"), Limit: 100}
	if raw := q.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 500 {
			writeError(w, http.StatusBadRequest, "limit must be between 1 and 500")
			return f, false
		}
		f.Limit = limit
	}
	if raw := q.Get("offset"); raw != "" {
		offset, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || offset < 0 || offset > 1<<31-1-500 {
			writeError(w, http.StatusBadRequest, "offset must be a nonnegative 32-bit page offset")
			return f, false
		}
		f.Offset = int(offset)
	}
	f.Limit++ // Read one extra row to detect whether another page exists.
	return f, true
}

func writePage[T any](w http.ResponseWriter, key string, items []T, f store.Filter) {
	limit := f.Limit - 1
	body := map[string]any{}
	if len(items) > limit {
		body["next_offset"] = f.Offset + limit
		items = items[:limit]
	}
	if items == nil {
		items = []T{}
	}
	body[key] = items
	writeJSON(w, http.StatusOK, body)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
