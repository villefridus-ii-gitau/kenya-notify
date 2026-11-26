// Package engine orchestrates idempotent, bilingual, compliance-guarded,
// multi-channel notification dispatch with automatic fallback and DLR/reply handling.
package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kenya-notify/kenya-notify/audit"
	"github.com/kenya-notify/kenya-notify/compliance"
	"github.com/kenya-notify/kenya-notify/internal/id"
	"github.com/kenya-notify/kenya-notify/phone"
	"github.com/kenya-notify/kenya-notify/provider"
	"github.com/kenya-notify/kenya-notify/store"
	"github.com/kenya-notify/kenya-notify/templates"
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
	idemLocks keyedLocks
}

// keyedLocks serializes concurrent sends that share an idempotency key while
// allowing unrelated sends to proceed in parallel.
type keyedLocks struct {
	mu sync.Mutex
	m  map[string]*keyedLockRef
}

type keyedLockRef struct {
	mu   sync.Mutex
	refs int
}

func (k *keyedLocks) lock(key string) func() {
	k.mu.Lock()
	if k.m == nil {
		k.m = make(map[string]*keyedLockRef)
	}
	ref := k.m[key]
	if ref == nil {
		ref = &keyedLockRef{}
		k.m[key] = ref
	}
	ref.refs++
	k.mu.Unlock()

	ref.mu.Lock()
	return func() {
		ref.mu.Unlock()
		k.mu.Lock()
		ref.refs--
		if ref.refs == 0 {
			delete(k.m, key)
		}
		k.mu.Unlock()
	}
}

// New constructs a notification delivery Engine.
func New(st store.Store, tpl *templates.Registry, guard *compliance.Guard, aud *audit.Logger, clock func() time.Time) *Engine {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	return &Engine{
		store:     st,
		templates: tpl,
		guard:     guard,
		audit:     aud,
		providers: map[store.Channel][]provider.Provider{},
		clock:     clock,
	}
}

// RegisterProvider attaches p to handle p.Channel() dispatches in priority order.
func (e *Engine) RegisterProvider(p provider.Provider) {
	if p == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	ch := p.Channel()
	e.providers[ch] = append(e.providers[ch], p)
}

// safeContext keeps a nil caller context from panicking inside an HTTP transport.
func safeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// Send validates, renders, compliance-checks, and delivers (or schedules) req across
// its primary channel and any configured fallback channels.
func (e *Engine) Send(ctx context.Context, req SendRequest) (*store.Message, error) {
	ctx = safeContext(ctx)
	if req.TenantID == "" || strings.TrimSpace(req.Recipient) == "" {
		return nil, fmt.Errorf("tenant_id and recipient are required")
	}
	if req.Channel == "" {
		req.Channel = store.ChannelSMS
	}
	if req.IdempotencyKey != "" {
		unlock := e.idemLocks.lock(req.TenantID + "::" + req.IdempotencyKey)
		defer unlock()
		existing, err := e.store.GetMessageByIdempotencyKey(ctx, req.TenantID, req.IdempotencyKey)
		if err == nil && existing != nil {
			return existing, nil
		}
		// A failed lookup must not silently turn into a duplicate send.
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("idempotency lookup failed: %w", err)
		}
	}

	now := e.clock()
	recipient := strings.TrimSpace(req.Recipient)
	var normE164, carrier string
	if req.Channel == store.ChannelSMS || req.Channel == store.ChannelWhatsApp {
		e164, _, car, err := phone.Normalize(recipient)
		if err != nil {
			return nil, err
		}
		recipient = e164
		normE164 = e164
		carrier = car
	}

	subj := req.Subject
	body := req.Body
	loc := req.Locale
	if loc == "" {
		loc = "en"
	}
	cat := req.Category
	if req.TemplateCode != "" {
		tplSubj, tplBody, usedLoc, tplCat, err := e.templates.Render(ctx, req.TenantID, req.TemplateCode, loc, req.Vars)
		if err != nil {
			return nil, err
		}
		if subj == "" {
			subj = tplSubj
		}
		if body == "" {
			body = tplBody
		}
		loc = usedLoc
		if cat == "" {
			cat = tplCat
		}
	}
	if cat == "" {
		cat = store.CategoryTransactional
	}
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("message body or valid template_code is required")
	}

	segs, _, cost := templates.CalculateSMSSegments(body)
	msg := &store.Message{
		ID:               randID("msg"),
		TenantID:         req.TenantID,
		IdempotencyKey:   req.IdempotencyKey,
		Recipient:        recipient,
		NormalizedPhone:  normE164,
		Carrier:          carrier,
		Channel:          req.Channel,
		ActiveChannel:    req.Channel,
		FallbackChannels: req.FallbackChannels,
		Category:         cat,
		Locale:           loc,
		TemplateCode:     req.TemplateCode,
		Subject:          subj,
		Body:             body,
		Segments:         segs,
		EstimatedCostKES: cost,
		Status:           store.StatusQueued,
		CreatedAt:        now,
		UpdatedAt:        now,
		Metadata:         req.Metadata,
	}

	deferUntil, compErr := e.guard.CheckSend(ctx, req.TenantID, recipient, req.Channel, cat, now, req.DeferOnQuietHours)
	if compErr != nil {
		msg.Status = store.StatusBlocked
		msg.FailureReason = compErr.Error()
		_ = e.store.SaveMessage(ctx, msg)
		e.logAudit(ctx, req.TenantID, req.ActorID, "message.blocked", msg.ID, "blocked", map[string]any{"reason": compErr.Error(), "category": cat})
		return msg, compErr
	}

	if req.ScheduleAt != nil && req.ScheduleAt.After(now) {
		deferUntil = req.ScheduleAt
	}
	if deferUntil != nil && deferUntil.After(now) {
		msg.Status = store.StatusScheduled
		msg.ScheduledFor = deferUntil
		if err := e.store.SaveMessage(ctx, msg); err != nil {
			return nil, err
		}
		e.logAudit(ctx, req.TenantID, req.ActorID, "message.scheduled", msg.ID, "scheduled", map[string]any{"scheduled_for": deferUntil})
		return msg, nil
	}

	return e.dispatchWithFallback(ctx, msg, req.ActorID)
}

func (e *Engine) dispatchWithFallback(ctx context.Context, msg *store.Message, actorID string) (*store.Message, error) {
	channels := append([]store.Channel{msg.Channel}, msg.FallbackChannels...)
	var lastErr error
	for _, ch := range channels {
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
		targetRecipient := msg.Recipient
		if ch == store.ChannelSMS || ch == store.ChannelWhatsApp {
			if msg.NormalizedPhone == "" {
				if e164, _, _, err := phone.Normalize(targetRecipient); err == nil {
					targetRecipient = e164
					msg.NormalizedPhone = e164
				}
			} else {
				targetRecipient = msg.NormalizedPhone
			}
		} else if ch == store.ChannelEmail {
			if em, ok := msg.Metadata["email"].(string); ok && em != "" {
				targetRecipient = em
			}
		} else if ch == store.ChannelPush {
			if pt, ok := msg.Metadata["push_token"].(string); ok && pt != "" {
				targetRecipient = pt
			}
		}

		for _, p := range provs {
			start := time.Now()
			res, err := p.Send(ctx, provider.DispatchRequest{
				TenantID: msg.TenantID, MessageID: msg.ID, Channel: ch,
				Recipient: targetRecipient, Subject: msg.Subject, Body: msg.Body,
				TemplateCode: msg.TemplateCode, Locale: msg.Locale, Metadata: msg.Metadata,
			})
			elapsed := time.Since(start).Milliseconds()
			if err == nil && res != nil {
				now := e.clock()
				msg.ActiveChannel = ch
				msg.Provider = res.Provider
				msg.ProviderMessageID = res.ProviderMessageID
				msg.Status = store.StatusSent
				msg.SentAt = &now
				msg.UpdatedAt = now
				msg.FailureReason = ""
				msg.Attempts = append(msg.Attempts, store.DeliveryAttempt{
					AttemptedAt: now, Channel: ch, Provider: res.Provider,
					ProviderMessageID: res.ProviderMessageID, Status: "sent", LatencyMs: elapsed,
				})
				if err := e.store.SaveMessage(ctx, msg); err != nil {
					return nil, err
				}
				e.logAudit(ctx, msg.TenantID, actorID, "message.sent", msg.ID, "ok", map[string]any{
					"channel": ch, "provider": res.Provider, "segments": msg.Segments,
				})
				return msg, nil
			}
			if err == nil {
				err = fmt.Errorf("empty provider result")
			}
			lastErr = err
			msg.Attempts = append(msg.Attempts, store.DeliveryAttempt{
				AttemptedAt: e.clock(), Channel: ch, Provider: p.Name(),
				Status: "failed", Error: err.Error(), LatencyMs: elapsed,
			})
		}
	}

	msg.Status = store.StatusFailed
	msg.UpdatedAt = e.clock()
	if lastErr != nil {
		msg.FailureReason = lastErr.Error()
	}
	_ = e.store.SaveMessage(ctx, msg)
	e.logAudit(ctx, msg.TenantID, actorID, "message.failed", msg.ID, "failed", map[string]any{"reason": msg.FailureReason})
	return msg, fmt.Errorf("all delivery attempts failed: %w", lastErr)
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

// ProcessScheduled dispatches due StatusScheduled messages whose ScheduledFor <= now.
func (e *Engine) ProcessScheduled(ctx context.Context, tenantID string, now time.Time) (int, error) {
	ctx = safeContext(ctx)
	list, err := e.store.ListMessages(ctx, store.Filter{TenantID: tenantID, Status: store.StatusScheduled})
	if err != nil {
		return 0, err
	}
	dispatched := 0
	for _, m := range list {
		if m.ScheduledFor != nil && !m.ScheduledFor.After(now) {
			if _, err := e.dispatchWithFallback(ctx, m, "scheduler"); err == nil {
				dispatched++
			}
		}
	}
	return dispatched, nil
}

// IngestDeliveryReport processes provider DLRs and inbound replies (including Kenyan STOP/TOKA opt-outs).
func (e *Engine) IngestDeliveryReport(ctx context.Context, tenantID string, rep *provider.DeliveryReport) (*store.Message, *store.OptOutRecord, error) {
	ctx = safeContext(ctx)
	if rep == nil {
		return nil, nil, fmt.Errorf("nil delivery report")
	}
	ev := &store.WebhookEvent{
		ID: randID("wh"), TenantID: tenantID, Provider: rep.Provider,
		EventType: string(rep.Status), ExternalID: rep.ProviderMessageID,
		Recipient: rep.Recipient, Payload: rep.Raw, ReceivedAt: e.clock(),
	}
	_ = e.store.SaveWebhookEvent(ctx, ev)

	var optOut *store.OptOutRecord
	if isStop, kw := compliance.IsStopKeyword(rep.InboundText); isStop && rep.Recipient != "" {
		rec, err := e.guard.RecordOptOut(ctx, tenantID, rep.Recipient, "all", kw, "inbound "+kw+" keyword")
		if err == nil {
			optOut = rec
		}
	}

	if rep.ProviderMessageID == "" {
		return nil, optOut, nil
	}
	msg, err := e.store.GetMessageByProviderID(ctx, rep.ProviderMessageID)
	if err != nil || msg == nil {
		return nil, optOut, nil
	}
	// A provider message ID must never let one tenant mutate another tenant's
	// message through a webhook.
	if msg.TenantID != tenantID {
		return nil, optOut, fmt.Errorf("delivery report rejected: provider message ID belongs to another tenant")
	}
	if rep.Status != "" {
		msg.Status = rep.Status
		now := e.clock()
		msg.UpdatedAt = now
		if rep.Status == store.StatusDelivered {
			msg.DeliveredAt = &now
		}
		if rep.FailureReason != "" {
			msg.FailureReason = rep.FailureReason
		}
		_ = e.store.SaveMessage(ctx, msg)
		e.logAudit(ctx, msg.TenantID, "webhook:"+rep.Provider, "message.dlr."+string(rep.Status), msg.ID, "ok", nil)
	}
	return msg, optOut, nil
}

func (e *Engine) logAudit(ctx context.Context, tenantID, actor, action, resID, outcome string, details map[string]any) {
	if e.audit == nil {
		return
	}
	if actor == "" {
		actor = "system"
	}
	_, _ = e.audit.Record(ctx, audit.Event{
		TenantID: tenantID, ActorID: actor, Action: action,
		ResourceType: "message", ResourceID: resID, Outcome: outcome, Details: details,
	})
}

func randID(prefix string) string { return id.New(prefix) }
