// Package api exposes Kenya Notify over HTTP/JSON alongside the embedded
// Kenya Notify Studio UI and one-line Mount onto any host *http.ServeMux.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kenya-notify/kenya-notify/compliance"
	"github.com/kenya-notify/kenya-notify/engine"
	"github.com/kenya-notify/kenya-notify/notify"
	"github.com/kenya-notify/kenya-notify/phone"
	"github.com/kenya-notify/kenya-notify/provider"
	"github.com/kenya-notify/kenya-notify/routes"
	"github.com/kenya-notify/kenya-notify/store"
	"github.com/kenya-notify/kenya-notify/templates"
	"github.com/kenya-notify/kenya-notify/ui"
	"github.com/kenya-notify/kenya-notify/verify"
)

// DefaultMaxBodyBytes bounds request bodies (webhooks, sends, templates).
const DefaultMaxBodyBytes int64 = 1 << 20 // 1 MiB

// MountOptions configures mounting Kenya Notify onto an existing *http.ServeMux.
type MountOptions struct {
	Prefix               string // Optional prefix such as "/api/notify"
	WhatsAppSecret       string // Meta X-Hub-Signature-256 secret (enforced when set)
	WhatsAppVerifyToken  string // Meta hub.verify_token for the GET challenge
	AfricasTalkingSecret string // HMAC secret for Africa's Talking webhooks
	GenericSecret        string // HMAC secret for generic JSON webhooks
	MaxBodyBytes         int64  // Request body limit (default 1 MiB)
}

// Server exposes Kenya Notify REST endpoints & Studio UI.
type Server struct {
	Hub                  *notify.NotifyHub
	WhatsAppSecret       string
	WhatsAppVerifyToken  string
	AfricasTalkingSecret string
	GenericSecret        string
	maxBodyBytes         int64
	mux                  *http.ServeMux
}

// NewServer constructs an HTTP Server bound to hub. Webhook secrets are
// inherited from hub.WebhookSecrets unless overridden in MountOptions.
func NewServer(hub *notify.NotifyHub) *Server {
	s := &Server{Hub: hub, maxBodyBytes: DefaultMaxBodyBytes, mux: http.NewServeMux()}
	if hub != nil {
		s.WhatsAppSecret = hub.WebhookSecrets.WhatsAppAppSecret
		s.WhatsAppVerifyToken = hub.WebhookSecrets.WhatsAppVerifyToken
		s.AfricasTalkingSecret = hub.WebhookSecrets.AfricasTalkingSecret
		s.GenericSecret = hub.WebhookSecrets.GenericSecret
		if hub.WebhookMaxBodyBytes > 0 {
			s.maxBodyBytes = hub.WebhookMaxBodyBytes
		}
	}
	s.registerRoutes()
	return s
}

// Mount attaches Kenya Notify endpoints onto mux under opts.Prefix.
func Mount(mux *http.ServeMux, hub *notify.NotifyHub, opts MountOptions) (*Server, error) {
	if mux == nil || hub == nil {
		return nil, fmt.Errorf("mux and hub are required")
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
	if opts.MaxBodyBytes > 0 {
		srv.maxBodyBytes = opts.MaxBodyBytes
	}
	prefix := routes.NormalizePrefix(opts.Prefix)
	if prefix == "" {
		mux.Handle("/", srv)
	} else {
		mux.Handle(prefix+"/", http.StripPrefix(prefix, srv))
	}
	return srv, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.Hub == nil {
		writeError(w, http.StatusInternalServerError, "kenya-notify: server has no hub")
		return
	}
	h := http.Handler(s.mux)
	h = s.securityHeaders(h)
	h = s.limitBody(h)
	h = recoverPanics(h)
	h.ServeHTTP(w, r)
}

// limitBody caps request bodies so an unauthenticated caller cannot exhaust
// memory with an oversized payload.
func (s *Server) limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && s.maxBodyBytes > 0 {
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
				log.Printf("kenya-notify: recovered panic handling %s %s: %v", r.Method, r.URL.Path, rec)
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// readBody reads a (size-limited) request body and maps oversized bodies to 413.
func (s *Server) readBody(r *http.Request) ([]byte, int, error) {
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

// verifyWebhook checks the optional HMAC-SHA256 shared secret on raw body bytes.
func verifyWebhook(secret string, r *http.Request, raw []byte) bool {
	if secret == "" {
		return true // validation is opt-in per webhook; configure for public endpoints
	}
	return provider.VerifySharedSecret(secret, raw, r.Header.Get("X-Kenya-Notify-Signature"))
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc(routes.PathHealth, s.handleHealth)
	s.mux.HandleFunc(routes.PathRoutes, s.handleRoutes)
	s.mux.HandleFunc(routes.PathPhoneNormalize, s.handlePhoneNormalize)
	s.mux.HandleFunc(routes.PathMessages, s.handleMessages)
	s.mux.HandleFunc(routes.PathMessagesBatch, s.handleMessagesBatch)
	s.mux.HandleFunc(routes.PathMessagesProcessSched, s.handleProcessScheduled)
	s.mux.HandleFunc(routes.PathMessages+"/", s.handleMessageItem)

	s.mux.HandleFunc(routes.PathTemplates, s.handleTemplates)
	s.mux.HandleFunc(routes.PathTemplatesRender, s.handleTemplatesRender)

	s.mux.HandleFunc(routes.PathOptOuts, s.handleOptOuts)
	s.mux.HandleFunc(routes.PathOptOutsCheck, s.handleOptOutCheck)

	s.mux.HandleFunc(routes.PathWebhookAfricasTalking, s.handleAfricasTalkingWebhook)
	s.mux.HandleFunc(routes.PathWebhookWhatsApp, s.handleWhatsAppWebhook)
	s.mux.HandleFunc(routes.PathWebhookGeneric, s.handleGenericWebhook)

	s.mux.HandleFunc(routes.PathAudit, s.handleAuditList)
	s.mux.HandleFunc(routes.PathAuditVerify, s.handleAuditVerify)
	s.mux.HandleFunc(routes.PathVerifyRun, s.handleVerifyRun)

	s.mux.HandleFunc(routes.PathUI, s.handleUI)
	s.mux.HandleFunc("/", s.handleFallback)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"service": "kenya-notify",
		"store":   s.Hub.Store.DriverInfo(),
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
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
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
		list, err := s.Hub.Store.ListMessages(r.Context(), store.Filter{
			TenantID:  r.URL.Query().Get("tenant_id"),
			Recipient: r.URL.Query().Get("recipient"),
			Channel:   store.Channel(r.URL.Query().Get("channel")),
			Status:    store.MessageStatus(r.URL.Query().Get("status")),
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"messages": list})
	case http.MethodPost:
		var req engine.SendRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		msg, err := s.Hub.Engine.Send(r.Context(), req)
		if err != nil {
			status := http.StatusBadGateway
			switch {
			case errors.Is(err, compliance.ErrRecipientOptedOut),
				errors.Is(err, compliance.ErrQuietHoursBlocked),
				errors.Is(err, phone.ErrInvalidKenyanPhone):
				status = http.StatusUnprocessableEntity
			case errors.Is(err, compliance.ErrRateLimitExceeded):
				status = http.StatusTooManyRequests
			}
			writeJSON(w, status, map[string]any{"error": err.Error(), "message": msg})
			return
		}
		writeJSON(w, http.StatusCreated, msg)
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
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	msgs, okCnt, failCnt := s.Hub.Engine.SendBatch(r.Context(), body.Messages)
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs, "succeeded": okCnt, "failed": failCnt})
}

func (s *Server) handleProcessScheduled(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var body struct {
		TenantID string `json:"tenant_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	n, err := s.Hub.Engine.ProcessScheduled(r.Context(), body.TenantID, time.Now().UTC())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dispatched": n})
}

func (s *Server) handleMessageItem(w http.ResponseWriter, r *http.Request) {
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, routes.PathMessages+"/"), "/")
	msg, err := s.Hub.Store.GetMessage(r.Context(), r.URL.Query().Get("tenant_id"), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

func (s *Server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.Hub.Store.ListTemplates(r.Context(), r.URL.Query().Get("tenant_id"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"templates": list})
	case http.MethodPost:
		var tpl store.Template
		if err := json.NewDecoder(r.Body).Decode(&tpl); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		saved, err := s.Hub.Templates.Upsert(r.Context(), &tpl)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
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
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	subj, txt, usedLoc, cat, err := s.Hub.Templates.Render(r.Context(), body.TenantID, body.Code, body.Locale, body.Vars)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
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
			writeError(w, http.StatusInternalServerError, err.Error())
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
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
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
	opted, rec, err := s.Hub.Guard.IsOptedOut(r.Context(), q.Get("tenant_id"), q.Get("recipient"), q.Get("channel"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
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
	form, _ := url.ParseQuery(string(raw))
	rep := provider.ParseAfricasTalkingWebhook(form)
	tenantID := r.URL.Query().Get("tenant_id")
	msg, opt, err := s.Hub.Engine.IngestDeliveryReport(r.Context(), tenantID, rep)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": msg, "optout": opt})
}

func (s *Server) handleWhatsAppWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if s.WhatsAppVerifyToken != "" && r.URL.Query().Get("hub.verify_token") != s.WhatsAppVerifyToken {
			writeError(w, http.StatusForbidden, "invalid WhatsApp verification token")
			return
		}
		_, _ = w.Write([]byte(r.URL.Query().Get("hub.challenge")))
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
		TenantID          string `json:"tenant_id"`
		ProviderMessageID string `json:"provider_message_id"`
		Status            string `json:"status"`
		Recipient         string `json:"recipient"`
		Text              string `json:"text"`
		Object            string `json:"object"`
		Entry             []any  `json:"entry"`
	}
	_ = json.Unmarshal(raw, &body)
	if body.TenantID == "" {
		body.TenantID = r.URL.Query().Get("tenant_id")
	}
	if body.TenantID == "" {
		body.TenantID = "default"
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
		results := make([]any, 0, len(reports))
		for _, rep := range reports {
			msg, opt, err := s.Hub.Engine.IngestDeliveryReport(r.Context(), body.TenantID, rep)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			results = append(results, map[string]any{"message": msg, "optout": opt})
		}
		writeJSON(w, http.StatusOK, map[string]any{"results": results})
		return
	}

	msg, opt, err := s.Hub.Engine.IngestDeliveryReport(r.Context(), body.TenantID, &provider.DeliveryReport{
		Provider: "whatsapp_cloud", ProviderMessageID: body.ProviderMessageID,
		Status: store.MessageStatus(body.Status), Recipient: body.Recipient, InboundText: body.Text,
		OccurredAt: time.Now().UTC(),
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": msg, "optout": opt})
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
	if err := json.Unmarshal(raw, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	msg, opt, err := s.Hub.Engine.IngestDeliveryReport(r.Context(), body.TenantID, &provider.DeliveryReport{
		Provider: body.Provider, ProviderMessageID: body.ProviderMessageID,
		Status: store.MessageStatus(body.Status), Recipient: body.Recipient,
		InboundText: body.InboundText, FailureReason: body.FailureReason, OccurredAt: time.Now().UTC(),
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": msg, "optout": opt})
}

func (s *Server) handleAuditList(w http.ResponseWriter, r *http.Request) {
	list, err := s.Hub.Audit.List(r.Context(), store.Filter{TenantID: r.URL.Query().Get("tenant_id")})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": list})
}

func (s *Server) handleAuditVerify(w http.ResponseWriter, r *http.Request) {
	ver, err := s.Hub.Audit.VerifyChain(r.Context(), r.URL.Query().Get("tenant_id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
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
	_ = json.NewDecoder(r.Body).Decode(&body)
	rep, err := verify.NewRunner(verify.Options{Handler: s, Hub: s.Hub, TenantID: body.TenantID}).RunAll(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(ui.IndexHTML))
}

func (s *Server) handleFallback(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, routes.PathUI) {
		s.handleUI(w, r)
		return
	}
	all := routes.AllRoutes()
	candidates := make([]string, 0, len(all))
	for _, rt := range all {
		candidates = append(candidates, rt.Path)
	}
	resp := map[string]any{
		"error":                     fmt.Sprintf("route not found: %s %s", r.Method, r.URL.Path),
		"available_routes_endpoint": routes.PathRoutes,
	}
	if sug := routes.SuggestClosestPath(r.URL.Path, candidates); sug != "" {
		resp["suggestion"] = sug
	}
	writeJSON(w, http.StatusNotFound, resp)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
