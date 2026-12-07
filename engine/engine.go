// Package engine orchestrates idempotent, bilingual, compliance-guarded,
// multi-channel notification dispatch with automatic fallback and DLR/reply handling.
package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/villefridus-ii-gitau/kenya-notify/audit"
	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
	"github.com/villefridus-ii-gitau/kenya-notify/internal/id"
	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/redaction"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/templates"
)

var (
	// ErrInvalidRequest indicates an invalid send request or delivery report.
	ErrInvalidRequest = errors.New("invalid notification request")
	// ErrPersistence indicates that notification state could not be read or saved.
	ErrPersistence = errors.New("notification storage operation failed")
	// ErrIdempotencyConflict indicates a key was already used for a different send.
	ErrIdempotencyConflict = errors.New("idempotency key already used for a different notification")
	// ErrReceiptPending indicates that the provider's dispatch reference has
	// not been saved. A webhook caller can retry this receipt.
	ErrReceiptPending = errors.New("delivery receipt has no matching dispatch")
)

// SendRequest specifies a notification to validate, render, and dispatch.
type SendRequest struct {
	TenantID          string          `json:"tenant_id"`
	Recipient         string          `json:"recipient"`
	Channel           store.Channel   `json:"channel"`
	FallbackChannels  []store.Channel `json:"fallback_channels,omitempty"`
	Category          store.Category  `json:"category,omitempty"`
	Locale            string          `json:"locale,omitempty"`
	TemplateCode      string          `json:"template_code,omitempty"`
	Vars              map[string]any  `json:"vars,omitempty"`
	Subject           string          `json:"subject,omitempty"`
	Body              string          `json:"body,omitempty"`
	IdempotencyKey    string          `json:"idempotency_key,omitempty"`
	ScheduleAt        *time.Time      `json:"schedule_at,omitempty"`
	DeferOnQuietHours bool            `json:"defer_on_quiet_hours,omitempty"`
	ActorID           string          `json:"actor_id,omitempty"`
	Metadata          map[string]any  `json:"metadata,omitempty"`
}

// Engine coordinates providers, templates, compliance rules, and store persistence.
type Engine struct {
	mu        sync.RWMutex
	store     store.Store
	templates *templates.Registry
	guard     *compliance.Guard
	audit     *audit.Logger
	providers map[store.Channel][]provider.Provider
	clock     func() time.Time
	claims    store.MessageStateStore
	receipts  store.ProviderMessageStore
	idemLocks keyedLocks
	msgLocks  keyedLocks
}

// keyedLocks serializes concurrent sends that share an idempotency key while
// allowing unrelated sends to proceed in parallel.
type keyedLocks struct {
	mu sync.Mutex
	m  map[string]*keyedLockRef
}

type keyedLockRef struct {
	gate chan struct{}
	refs int
}

func (k *keyedLocks) lock(ctx context.Context, key string) (func(), error) {
	k.mu.Lock()
	if k.m == nil {
		k.m = make(map[string]*keyedLockRef)
	}
	ref := k.m[key]
	if ref == nil {
		ref = &keyedLockRef{gate: make(chan struct{}, 1)}
		k.m[key] = ref
	}
	ref.refs++
	k.mu.Unlock()

	unref := func() {
		k.mu.Lock()
		ref.refs--
		if ref.refs == 0 {
			delete(k.m, key)
		}
		k.mu.Unlock()
	}
	select {
	case ref.gate <- struct{}{}:
		return func() {
			<-ref.gate
			unref()
		}, nil
	case <-ctx.Done():
		unref()
		return nil, ctx.Err()
	}
}

// maxBodyBytes bounds a single message body. The HTTP API already caps
// request bodies at 1 MiB; applying the same bound in the engine stops a
// direct Go caller from accidentally sending (and paying for) a multi-MB
// "message" built from the wrong variable.
const maxBodyBytes = 1 << 20

var (
	validChannelNames  = []string{"sms", "whatsapp", "email", "push"}
	validCategoryNames = []string{"transactional", "service", "marketing", "emergency"}
)

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	value := reflect.ValueOf(v)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

// New constructs a notification delivery Engine.
func New(st store.Store, tpl *templates.Registry, guard *compliance.Guard, aud *audit.Logger, clock func() time.Time) *Engine {
	if isNilValue(st) {
		st = nil
	}
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	operational := st
	for {
		split, ok := operational.(*store.SplitStore)
		if !ok {
			break
		}
		operational = split.Primary
	}
	claims, _ := operational.(store.MessageStateStore)
	receipts, _ := operational.(store.ProviderMessageStore)
	return &Engine{
		store:     st,
		templates: tpl,
		guard:     guard,
		audit:     aud,
		providers: map[store.Channel][]provider.Provider{},
		clock:     clock,
		claims:    claims,
		receipts:  receipts,
	}
}

// RegisterProvider attaches p to handle p.Channel() dispatches in priority order.
// A nil provider, a provider whose Channel() panics, or one reporting an
// unsupported channel is ignored (and logged) instead of crashing the host
// application or silently sitting unreachable in the routing table.
func (e *Engine) RegisterProvider(p provider.Provider) {
	if e == nil || isNilValue(p) {
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			slog.Error("kenya-notify: ignoring provider that panicked during registration", "panic", rec)
		}
	}()
	ch := p.Channel()
	if !ch.Valid() {
		slog.Error("kenya-notify: ignoring provider with unsupported channel", "provider", safeProviderName(p), "channel", string(ch))
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.providers == nil {
		e.providers = map[store.Channel][]provider.Provider{}
	}
	e.providers[ch] = append(e.providers[ch], p)
}

func safeProviderName(p provider.Provider) (name string) {
	defer func() {
		if rec := recover(); rec != nil {
			name = "unknown"
		}
	}()
	name = p.Name()
	if name == "" {
		name = "unknown"
	}
	return name
}

// safeProviderSend converts a panicking provider into an ordinary delivery
// failure so one buggy transport cannot crash the host application or
// prevent fallback to a healthy provider.
func safeProviderSend(ctx context.Context, p provider.Provider, req provider.DispatchRequest) (res *provider.DispatchResult, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			res = nil
			err = fmt.Errorf("provider %s panicked during send: %v", safeProviderName(p), rec)
		}
	}()
	return p.Send(ctx, req)
}

// safeContext keeps a nil caller context from panicking inside an HTTP transport.
func safeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func normalizeChannel(ch store.Channel) store.Channel {
	return store.Channel(strings.ToLower(strings.TrimSpace(string(ch))))
}

// normalizeLocaleCode maps common locale spellings ("english", "en-US",
// "swahili", "SW_KE") to en/sw; anything else is lower-cased and left for
// the template registry's fallback chain.
func normalizeLocaleCode(locale string) string {
	loc := strings.ToLower(strings.TrimSpace(locale))
	if loc == "" {
		return ""
	}
	base := loc
	if i := strings.IndexAny(loc, "-_"); i >= 0 {
		base = loc[:i]
	}
	switch base {
	case "en", "eng", "english":
		return "en"
	case "sw", "swa", "swahili", "kiswahili":
		return "sw"
	}
	return loc
}

func unknownValueError(kind, value string, valid []string) error {
	if hint := provider.SuggestNearest(value, valid); hint != "" {
		return fmt.Errorf("%w: unknown %s %q; did you mean %q? (valid: %s)", ErrInvalidRequest, kind, value, hint, strings.Join(valid, ", "))
	}
	return fmt.Errorf("%w: unknown %s %q (valid: %s)", ErrInvalidRequest, kind, value, strings.Join(valid, ", "))
}

func normalizeRecipient(ch store.Channel, raw string) (string, string, error) {
	raw = strings.TrimSpace(raw)
	switch ch {
	case store.ChannelSMS, store.ChannelWhatsApp:
		e164, _, carrier, err := phone.Normalize(raw)
		if err != nil {
			return "", "", fmt.Errorf("%w: invalid %s recipient: %w", ErrInvalidRequest, ch, err)
		}
		return e164, carrier, nil
	case store.ChannelEmail:
		address, err := mail.ParseAddress(raw)
		if err != nil || strings.ContainsAny(raw, "\r\n") || len(address.Address) > 254 {
			return "", "", fmt.Errorf("%w: invalid email recipient", ErrInvalidRequest)
		}
		return address.Address, "", nil
	default:
		if raw == "" {
			return "", "", fmt.Errorf("%w: %s recipient is required", ErrInvalidRequest, ch)
		}
		if len(raw) > 4096 || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return "", "", fmt.Errorf("%w: invalid %s recipient: device tokens must not contain whitespace (did you paste more than one token?)", ErrInvalidRequest, ch)
		}
		return raw, "", nil
	}
}

func channelRecipient(msg *store.Message, ch store.Channel) (string, error) {
	raw := msg.Recipient
	if ch != msg.Channel {
		switch ch {
		case store.ChannelSMS, store.ChannelWhatsApp:
			if msg.NormalizedPhone != "" {
				raw = msg.NormalizedPhone
			}
		case store.ChannelEmail:
			if address, ok := msg.Metadata["email"].(string); ok && address != "" {
				raw = address
			}
		case store.ChannelPush:
			if token, ok := msg.Metadata["push_token"].(string); ok && token != "" {
				raw = token
			}
		}
	}
	recipient, _, err := normalizeRecipient(ch, raw)
	return recipient, err
}

func storageError(operation string, err error) error {
	return fmt.Errorf("%w: %s: %w", ErrPersistence, operation, err)
}

func requestFingerprint(req SendRequest) (string, error) {
	// The tenant and key already identify the reservation. The actor can differ
	// when a worker retries the same delivery.
	req.TenantID, req.IdempotencyKey, req.ActorID = "", "", ""
	if req.ScheduleAt != nil {
		scheduled := req.ScheduleAt.UTC()
		req.ScheduleAt = &scheduled
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("%w: idempotent send variables and metadata must be JSON-serializable", ErrInvalidRequest)
	}
	return fmt.Sprintf("v1:%x", sha256.Sum256(raw)), nil
}

func replayMessage(existing *store.Message, tenant, key, fingerprint string) (*store.Message, error) {
	if existing == nil || existing.TenantID != tenant || existing.IdempotencyKey != key || key == "" {
		return nil, storageError("loading idempotent message", errors.New("reservation does not match tenant and key"))
	}
	// Older records only have the key. Their complete original request cannot
	// be reconstructed from the rendered message.
	if existing.IdempotencyFingerprint != "" && existing.IdempotencyFingerprint != fingerprint {
		return nil, ErrIdempotencyConflict
	}
	return existing, nil
}

// Send validates, renders, compliance-checks, and delivers (or schedules) req across
// its primary channel and any configured fallback channels.
func (e *Engine) Send(ctx context.Context, req SendRequest) (*store.Message, error) {
	ctx = safeContext(ctx)
	if e == nil || isNilValue(e.store) || e.templates == nil || e.guard == nil {
		return nil, fmt.Errorf("kenyanotify: notification engine is not configured (nil store, templates or guard)")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req.TenantID = strings.TrimSpace(req.TenantID)
	if req.TenantID == "" || len(req.TenantID) > 90 || strings.ContainsFunc(req.TenantID, unicode.IsControl) {
		return nil, fmt.Errorf("%w: tenant_id must be 1–90 bytes without control characters", ErrInvalidRequest)
	}
	req.Channel = normalizeChannel(req.Channel)
	if req.Channel == "" {
		req.Channel = store.ChannelSMS
	}
	if !req.Channel.Valid() {
		return nil, unknownValueError("channel", string(req.Channel), validChannelNames)
	}
	var fallback []store.Channel
	for _, ch := range req.FallbackChannels {
		ch = normalizeChannel(ch)
		if !ch.Valid() {
			return nil, unknownValueError("fallback channel", string(ch), validChannelNames)
		}
		if ch != req.Channel && !slices.Contains(fallback, ch) {
			fallback = append(fallback, ch)
		}
	}
	req.FallbackChannels = fallback
	req.Category = store.Category(strings.ToLower(strings.TrimSpace(string(req.Category))))
	if req.Category != "" && !req.Category.Valid() {
		return nil, unknownValueError("category", string(req.Category), validCategoryNames)
	}
	req.TemplateCode = strings.TrimSpace(req.TemplateCode)
	req.Locale = normalizeLocaleCode(req.Locale)
	if req.Locale == "" {
		req.Locale = "en"
	}
	if req.Category == "" && req.TemplateCode == "" {
		req.Category = store.CategoryTransactional
	}
	// The key is intentionally not trimmed here: records stored by older
	// versions may carry keys with surrounding spaces, and trimming would
	// make them unfindable (turning a replay into a duplicate send). The
	// top-level client trims before calling the engine.
	if len(req.IdempotencyKey) > 255 || strings.ContainsFunc(req.IdempotencyKey, unicode.IsControl) {
		return nil, fmt.Errorf("%w: idempotency_key must be at most 255 bytes without control characters", ErrInvalidRequest)
	}
	recipient, carrier, err := normalizeRecipient(req.Channel, req.Recipient)
	if err != nil {
		return nil, err
	}
	req.Recipient = recipient
	// Vars/Metadata are persisted as JSON; catching an unserializable value
	// (channel, func, cycle) here yields an actionable request error
	// instead of an opaque storage failure after validation passed.
	if req.Vars != nil {
		if _, err := json.Marshal(req.Vars); err != nil {
			return nil, fmt.Errorf("%w: vars must be JSON-serializable: %v", ErrInvalidRequest, err)
		}
	}
	if req.Metadata != nil {
		if _, err := json.Marshal(req.Metadata); err != nil {
			return nil, fmt.Errorf("%w: metadata must be JSON-serializable: %v", ErrInvalidRequest, err)
		}
	}
	var messageID, fingerprint string
	if req.IdempotencyKey != "" {
		fingerprint, err = requestFingerprint(req)
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256([]byte(req.IdempotencyKey))
		messageID = fmt.Sprintf("msg_%x", digest[:16])
		unlock, err := e.idemLocks.lock(ctx, req.TenantID+"::"+messageID)
		if err != nil {
			return nil, err
		}
		defer unlock()
		existing, err := e.store.GetMessageByIdempotencyKey(ctx, req.TenantID, req.IdempotencyKey)
		if err == nil {
			return replayMessage(existing, req.TenantID, req.IdempotencyKey, fingerprint)
		}
		// A failed lookup must not silently turn into a duplicate send.
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, storageError("looking up idempotency key", err)
		}
	} else {
		messageID = randID("msg")
	}

	now := e.clock()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var normE164 string
	if req.Channel == store.ChannelSMS || req.Channel == store.ChannelWhatsApp {
		normE164 = recipient
	}

	if req.ScheduleAt != nil && req.ScheduleAt.IsZero() {
		return nil, fmt.Errorf("%w: schedule_at must not be the zero time (pass nil to send immediately, or a real future time)", ErrInvalidRequest)
	}
	subj := req.Subject
	body := req.Body
	loc := req.Locale
	cat := req.Category
	if req.TemplateCode != "" && strings.TrimSpace(req.Body) != "" {
		return nil, fmt.Errorf("%w: provide either body or template_code, not both (body would be sent as-is and the template ignored; remove one)", ErrInvalidRequest)
	}
	if req.TemplateCode != "" {
		tplSubj, tplBody, usedLoc, tplCat, err := e.templates.Render(ctx, req.TenantID, req.TemplateCode, loc, req.Vars)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				if hint := e.suggestTemplateCode(ctx, req.TenantID, req.TemplateCode); hint != "" {
					return nil, fmt.Errorf("%w; did you mean %q?", err, hint)
				}
			}
			return nil, err
		}
		if subj == "" {
			subj = tplSubj
		}
		if body == "" {
			body = tplBody
		}
		loc = usedLoc
		if cat == "" || tplCat == store.CategoryMarketing {
			cat = tplCat
		}
	}
	if cat == "" {
		cat = store.CategoryTransactional
	}
	if !cat.Valid() {
		return nil, unknownValueError("category", string(cat), validCategoryNames)
	}
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("%w: message body or valid template_code is required", ErrInvalidRequest)
	}
	if len(body) > maxBodyBytes {
		return nil, fmt.Errorf("%w: message body exceeds %d byte limit (%d bytes); send a shorter message or split it", ErrInvalidRequest, maxBodyBytes, len(body))
	}

	segs, _, cost := templates.CalculateSMSSegments(body)
	msg := &store.Message{
		ID:                     messageID,
		TenantID:               req.TenantID,
		IdempotencyKey:         req.IdempotencyKey,
		IdempotencyFingerprint: fingerprint,
		Recipient:              recipient,
		NormalizedPhone:        normE164,
		Carrier:                carrier,
		Channel:                req.Channel,
		ActiveChannel:          req.Channel,
		FallbackChannels:       fallback,
		Category:               cat,
		Locale:                 loc,
		TemplateCode:           req.TemplateCode,
		Subject:                subj,
		Body:                   body,
		Segments:               segs,
		EstimatedCostKES:       cost,
		Status:                 store.StatusSending,
		CreatedAt:              now,
		UpdatedAt:              now,
		Metadata:               req.Metadata,
	}

	deferUntil, compErr := e.guard.CheckSend(ctx, req.TenantID, recipient, req.Channel, cat, now, req.DeferOnQuietHours)
	if compErr != nil {
		if !complianceBlocked(compErr) {
			return nil, storageError("checking send policy", compErr)
		}
		msg.Status, msg.FailureReason = store.StatusBlocked, compErr.Error()
	}

	if req.ScheduleAt != nil && req.ScheduleAt.After(now) && (deferUntil == nil || req.ScheduleAt.After(*deferUntil)) {
		deferUntil = req.ScheduleAt
	}
	if compErr == nil && deferUntil != nil && deferUntil.After(now) {
		msg.Status = store.StatusScheduled
		msg.ScheduledFor = deferUntil
	}
	created, err := e.reserveMessage(ctx, msg)
	if err != nil {
		return nil, storageError("reserving message", err)
	}
	if !created {
		existing, err := e.store.GetMessage(ctx, msg.TenantID, msg.ID)
		if err != nil {
			return nil, storageError("loading reserved message", err)
		}
		return replayMessage(existing, msg.TenantID, msg.IdempotencyKey, fingerprint)
	}
	if compErr != nil {
		e.logAudit(ctx, req.TenantID, req.ActorID, "message.blocked", msg.ID, "blocked", map[string]any{"reason": compErr.Error(), "category": cat})
		return msg, compErr
	}
	if msg.Status == store.StatusScheduled {
		e.logAudit(ctx, req.TenantID, req.ActorID, "message.scheduled", msg.ID, "scheduled", map[string]any{"scheduled_for": deferUntil})
		return msg, nil
	}

	return e.dispatchWithFallback(ctx, msg, req.ActorID, now)
}

func (e *Engine) suggestTemplateCode(ctx context.Context, tenantID, code string) string {
	list, err := e.store.ListTemplates(ctx, tenantID)
	if err != nil {
		return ""
	}
	codes := make([]string, 0, len(list))
	for _, t := range list {
		if t != nil {
			codes = append(codes, t.Code)
		}
	}
	return provider.SuggestNearest(code, codes)
}

func complianceBlocked(err error) bool {
	return errors.Is(err, compliance.ErrRecipientOptedOut) || errors.Is(err, compliance.ErrQuietHoursBlocked) ||
		errors.Is(err, compliance.ErrRateLimitExceeded)
}

func (e *Engine) reserveMessage(ctx context.Context, msg *store.Message) (bool, error) {
	if e.claims != nil {
		return e.claims.InsertMessage(ctx, msg)
	}
	err := e.store.SaveMessage(ctx, msg)
	return err == nil, err
}

func (e *Engine) updateMessage(ctx context.Context, before, after *store.Message) (bool, error) {
	if e.claims != nil {
		return e.claims.UpdateMessageIfCurrent(ctx, before, after)
	}
	err := e.store.SaveMessage(ctx, after)
	return err == nil, err
}

func (e *Engine) dispatchWithFallback(ctx context.Context, msg *store.Message, actorID string, now time.Time) (*store.Message, error) {
	channels := append([]store.Channel{msg.Channel}, msg.FallbackChannels...)
	var lastErr error
dispatch:
	for _, ch := range channels {
		if err := ctx.Err(); err != nil {
			lastErr = err
			break
		}
		e.mu.RLock()
		provs := append([]provider.Provider(nil), e.providers[ch]...)
		e.mu.RUnlock()
		if len(provs) == 0 {
			lastErr = fmt.Errorf("no provider configured for channel %s", ch)
			msg.Attempts = append(msg.Attempts, store.DeliveryAttempt{
				AttemptedAt: e.clock(), Channel: ch, Provider: "none", Status: "failed", Error: lastErr.Error(),
			})
			continue
		}
		targetRecipient, err := channelRecipient(msg, ch)
		if err == nil && ch != msg.Channel {
			_, err = e.guard.CheckDispatch(ctx, msg, targetRecipient, ch, e.dispatchTime(now), false)
			if err != nil && !complianceBlocked(err) {
				lastErr = storageError("checking fallback policy", err)
				break
			}
		}
		if err != nil {
			lastErr = err
			msg.Attempts = append(msg.Attempts, store.DeliveryAttempt{
				AttemptedAt: e.dispatchTime(now), Channel: ch, Status: "skipped", Error: err.Error(),
			})
			continue
		}

		for _, p := range provs {
			if err := ctx.Err(); err != nil {
				lastErr = err
				break dispatch
			}
			if msg.Category == store.CategoryMarketing && compliance.IsQuietHoursEAT(e.dispatchTime(now)) {
				lastErr = compliance.ErrQuietHoursBlocked
				break dispatch
			}
			start := time.Now()
			res, err := safeProviderSend(ctx, p, provider.DispatchRequest{
				TenantID: msg.TenantID, MessageID: msg.ID, Channel: ch,
				Recipient: targetRecipient, Subject: msg.Subject, Body: msg.Body,
				TemplateCode: msg.TemplateCode, Locale: msg.Locale, Metadata: msg.Metadata,
			})
			elapsed := time.Since(start).Milliseconds()
			if err == nil && res != nil {
				sentAt := e.dispatchTime(now)
				msg.ActiveChannel = ch
				msg.Provider = res.Provider
				if msg.Provider == "" {
					msg.Provider = safeProviderName(p)
				}
				msg.ProviderMessageID = res.ProviderMessageID
				if msg.ProviderMessageID == "" {
					// A provider that omits its message ID still leaves a
					// traceable reference tied to our own message ID.
					msg.ProviderMessageID = "local_" + msg.ID
				}
				msg.Status = store.StatusSent
				msg.SentAt = &sentAt
				msg.UpdatedAt = sentAt
				msg.FailureReason = ""
				msg.Attempts = append(msg.Attempts, store.DeliveryAttempt{
					AttemptedAt: sentAt, Channel: ch, Provider: msg.Provider,
					ProviderMessageID: msg.ProviderMessageID, Status: "sent", LatencyMs: elapsed,
				})
				return msg, e.finishDispatch(ctx, msg, actorID, "message.sent", "ok", map[string]any{
					"channel": ch, "provider": msg.Provider, "segments": msg.Segments,
				})
			}
			if err == nil {
				err = fmt.Errorf("empty provider result")
			}
			lastErr = err
			msg.Attempts = append(msg.Attempts, store.DeliveryAttempt{
				AttemptedAt: e.dispatchTime(now), Channel: ch, Provider: safeProviderName(p),
				Status: "failed", Error: redaction.RedactString(err.Error()), LatencyMs: elapsed,
			})
		}
	}

	msg.Status = store.StatusFailed
	msg.UpdatedAt = e.dispatchTime(now)
	if lastErr != nil {
		msg.FailureReason = redaction.RedactString(lastErr.Error())
	}
	if err := e.finishDispatch(ctx, msg, actorID, "message.failed", "failed", map[string]any{"reason": msg.FailureReason}); err != nil {
		return msg, err
	}
	return msg, fmt.Errorf("all delivery attempts failed: %w", lastErr)
}

func (e *Engine) dispatchTime(now time.Time) time.Time {
	if e == nil || e.clock == nil {
		return now
	}
	if current := e.clock(); current.After(now) {
		return current
	}
	return now
}

func (e *Engine) finishDispatch(ctx context.Context, msg *store.Message, actor, action, outcome string, details map[string]any) error {
	// A provider may have accepted the message just as the caller disconnected.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := e.store.SaveMessage(ctx, msg); err != nil {
		return storageError("persisting delivery outcome", err)
	}
	e.logAudit(ctx, msg.TenantID, actor, action, msg.ID, outcome, details)
	return nil
}

// SendBatch sends multiple requests and returns per-item results without aborting the batch.
func (e *Engine) SendBatch(ctx context.Context, reqs []SendRequest) ([]*store.Message, int, int) {
	out := make([]*store.Message, 0, len(reqs))
	var okCnt, failCnt int
	for _, r := range reqs {
		m, err := e.Send(ctx, r)
		if err != nil {
			failCnt++
		} else {
			okCnt++
		}
		if m != nil {
			out = append(out, m)
		}
	}
	return out, okCnt, failCnt
}

// ProcessScheduled dispatches up to 100 due messages whose ScheduledFor <= now.
func (e *Engine) ProcessScheduled(ctx context.Context, tenantID string, now time.Time) (int, error) {
	ctx = safeContext(ctx)
	if e == nil || isNilValue(e.store) {
		return 0, fmt.Errorf("kenyanotify: notification engine is not configured (nil store)")
	}
	const maxMessages = 100
	list, err := e.store.ListMessages(ctx, store.Filter{
		TenantID: tenantID, Status: store.StatusScheduled, DueBefore: &now, Limit: maxMessages,
	})
	if err != nil {
		return 0, err
	}
	dispatched := 0
	for _, m := range list[:min(len(list), maxMessages)] {
		if err := ctx.Err(); err != nil {
			return dispatched, err
		}
		sent, err := e.processScheduled(ctx, m, now)
		if err != nil {
			return dispatched, err
		}
		if sent {
			dispatched++
		}
	}
	return dispatched, nil
}

func (e *Engine) processScheduled(ctx context.Context, candidate *store.Message, now time.Time) (bool, error) {
	unlock, err := e.msgLocks.lock(ctx, candidate.TenantID+"::"+candidate.ID)
	if err != nil {
		return false, err
	}
	defer unlock()
	msg, err := e.store.GetMessage(ctx, candidate.TenantID, candidate.ID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if msg.Status != store.StatusScheduled || msg.ScheduledFor == nil || msg.ScheduledFor.After(now) {
		return false, nil
	}
	recipient, err := channelRecipient(msg, msg.Channel)
	if err != nil {
		return false, err
	}
	now = e.dispatchTime(now)
	deferUntil, err := e.guard.CheckDispatch(ctx, msg, recipient, msg.Channel, now, true)
	next := *msg
	next.UpdatedAt = now
	switch {
	case complianceBlocked(err):
		next.Status, next.FailureReason = store.StatusBlocked, err.Error()
	case err != nil:
		return false, storageError("checking scheduled send policy", err)
	case deferUntil != nil:
		next.ScheduledFor = deferUntil
	default:
		next.Status = store.StatusSending
	}
	changed, err := e.updateMessage(ctx, msg, &next)
	if err != nil || !changed {
		return false, err
	}
	if next.Status == store.StatusBlocked {
		e.logAudit(ctx, msg.TenantID, "scheduler", "message.blocked", msg.ID, "blocked", map[string]any{"reason": next.FailureReason})
	}
	if next.Status != store.StatusSending {
		return false, nil
	}
	_, err = e.dispatchWithFallback(ctx, &next, "scheduler", now)
	if errors.Is(err, ErrPersistence) || ctx.Err() != nil {
		return false, err
	}
	return err == nil, nil
}

// IngestDeliveryReport processes provider DLRs and inbound replies (including Kenyan STOP/TOKA opt-outs).
func (e *Engine) IngestDeliveryReport(ctx context.Context, tenantID string, rep *provider.DeliveryReport) (*store.Message, *store.OptOutRecord, error) {
	ctx = safeContext(ctx)
	if e == nil || isNilValue(e.store) {
		return nil, nil, fmt.Errorf("kenyanotify: notification engine is not configured (nil store)")
	}
	if rep == nil || strings.TrimSpace(tenantID) == "" {
		return nil, nil, fmt.Errorf("%w: tenant and delivery report are required", ErrInvalidRequest)
	}
	eventID := randID("wh")
	if rep.ProviderMessageID != "" {
		fingerprint := sha256.Sum256([]byte(rep.Provider + "\x00" + rep.ProviderMessageID + "\x00" + string(rep.Status)))
		eventID = fmt.Sprintf("wh_%x", fingerprint[:16])
	}
	ev := &store.WebhookEvent{
		ID: eventID, TenantID: tenantID, Provider: rep.Provider,
		EventType: string(rep.Status), ExternalID: rep.ProviderMessageID,
		Recipient: rep.Recipient, Payload: redaction.RedactMap(rep.Raw), ReceivedAt: e.clock(),
	}
	if err := e.store.SaveWebhookEvent(ctx, ev); err != nil {
		return nil, nil, storageError("saving webhook event", err)
	}

	var optOut *store.OptOutRecord
	if isStop, kw := compliance.IsStopKeyword(rep.InboundText); isStop && rep.Recipient != "" {
		lockKey := tenantID + "::optout::" + phone.RecipientForms(rep.Recipient)[0]
		unlock, err := e.msgLocks.lock(ctx, lockKey)
		if err != nil {
			return nil, nil, err
		}
		opted, rec, err := e.guard.IsOptedOut(ctx, tenantID, rep.Recipient, "all")
		if err == nil && !opted {
			rec, err = e.guard.RecordOptOut(ctx, tenantID, rep.Recipient, "all", kw, "inbound "+kw+" keyword")
		}
		unlock()
		if err != nil {
			return nil, nil, storageError("recording inbound opt-out", err)
		}
		optOut = rec
	}

	switch rep.Status {
	case store.StatusSent, store.StatusDelivered, store.StatusRead, store.StatusFailed:
	default:
		return nil, optOut, nil
	}
	if rep.ProviderMessageID == "" || rep.Provider == "" {
		return nil, optOut, nil
	}
	msg, err := e.findReceipt(ctx, tenantID, rep)
	if errors.Is(err, store.ErrNotFound) {
		return nil, optOut, ErrReceiptPending
	}
	if err != nil {
		return nil, optOut, storageError("looking up delivery receipt", err)
	}
	unlock, err := e.msgLocks.lock(ctx, msg.TenantID+"::"+msg.ID)
	if err != nil {
		return nil, optOut, err
	}
	defer unlock()
	for {
		if err := ctx.Err(); err != nil {
			return nil, optOut, err
		}
		msg, err = e.store.GetMessage(ctx, msg.TenantID, msg.ID)
		if err != nil {
			return nil, optOut, storageError("loading receipt message", err)
		}
		if !shouldApplyReceipt(msg.Status, rep.Status) {
			return msg, optOut, nil
		}
		next := *msg
		next.Status = rep.Status
		next.UpdatedAt = e.clock()
		if next.DeliveredAt == nil && (rep.Status == store.StatusDelivered || rep.Status == store.StatusRead) {
			delivered := rep.OccurredAt
			if delivered.IsZero() || (msg.SentAt != nil && delivered.Before(*msg.SentAt)) || delivered.After(next.UpdatedAt) {
				delivered = next.UpdatedAt
			}
			next.DeliveredAt = &delivered
		}
		next.FailureReason = ""
		if rep.Status == store.StatusFailed {
			next.FailureReason = redaction.RedactString(rep.FailureReason)
		}
		changed, err := e.updateMessage(ctx, msg, &next)
		if err != nil {
			return nil, optOut, storageError("saving delivery receipt", err)
		}
		if changed {
			e.logAudit(ctx, next.TenantID, "webhook:"+rep.Provider, "message.dlr."+string(rep.Status), next.ID, "ok", nil)
			return &next, optOut, nil
		}
	}
}

func (e *Engine) findReceipt(ctx context.Context, tenantID string, rep *provider.DeliveryReport) (*store.Message, error) {
	if e.receipts != nil {
		return e.receipts.GetProviderMessage(ctx, tenantID, rep.Provider, rep.ProviderMessageID)
	}
	msg, err := e.store.GetMessageByProviderID(ctx, rep.ProviderMessageID)
	if err != nil {
		return nil, err
	}
	if msg == nil || msg.TenantID != tenantID || msg.Provider != rep.Provider || msg.ProviderMessageID != rep.ProviderMessageID {
		return nil, store.ErrNotFound
	}
	return msg, nil
}

func shouldApplyReceipt(current, reported store.MessageStatus) bool {
	switch current {
	case store.StatusSent:
		return reported != store.StatusSent
	case store.StatusDelivered:
		return reported == store.StatusRead
	case store.StatusFailed:
		return reported == store.StatusDelivered || reported == store.StatusRead
	default:
		return false
	}
}

func (e *Engine) logAudit(ctx context.Context, tenantID, actor, action, resID, outcome string, details map[string]any) {
	if e.audit == nil {
		return
	}
	if actor == "" {
		actor = "system"
	}
	_, err := e.audit.Record(ctx, audit.Event{
		TenantID: tenantID, ActorID: actor, Action: action,
		ResourceType: "message", ResourceID: resID, Outcome: outcome, Details: details,
	})
	if err != nil {
		slog.ErrorContext(ctx, "could not record notification audit entry", "action", action)
	}
}

func randID(prefix string) string { return id.New(prefix) }
