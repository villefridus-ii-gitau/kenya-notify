// Package nosql provides an adapter-friendly document Store (plus thread-safe MemoryStore).
// Secondary index collections keep idempotency, provider-ID, opt-out and audit-head
// lookups O(1) for any CollectionStore implementation, not just the in-memory one.
package nosql

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"

	"github.com/kenya-notify/kenya-notify/store"
)

// CollectionStore is a minimal document interface for MongoDB, Redis, or DynamoDB adapters.
type CollectionStore interface {
	Put(ctx context.Context, collection, id string, doc []byte) error
	Get(ctx context.Context, collection, id string) ([]byte, error)
	List(ctx context.Context, collection string) ([][]byte, error)
	Close() error
	Name() string
}

const (
	colMessages    = "messages"
	colTemplates   = "templates"
	colOptouts     = "optouts"
	colWebhooks    = "webhooks"
	colAudit       = "audit"
	colMsgIndex    = "message_index"     // tenant | "__all__" -> []message key
	colIDemIndex   = "idempotency_index" // tenant::key -> message key
	colProviderIdx = "provider_index"    // provider message ID -> message key
	colOptoutIdx   = "optout_index"      // tenant::recipient -> []optout key
	colOptoutTnt   = "optout_tenants"    // tenant -> []tenant::recipient
	colAuditHead   = "audit_head"        // tenant -> latest audit entry
	allTenants     = "__all__"
)

// Store adapts any CollectionStore into store.Store.
type Store struct {
	col CollectionStore
	mu  sync.RWMutex
}

// New wraps col as a store.Store.
func New(col CollectionStore) *Store { return &Store{col: col} }

// NewMemoryStore constructs an isolated in-memory Store.
func NewMemoryStore() *Store { return New(newMemCol()) }

func (s *Store) Migrate(context.Context) error { return nil }
func (s *Store) Close() error                  { return s.col.Close() }
func (s *Store) DriverInfo() string            { return "nosql:" + s.col.Name() }

// indexList reads a JSON array index. Helpers below require s.mu to be held.
func (s *Store) indexList(ctx context.Context, col, key string) ([]string, error) {
	b, err := s.col.Get(ctx, col, key)
	if err != nil {
		if err == store.ErrNotFound {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) indexAppend(ctx context.Context, col, key, item string) error {
	list, err := s.indexList(ctx, col, key)
	if err != nil {
		return err
	}
	for _, v := range list {
		if v == item {
			return nil
		}
	}
	list = append(list, item)
	b, _ := json.Marshal(list)
	return s.col.Put(ctx, col, key, b)
}

func (s *Store) getMessageKey(ctx context.Context, col, key string) (tenant, id string, ok bool) {
	b, err := s.col.Get(ctx, col, key)
	if err != nil {
		return "", "", false
	}
	var msgKey string
	if json.Unmarshal(b, &msgKey) != nil {
		return "", "", false
	}
	i := strings.Index(msgKey, "::")
	if i <= 0 {
		return "", "", false
	}
	return msgKey[:i], msgKey[i+2:], true
}

func providerRefs(m *store.Message) []string {
	var out []string
	if m.ProviderMessageID != "" {
		out = append(out, m.ProviderMessageID)
	}
	for _, a := range m.Attempts {
		if a.ProviderMessageID != "" {
			out = append(out, a.ProviderMessageID)
		}
	}
	return out
}

func (s *Store) SaveMessage(ctx context.Context, m *store.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(m)
	key := m.TenantID + "::" + m.ID
	if err := s.col.Put(ctx, colMessages, key, b); err != nil {
		return err
	}
	if err := s.indexAppend(ctx, colMsgIndex, m.TenantID, key); err != nil {
		return err
	}
	if err := s.indexAppend(ctx, colMsgIndex, allTenants, key); err != nil {
		return err
	}
	refKey, _ := json.Marshal(key)
	if m.IdempotencyKey != "" {
		if err := s.col.Put(ctx, colIDemIndex, m.TenantID+"::"+m.IdempotencyKey, refKey); err != nil {
			return err
		}
	}
	for _, p := range providerRefs(m) {
		if err := s.col.Put(ctx, colProviderIdx, p, refKey); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) loadMessage(ctx context.Context, tenantID, id string) (*store.Message, error) {
	b, err := s.col.Get(ctx, colMessages, tenantID+"::"+id)
	if err != nil {
		return nil, err
	}
	var m store.Message
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Store) GetMessage(ctx context.Context, tenantID, id string) (*store.Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, err := s.loadMessage(ctx, tenantID, id)
	if err == store.ErrNotFound {
		return nil, store.ErrNotFound
	}
	return m, err
}

// scanMessages is the compatibility path for documents written directly into
// the underlying collection (e.g. by an external adapter).
func (s *Store) scanMessages(ctx context.Context, match func(*store.Message) bool) (*store.Message, error) {
	rows, err := s.col.List(ctx, colMessages)
	if err != nil {
		return nil, err
	}
	for _, b := range rows {
		var m store.Message
		if json.Unmarshal(b, &m) == nil && match(&m) {
			return &m, nil
		}
	}
	return nil, store.ErrNotFound
}

func (s *Store) GetMessageByIdempotencyKey(ctx context.Context, tenantID, key string) (*store.Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if tenantID != "" && key != "" {
		if t, id, ok := s.getMessageKey(ctx, colIDemIndex, tenantID+"::"+key); ok {
			if m, err := s.loadMessage(ctx, t, id); err == nil && m.IdempotencyKey == key {
				return m, nil
			}
		}
	}
	return s.scanMessages(ctx, func(m *store.Message) bool {
		return m.TenantID == tenantID && m.IdempotencyKey == key
	})
}

func (s *Store) GetMessageByProviderID(ctx context.Context, providerMsgID string) (*store.Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if providerMsgID != "" {
		if t, id, ok := s.getMessageKey(ctx, colProviderIdx, providerMsgID); ok {
			if m, err := s.loadMessage(ctx, t, id); err == nil {
				for _, p := range providerRefs(m) {
					if p == providerMsgID {
						return m, nil
					}
				}
			}
		}
	}
	return s.scanMessages(ctx, func(m *store.Message) bool {
		for _, p := range providerRefs(m) {
			if p == providerMsgID {
				return true
			}
		}
		return false
	})
}

func (s *Store) messageKeys(ctx context.Context, tenantID string) ([]string, error) {
	key := tenantID
	if key == "" {
		key = allTenants
	}
	keys, err := s.indexList(ctx, colMsgIndex, key)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		// Legacy / externally-written documents: fall back to a full listing.
		rows, err := s.col.List(ctx, colMessages)
		if err != nil {
			return nil, err
		}
		for _, b := range rows {
			var m store.Message
			if json.Unmarshal(b, &m) == nil {
				keys = append(keys, m.TenantID+"::"+m.ID)
			}
		}
	}
	return keys, nil
}

func (s *Store) ListMessages(ctx context.Context, f store.Filter) ([]*store.Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys, err := s.messageKeys(ctx, f.TenantID)
	if err != nil {
		return nil, err
	}
	out := make([]*store.Message, 0, len(keys))
	for _, k := range keys {
		i := strings.Index(k, "::")
		if i <= 0 {
			continue
		}
		b, err := s.col.Get(ctx, colMessages, k)
		if err != nil {
			continue
		}
		var m store.Message
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if f.TenantID != "" && m.TenantID != f.TenantID {
			continue
		}
		if f.Recipient != "" && m.Recipient != f.Recipient && m.NormalizedPhone != f.Recipient {
			continue
		}
		if f.Channel != "" && m.Channel != f.Channel && m.ActiveChannel != f.Channel {
			continue
		}
		if f.Category != "" && m.Category != f.Category {
			continue
		}
		if f.Status != "" && m.Status != f.Status {
			continue
		}
		if f.Since != nil && m.CreatedAt.Before(*f.Since) {
			continue
		}
		out = append(out, &m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (s *Store) SaveTemplate(ctx context.Context, t *store.Template) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(t)
	return s.col.Put(ctx, colTemplates, t.TenantID+"::"+t.Code, b)
}

func (s *Store) GetTemplate(ctx context.Context, tenantID, code string) (*store.Template, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, err := s.col.Get(ctx, colTemplates, tenantID+"::"+code)
	if err != nil {
		return nil, err
	}
	var t store.Template
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) ListTemplates(ctx context.Context, tenantID string) ([]*store.Template, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, err := s.col.List(ctx, colTemplates)
	if err != nil {
		return nil, err
	}
	out := make([]*store.Template, 0, len(rows))
	for _, b := range rows {
		var t store.Template
		if json.Unmarshal(b, &t) == nil && (tenantID == "" || t.TenantID == tenantID) {
			out = append(out, &t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, nil
}

func (s *Store) SaveOptOut(ctx context.Context, r *store.OptOutRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(r)
	key := r.TenantID + "::" + r.ID
	if err := s.col.Put(ctx, colOptouts, key, b); err != nil {
		return err
	}
	recipientKey := r.TenantID + "::" + r.Recipient
	if err := s.indexAppend(ctx, colOptoutIdx, recipientKey, key); err != nil {
		return err
	}
	if r.TenantID != "" {
		if err := s.indexAppend(ctx, colOptoutTnt, r.TenantID, recipientKey); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) GetActiveOptOut(ctx context.Context, tenantID, recipient, channel string) (*store.OptOutRecord, error) {
	list, err := s.ListOptOuts(ctx, tenantID, recipient)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		if r.Active && (r.Channel == "all" || r.Channel == channel) {
			return r, nil
		}
	}
	return nil, store.ErrNotFound
}

func (s *Store) ListOptOuts(ctx context.Context, tenantID, recipient string) ([]*store.OptOutRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var keys []string
	if tenantID != "" && recipient != "" {
		keys, _ = s.indexList(ctx, colOptoutIdx, tenantID+"::"+recipient)
	} else if tenantID != "" {
		recipients, _ := s.indexList(ctx, colOptoutTnt, tenantID)
		for _, rk := range recipients {
			part, _ := s.indexList(ctx, colOptoutIdx, rk)
			keys = append(keys, part...)
		}
	}
	var out []*store.OptOutRecord
	if len(keys) == 0 {
		rows, err := s.col.List(ctx, colOptouts)
		if err != nil {
			return nil, err
		}
		for _, b := range rows {
			var r store.OptOutRecord
			if json.Unmarshal(b, &r) == nil && (tenantID == "" || r.TenantID == tenantID) && (recipient == "" || r.Recipient == recipient) {
				out = append(out, &r)
			}
		}
		return out, nil
	}
	for _, k := range keys {
		b, err := s.col.Get(ctx, colOptouts, k)
		if err != nil {
			continue
		}
		var r store.OptOutRecord
		if json.Unmarshal(b, &r) == nil {
			out = append(out, &r)
		}
	}
	return out, nil
}

func (s *Store) SaveWebhookEvent(ctx context.Context, ev *store.WebhookEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(ev)
	return s.col.Put(ctx, colWebhooks, ev.TenantID+"::"+ev.ID, b)
}

func (s *Store) AppendAudit(ctx context.Context, entry *store.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(entry)
	if err := s.col.Put(ctx, colAudit, entry.TenantID+"::"+entry.ID, b); err != nil {
		return err
	}
	// O(1) head pointer for the hash chain (no full-log scan per append).
	// Never move the pointer backwards if another writer appended a later entry.
	if headBytes, err := s.col.Get(ctx, colAuditHead, entry.TenantID); err == nil {
		var head store.AuditEntry
		if json.Unmarshal(headBytes, &head) == nil && head.Sequence >= entry.Sequence {
			return nil
		}
	}
	return s.col.Put(ctx, colAuditHead, entry.TenantID, b)
}

func (s *Store) ListAudit(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listAudit(ctx, f)
}

// listAudit requires s.mu to be held by the caller.
func (s *Store) listAudit(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	rows, err := s.col.List(ctx, colAudit)
	if err != nil {
		return nil, err
	}
	out := make([]*store.AuditEntry, 0, len(rows))
	for _, b := range rows {
		var a store.AuditEntry
		if json.Unmarshal(b, &a) == nil && (f.TenantID == "" || a.TenantID == f.TenantID) {
			out = append(out, &a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })
	return out, nil
}

func (s *Store) LastAudit(ctx context.Context, tenantID string) (*store.AuditEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, err := s.col.Get(ctx, colAuditHead, tenantID)
	if err == nil {
		var a store.AuditEntry
		if json.Unmarshal(b, &a) == nil {
			return &a, nil
		}
	}
	// Legacy fallback.
	list, err := s.listAudit(ctx, store.Filter{TenantID: tenantID})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	return list[len(list)-1], nil
}

type memCol struct {
	mu   sync.RWMutex
	cols map[string]map[string][]byte
}

func newMemCol() *memCol       { return &memCol{cols: map[string]map[string][]byte{}} }
func (m *memCol) Name() string { return "memory" }
func (m *memCol) Close() error { return nil }
func (m *memCol) Put(_ context.Context, col, id string, doc []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cols[col] == nil {
		m.cols[col] = map[string][]byte{}
	}
	cp := make([]byte, len(doc))
	copy(cp, doc)
	m.cols[col][id] = cp
	return nil
}
func (m *memCol) Get(_ context.Context, col, id string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cols[col] == nil {
		return nil, store.ErrNotFound
	}
	b, ok := m.cols[col][id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	return cp, nil
}
func (m *memCol) List(_ context.Context, col string) ([][]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.cols[col] == nil {
		return nil, nil
	}
	out := make([][]byte, 0, len(m.cols[col]))
	for _, b := range m.cols[col] {
		cp := make([]byte, len(b))
		copy(cp, b)
		out = append(out, cp)
	}
	return out, nil
}
