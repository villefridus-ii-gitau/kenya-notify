// Package nosql provides an adapter-friendly document Store (plus thread-safe MemoryStore).
package nosql

import (
	"context"
	"encoding/json"
	"sort"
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

func (s *Store) SaveMessage(ctx context.Context, m *store.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(m)
	return s.col.Put(ctx, "messages", m.TenantID+"::"+m.ID, b)
}

func (s *Store) GetMessage(ctx context.Context, tenantID, id string) (*store.Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, err := s.col.Get(ctx, "messages", tenantID+"::"+id)
	if err != nil {
		return nil, err
	}
	var m store.Message
	_ = json.Unmarshal(b, &m)
	return &m, nil
}

func (s *Store) GetMessageByIdempotencyKey(ctx context.Context, tenantID, key string) (*store.Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, err := s.col.List(ctx, "messages")
	if err != nil {
		return nil, err
	}
	for _, b := range rows {
		var m store.Message
		if json.Unmarshal(b, &m) == nil && m.TenantID == tenantID && m.IdempotencyKey == key {
			return &m, nil
		}
	}
	return nil, store.ErrNotFound
}

func (s *Store) GetMessageByProviderID(ctx context.Context, providerMsgID string) (*store.Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, err := s.col.List(ctx, "messages")
	if err != nil {
		return nil, err
	}
	for _, b := range rows {
		var m store.Message
		if json.Unmarshal(b, &m) == nil {
			if m.ProviderMessageID == providerMsgID {
				return &m, nil
			}
			for _, a := range m.Attempts {
				if a.ProviderMessageID == providerMsgID {
					return &m, nil
				}
			}
		}
	}
	return nil, store.ErrNotFound
}

func (s *Store) ListMessages(ctx context.Context, f store.Filter) ([]*store.Message, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, err := s.col.List(ctx, "messages")
	if err != nil {
		return nil, err
	}
	var out []*store.Message
	for _, b := range rows {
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
	return s.col.Put(ctx, "templates", t.TenantID+"::"+t.Code, b)
}

func (s *Store) GetTemplate(ctx context.Context, tenantID, code string) (*store.Template, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, err := s.col.Get(ctx, "templates", tenantID+"::"+code)
	if err != nil {
		return nil, err
	}
	var t store.Template
	_ = json.Unmarshal(b, &t)
	return &t, nil
}

func (s *Store) ListTemplates(ctx context.Context, tenantID string) ([]*store.Template, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, err := s.col.List(ctx, "templates")
	if err != nil {
		return nil, err
	}
	var out []*store.Template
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
	return s.col.Put(ctx, "optouts", r.TenantID+"::"+r.ID, b)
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
	rows, err := s.col.List(ctx, "optouts")
	if err != nil {
		return nil, err
	}
	var out []*store.OptOutRecord
	for _, b := range rows {
		var r store.OptOutRecord
		if json.Unmarshal(b, &r) == nil {
			if (tenantID == "" || r.TenantID == tenantID) && (recipient == "" || r.Recipient == recipient) {
				out = append(out, &r)
			}
		}
	}
	return out, nil
}

func (s *Store) SaveWebhookEvent(ctx context.Context, ev *store.WebhookEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(ev)
	return s.col.Put(ctx, "webhooks", ev.TenantID+"::"+ev.ID, b)
}

func (s *Store) AppendAudit(ctx context.Context, entry *store.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(entry)
	return s.col.Put(ctx, "audit", entry.TenantID+"::"+entry.ID, b)
}

func (s *Store) ListAudit(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, err := s.col.List(ctx, "audit")
	if err != nil {
		return nil, err
	}
	var out []*store.AuditEntry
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
	list, err := s.ListAudit(ctx, store.Filter{TenantID: tenantID})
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

func newMemCol() *memCol { return &memCol{cols: map[string]map[string][]byte{}} }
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
