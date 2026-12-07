// Package audit implements an immutable SHA-256 hash-chained, PII-redacted
// audit log aligned with Kenya DPA 2019 §41 accountability safeguards.
package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/internal/id"
	"github.com/villefridus-ii-gitau/kenya-notify/redaction"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// Event describes an auditable notification action before redaction & hashing.
type Event struct {
	TenantID     string
	ActorID      string
	Action       string
	ResourceType string
	ResourceID   string
	Outcome      string
	Details      map[string]any
}

// ChainVerification summarizes cryptographic verification of a tenant audit log.
type ChainVerification struct {
	TenantID         string `json:"tenant_id"`
	Valid            bool   `json:"valid"`
	EntryCount       int    `json:"entry_count"`
	HeadHash         string `json:"head_hash,omitempty"`
	BrokenAtSequence int64  `json:"broken_at_sequence,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

// Logger appends hash-chained PII-redacted entries to store.Store.
type Logger struct {
	mu    sync.Mutex
	store store.Store
}

// NewLogger constructs a hash-chained audit logger.
func NewLogger(st store.Store) *Logger {
	return &Logger{store: st}
}

func (l *Logger) ready() error {
	if l == nil || l.store == nil {
		return fmt.Errorf("audit logger is not configured (nil store)")
	}
	return nil
}

// Record persists an immutable, PII-redacted, hash-chained AuditEntry.
func (l *Logger) Record(ctx context.Context, ev Event) (*store.AuditEntry, error) {
	if err := l.ready(); err != nil {
		return nil, err
	}
	ev.TenantID = strings.TrimSpace(ev.TenantID)
	ev.Action = strings.TrimSpace(ev.Action)
	if ev.TenantID == "" || ev.Action == "" {
		return nil, fmt.Errorf("audit event tenant_id and action are required")
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	for range 8 {
		entry, err := l.append(ctx, ev)
		if !errors.Is(err, store.ErrAuditConflict) {
			return entry, err
		}
	}
	return nil, store.ErrAuditConflict
}

func (l *Logger) append(ctx context.Context, ev Event) (*store.AuditEntry, error) {
	last, err := l.store.LastAudit(ctx, ev.TenantID)
	if err != nil {
		return nil, err
	}
	var seq int64 = 1
	prevHash := "GENESIS"
	if last != nil {
		seq = last.Sequence + 1
		prevHash = last.EntryHash
	}
	outcome := ev.Outcome
	if outcome == "" {
		outcome = "ok"
	}
	entry := &store.AuditEntry{
		Sequence:        seq,
		ID:              randID("aud"),
		TenantID:        ev.TenantID,
		Timestamp:       time.Now().UTC(),
		ActorID:         redaction.RedactString(ev.ActorID),
		Action:          ev.Action,
		ResourceType:    ev.ResourceType,
		ResourceID:      ev.ResourceID,
		Outcome:         outcome,
		PrevHash:        prevHash,
		RedactedDetails: redaction.RedactMap(ev.Details),
	}
	entry.EntryHash = computeEntryHash(entry)
	if err := l.store.AppendAudit(ctx, entry); err != nil {
		return nil, err
	}
	return entry, nil
}

// List returns audit entries filtered by f.
func (l *Logger) List(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	if err := l.ready(); err != nil {
		return nil, err
	}
	return l.store.ListAudit(ctx, f)
}

// VerifyChain replays and checks every SHA-256 link in tenantID's audit log.
func (l *Logger) VerifyChain(ctx context.Context, tenantID string) (*ChainVerification, error) {
	if err := l.ready(); err != nil {
		return nil, err
	}
	tenantID = strings.TrimSpace(tenantID)
	entries, err := l.store.ListAudit(ctx, store.Filter{TenantID: tenantID})
	if err != nil {
		return nil, err
	}
	res := &ChainVerification{TenantID: tenantID, Valid: true, EntryCount: len(entries)}
	if len(entries) == 0 {
		return res, nil
	}
	expectedPrev := "GENESIS"
	for i, e := range entries {
		if e == nil {
			res.Valid = false
			res.BrokenAtSequence = int64(i + 1)
			res.Reason = fmt.Sprintf("missing audit entry at position %d", i+1)
			return res, nil
		}
		wantSeq := int64(i + 1)
		if e.Sequence != wantSeq {
			res.Valid = false
			res.BrokenAtSequence = e.Sequence
			res.Reason = fmt.Sprintf("expected sequence %d, got %d", wantSeq, e.Sequence)
			return res, nil
		}
		if e.PrevHash != expectedPrev {
			res.Valid = false
			res.BrokenAtSequence = e.Sequence
			res.Reason = fmt.Sprintf("prev_hash mismatch at seq %d", e.Sequence)
			return res, nil
		}
		if computeEntryHash(e) != e.EntryHash {
			res.Valid = false
			res.BrokenAtSequence = e.Sequence
			res.Reason = fmt.Sprintf("entry_hash tamper detected at seq %d", e.Sequence)
			return res, nil
		}
		expectedPrev = e.EntryHash
		res.HeadHash = e.EntryHash
	}
	return res, nil
}

func computeEntryHash(e *store.AuditEntry) string {
	canon, _ := json.Marshal(struct {
		Sequence        int64          `json:"sequence"`
		ID              string         `json:"id"`
		TenantID        string         `json:"tenant_id"`
		Timestamp       string         `json:"timestamp"`
		ActorID         string         `json:"actor_id"`
		Action          string         `json:"action"`
		ResourceType    string         `json:"resource_type"`
		ResourceID      string         `json:"resource_id"`
		Outcome         string         `json:"outcome"`
		PrevHash        string         `json:"prev_hash"`
		RedactedDetails map[string]any `json:"redacted_details,omitempty"`
	}{
		Sequence:        e.Sequence,
		ID:              e.ID,
		TenantID:        e.TenantID,
		Timestamp:       e.Timestamp.UTC().Format(time.RFC3339Nano),
		ActorID:         e.ActorID,
		Action:          e.Action,
		ResourceType:    e.ResourceType,
		ResourceID:      e.ResourceID,
		Outcome:         e.Outcome,
		PrevHash:        e.PrevHash,
		RedactedDetails: e.RedactedDetails,
	})
	sum := sha256.Sum256(canon)
	return hex.EncodeToString(sum[:])
}

func randID(prefix string) string { return id.New(prefix) }
