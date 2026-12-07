// Package compliance enforces Kenya Data Protection Act 2019 §37 opt-out rules,
// promotional quiet hours (19:00–07:00 EAT),
// Swahili/English STOP keyword detection, and per-recipient hourly rate limits.
package compliance

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/villefridus-ii-gitau/kenya-notify/audit"
	"github.com/villefridus-ii-gitau/kenya-notify/internal/id"
	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

var (
	ErrRecipientOptedOut = errors.New("recipient opted out under Kenya DPA §37")
	ErrQuietHoursBlocked = errors.New("promotional marketing message blocked during quiet hours (19:00–07:00 EAT)")
	ErrRateLimitExceeded = errors.New("recipient hourly notification rate limit exceeded")
)

// EastAfricaTime returns the fixed EAT (UTC+3) location.
var EastAfricaTime = time.FixedZone("EAT", 3*3600)

// Guard evaluates Kenya DPA/CA messaging compliance rules.
type Guard struct {
	store            store.Store
	audit            *audit.Logger
	rateLimitPerHour int
}

// NewGuard creates a compliance guard backed by st and aud.
func NewGuard(st store.Store, aud *audit.Logger, rateLimitPerHour int) *Guard {
	return &Guard{store: st, audit: aud, rateLimitPerHour: rateLimitPerHour}
}

// IsStopKeyword returns true if incoming SMS/WhatsApp reply text is an English or Swahili opt-out command.
func IsStopKeyword(text string) (bool, string) {
	first := strings.ToUpper(strings.TrimSpace(text))
	if fields := strings.Fields(first); len(fields) > 0 {
		first = fields[0]
	}
	// Real inbound SMS often arrives as "STOP.", "TOKA!" or "STOP🛑":
	// trim any leading/trailing non-letters, not just ASCII punctuation.
	first = strings.TrimFunc(first, func(r rune) bool { return !unicode.IsLetter(r) })
	switch first {
	case "STOP", "UNSUBSCRIBE", "CANCEL", "END", "QUIT", "TOKA", "SIMAMA", "ACHA", "JIONDOE":
		return true, first
	default:
		return false, ""
	}
}

const marketingWindowEnd = 19

// IsQuietHoursEAT reports whether t is outside the 07:00–19:00 EAT marketing window.
func IsQuietHoursEAT(t time.Time) bool {
	eat := t.In(EastAfricaTime)
	h := eat.Hour()
	return h >= marketingWindowEnd || h < 7
}

// NextPermissibleWindowEAT returns the next 07:00 EAT timestamp if t is inside quiet hours, or t itself.
func NextPermissibleWindowEAT(t time.Time) time.Time {
	eat := t.In(EastAfricaTime)
	if !IsQuietHoursEAT(eat) {
		return t
	}
	year, month, day := eat.Date()
	if eat.Hour() >= marketingWindowEnd {
		nextDay := eat.Add(24 * time.Hour)
		year, month, day = nextDay.Date()
	}
	return time.Date(year, month, day, 7, 0, 0, 0, EastAfricaTime)
}

func (g *Guard) ready() error {
	if g == nil || g.store == nil {
		return fmt.Errorf("compliance guard is not configured (nil store)")
	}
	return nil
}

var optOutChannels = []string{"all", "sms", "whatsapp", "email", "push"}

// normalizeOptOutChannel validates an opt-out channel spelling. An empty
// channel resolves to "all", except when emptyMeansAll is false (revocation,
// where empty keeps its "match every channel" meaning).
func normalizeOptOutChannel(channel string, emptyMeansAll bool) (string, error) {
	ch := strings.ToLower(strings.TrimSpace(channel))
	if ch == "" {
		if emptyMeansAll {
			return "all", nil
		}
		return "", nil
	}
	if ch == "all" || store.Channel(ch).Valid() {
		return ch, nil
	}
	if hint := provider.SuggestNearest(ch, optOutChannels); hint != "" {
		return "", fmt.Errorf("unknown opt-out channel %q; did you mean %q? (valid: %s)", channel, hint, strings.Join(optOutChannels, ", "))
	}
	return "", fmt.Errorf("unknown opt-out channel %q (valid: %s)", channel, strings.Join(optOutChannels, ", "))
}

func validateOptOutRecipient(recipient string) error {
	if strings.ContainsFunc(recipient, unicode.IsControl) {
		return fmt.Errorf("recipient must not contain control characters")
	}
	if len(recipient) > 512 {
		return fmt.Errorf("recipient is too long (max 512 bytes)")
	}
	return nil
}

// RecordOptOut stores an active DPA §37 opt-out record.
func (g *Guard) RecordOptOut(ctx context.Context, tenantID, recipient, channel, keyword, reason string) (*store.OptOutRecord, error) {
	if err := g.ready(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(recipient) == "" {
		return nil, fmt.Errorf("tenant_id and recipient are required")
	}
	if err := validateOptOutRecipient(recipient); err != nil {
		return nil, err
	}
	normalized, err := normalizeOptOutChannel(channel, true)
	if err != nil {
		return nil, err
	}
	channel = normalized
	rec := &store.OptOutRecord{
		ID:        id.New("opt"),
		TenantID:  tenantID,
		Recipient: phone.RecipientForms(recipient)[0],
		Channel:   channel,
		Keyword:   keyword,
		Reason:    reason,
		Active:    true,
		CreatedAt: time.Now().UTC(),
	}
	if err := g.store.SaveOptOut(ctx, rec); err != nil {
		return nil, err
	}
	if g.audit != nil {
		_, _ = g.audit.Record(ctx, audit.Event{
			TenantID: tenantID, ActorID: "recipient", Action: "optout.recorded",
			ResourceType: "optout", ResourceID: rec.ID,
			Details: map[string]any{"channel": rec.Channel, "keyword": keyword},
		})
	}
	return rec, nil
}

// RemoveOptOut revokes active opt-out records matching recipient & channel.
func (g *Guard) RemoveOptOut(ctx context.Context, tenantID, recipient, channel string) error {
	if err := g.ready(); err != nil {
		return err
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(recipient) == "" {
		return fmt.Errorf("tenant_id and recipient are required")
	}
	if err := validateOptOutRecipient(recipient); err != nil {
		return err
	}
	normalized, err := normalizeOptOutChannel(channel, false)
	if err != nil {
		return err
	}
	channel = normalized
	list, err := g.store.ListOptOuts(ctx, tenantID, phone.RecipientForms(recipient)[0])
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, r := range list {
		if r.Active && (channel == "" || channel == "all" || r.Channel == channel) {
			r.Active = false
			r.RevokedAt = &now
			if err := g.store.SaveOptOut(ctx, r); err != nil {
				return err
			}
		}
	}
	return nil
}

// IsOptedOut checks whether recipient has opted out for channel or all.
func (g *Guard) IsOptedOut(ctx context.Context, tenantID, recipient, channel string) (bool, *store.OptOutRecord, error) {
	if err := g.ready(); err != nil {
		return false, nil, err
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(recipient) == "" {
		return false, nil, fmt.Errorf("tenant_id and recipient are required")
	}
	if err := validateOptOutRecipient(recipient); err != nil {
		return false, nil, err
	}
	normalized, err := normalizeOptOutChannel(channel, true)
	if err != nil {
		return false, nil, err
	}
	channel = normalized
	recipient = phone.RecipientForms(recipient)[0]
	rec, err := g.store.GetActiveOptOut(ctx, tenantID, recipient, channel)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return false, nil, nil
		}
		return false, nil, err
	}
	return true, rec, nil
}

// CheckSend validates DPA §37 opt-out, CA promotional quiet hours, and rate limits.
// Returns (deferUntil, nil) when a marketing message falls in quiet hours and deferQuiet is true.
func (g *Guard) CheckSend(ctx context.Context, tenantID, recipient string, ch store.Channel, cat store.Category, now time.Time, deferQuiet bool) (*time.Time, error) {
	return g.checkSend(ctx, tenantID, recipient, ch, cat, now, deferQuiet, "")
}

// CheckDispatch rechecks a persisted message without counting it against its own rate limit.
func (g *Guard) CheckDispatch(ctx context.Context, m *store.Message, recipient string, ch store.Channel, now time.Time, deferQuiet bool) (*time.Time, error) {
	if m == nil {
		return nil, fmt.Errorf("message is required")
	}
	return g.checkSend(ctx, m.TenantID, recipient, ch, m.Category, now, deferQuiet, m.ID)
}

func (g *Guard) checkSend(ctx context.Context, tenantID, recipient string, ch store.Channel, cat store.Category, now time.Time, deferQuiet bool, excludeID string) (*time.Time, error) {
	if cat == "" {
		cat = store.CategoryTransactional
	}
	// Emergency and critical transactional alerts bypass promotional opt-outs unless globally blocked on channel "all".
	opted, rec, err := g.IsOptedOut(ctx, tenantID, recipient, string(ch))
	if err != nil {
		return nil, err
	}
	if opted {
		if cat == store.CategoryMarketing || cat == store.CategoryService {
			return nil, fmt.Errorf("%w (id=%s channel=%s)", ErrRecipientOptedOut, rec.ID, rec.Channel)
		}
		if cat == store.CategoryTransactional && rec.Channel == "all" {
			// Emergency alerts still transmit; regular transactional notices respect global "all" channel stop.
			return nil, fmt.Errorf("%w (global all-channel block id=%s)", ErrRecipientOptedOut, rec.ID)
		}
	}

	if cat == store.CategoryMarketing && IsQuietHoursEAT(now) {
		if !deferQuiet {
			return nil, ErrQuietHoursBlocked
		}
		next := NextPermissibleWindowEAT(now).UTC()
		return &next, nil
	}

	if g.rateLimitPerHour > 0 && cat != store.CategoryEmergency {
		since := now.Add(-1 * time.Hour)
		recent, err := g.store.ListMessages(ctx, store.Filter{
			TenantID: tenantID, Recipient: recipient, Since: &since, ExcludeID: excludeID,
			Limit: g.rateLimitPerHour,
		})
		// Fail closed: if the store is unavailable we must not silently
		// bypass the hourly cap.
		if err != nil {
			return nil, fmt.Errorf("rate limit check unavailable: %w", err)
		}
		if len(recent) >= g.rateLimitPerHour {
			return nil, fmt.Errorf("%w (%d/%d in past hour)", ErrRateLimitExceeded, len(recent), g.rateLimitPerHour)
		}
	}
	return nil, nil
}
