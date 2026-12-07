// Package nosql provides an adapter-friendly document Store (plus thread-safe MemoryStore).
// Secondary index collections keep idempotency, provider-ID, opt-out and audit-head
// lookups O(1) for any CollectionStore implementation, not just the in-memory one.
package nosql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"

	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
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
	colIDemScope   = "idempotency_scope" // length-prefixed tenant + key -> message key
	colProviderIdx = "provider_index"    // provider message ID -> message key
	colProviderKey = "provider_scope"    // tenant + provider + receipt ID -> message key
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

func (s *Store) ready() error {
	if s == nil || s.col == nil {
		return fmt.Errorf("nosql store is not configured (nil collection store)")
	}
	return nil
}

func checkFilter(f store.Filter) error {
	if f.Limit < 0 || f.Offset < 0 {
		return fmt.Errorf("limit and offset must not be negative (got limit=%d offset=%d)", f.Limit, f.Offset)
	}
	return nil
}

func (s *Store) Migrate(context.Context) error { return s.ready() }

func (s *Store) Close() error {
	if s == nil || s.col == nil {
		return nil
	}
	return s.col.Close()
}

func (s *Store) DriverInfo() string {
	if s == nil || s.col == nil {
		return "nosql:<nil>"
	}
	return "nosql:" + s.col.Name()
}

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

func (s *Store) getMessageKey(ctx context.Context, col, key string) (string, error) {
	b, err := s.col.Get(ctx, col, key)
	if err != nil {
		return "", err
	}
	var msgKey string
	err = json.Unmarshal(b, &msgKey)
	return msgKey, err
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
	if err := s.ready(); err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("message is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveMessage(ctx, m)
}

// InsertMessage reserves a message ID within this Store instance.
func (s *Store) InsertMessage(ctx context.Context, m *store.Message) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	if m == nil {
		return false, fmt.Errorf("message is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.loadMessage(ctx, m.TenantID, m.ID)
	switch {
	case err == nil:
		return false, nil
	case !errors.Is(err, store.ErrNotFound):
		return false, err
	}
	err = s.saveMessage(ctx, m)
	return err == nil, err
}

// UpdateMessageIfCurrent changes a message when its status and schedule still match.
func (s *Store) UpdateMessageIfCurrent(ctx context.Context, before, after *store.Message) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	if before == nil || after == nil {
		return false, fmt.Errorf("before and after messages are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if before.ID != after.ID || before.TenantID != after.TenantID {
		return false, errors.New("message identity changed during update")
	}
	m, err := s.loadMessage(ctx, before.TenantID, before.ID)
	if err != nil {
		return false, err
	}
	if m.Status != before.Status || (m.ScheduledFor == nil) != (before.ScheduledFor == nil) ||
		(m.ScheduledFor != nil && !m.ScheduledFor.Equal(*before.ScheduledFor)) {
		return false, nil
	}
	err = s.saveMessage(ctx, after)
	return err == nil, err
}

func (s *Store) saveMessage(ctx context.Context, m *store.Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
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
		if err := s.col.Put(ctx, colIDemScope, scopedKey(m.TenantID, m.IdempotencyKey), refKey); err != nil {
			return err
		}
	}
	for _, p := range providerRefs(m) {
		if err := s.col.Put(ctx, colProviderIdx, p, refKey); err != nil {
			return err
		}
	}
	if m.ProviderMessageID != "" {
		if err := s.col.Put(ctx, colProviderKey, providerKey(m.TenantID, m.Provider, m.ProviderMessageID), refKey); err != nil {
			return err
		}
	}
	return nil
}

func providerKey(tenantID, provider, id string) string {
	return scopedKey(tenantID, scopedKey(provider, id))
}

func scopedKey(scope, value string) string {
	return strconv.Itoa(len(scope)) + ":" + scope + value
}

func (s *Store) loadMessage(ctx context.Context, tenantID, id string) (*store.Message, error) {
	m, err := s.loadMessageKey(ctx, tenantID+"::"+id)
	if err != nil {
		return nil, err
	}
	if m.TenantID != tenantID || m.ID != id {
		return nil, store.ErrNotFound
	}
	return m, nil
}

func (s *Store) loadMessageKey(ctx context.Context, key string) (*store.Message, error) {
	b, err := s.col.Get(ctx, colMessages, key)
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
	if err := s.ready(); err != nil {
		return nil, err
	}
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
	if err := s.ready(); err != nil {
		return nil, err
	}
	if key == "" {
		return nil, store.ErrNotFound
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	match := func(m *store.Message) bool { return m.TenantID == tenantID && m.IdempotencyKey == key }
	m, err := s.findIndexedMessage(ctx, colIDemScope, scopedKey(tenantID, key), match)
	if !errors.Is(err, store.ErrNotFound) {
		return m, err
	}
	if _, inMemory := s.col.(*memCol); inMemory {
		// Every in-memory write maintains this index. Only external adapters
		// can contain older or directly written documents without an index.
		return nil, store.ErrNotFound
	}
	m, err = s.findIndexedMessage(ctx, colIDemIndex, tenantID+"::"+key, match)
	if !errors.Is(err, store.ErrNotFound) {
		return m, err
	}
	return s.scanMessages(ctx, match)
}

func (s *Store) GetMessageByProviderID(ctx context.Context, providerMsgID string) (*store.Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if providerMsgID == "" {
		return nil, store.ErrNotFound
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	match := func(m *store.Message) bool {
		for _, p := range providerRefs(m) {
			if p == providerMsgID {
				return true
			}
		}
		return false
	}
	m, err := s.findIndexedMessage(ctx, colProviderIdx, providerMsgID, match)
	if !errors.Is(err, store.ErrNotFound) {
		return m, err
	}
	return s.scanMessages(ctx, match)
}

func (s *Store) GetProviderMessage(ctx context.Context, tenantID, provider, providerMsgID string) (*store.Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	match := func(m *store.Message) bool {
		return m.TenantID == tenantID && m.Provider == provider && m.ProviderMessageID == providerMsgID
	}
	m, err := s.findIndexedMessage(ctx, colProviderKey, providerKey(tenantID, provider, providerMsgID), match)
	if !errors.Is(err, store.ErrNotFound) {
		return m, err
	}
	return s.findIndexedMessage(ctx, colProviderIdx, providerMsgID, match)
}

func (s *Store) findIndexedMessage(ctx context.Context, index, key string, match func(*store.Message) bool) (*store.Message, error) {
	msgKey, err := s.getMessageKey(ctx, index, key)
	if err != nil {
		return nil, err
	}
	m, err := s.loadMessageKey(ctx, msgKey)
	if err != nil {
		return nil, err
	}
	if !match(m) {
		return nil, store.ErrNotFound
	}
	return m, nil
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
	if err := s.ready(); err != nil {
		return nil, err
	}
	if err := checkFilter(f); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys, err := s.messageKeys(ctx, f.TenantID)
	if err != nil {
		return nil, err
	}
	out := make([]*store.Message, 0, len(keys))
	for _, k := range keys {
		m, err := s.loadMessageKey(ctx, k)
		if err != nil {
			return nil, err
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
		if f.DueBefore != nil && (m.ScheduledFor == nil || m.ScheduledFor.After(*f.DueBefore)) {
			continue
		}
		if f.TenantID != "" && f.ExcludeID != "" && m.ID == f.ExcludeID {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	if f.Limit > 0 {
		out = out[min(max(0, f.Offset), len(out)):]
		out = out[:min(f.Limit, len(out))]
	}
	return out, nil
}

func (s *Store) SaveTemplate(ctx context.Context, t *store.Template) error {
	if err := s.ready(); err != nil {
		return err
	}
	if t == nil {
		return fmt.Errorf("template is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := t.TenantID + "::" + t.Code
	previous, err := s.col.Get(ctx, colTemplates, key)
	switch {
	case err == nil:
		var existing store.Template
		if err := json.Unmarshal(previous, &existing); err != nil {
			return err
		}
		if existing.TenantID != t.TenantID || existing.Code != t.Code {
			return store.ErrTemplateConflict
		}
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return s.col.Put(ctx, colTemplates, key, b)
}

func (s *Store) GetTemplate(ctx context.Context, tenantID, code string) (*store.Template, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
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
	if t.TenantID != tenantID || t.Code != code {
		return nil, store.ErrNotFound
	}
	return &t, nil
}

func (s *Store) ListTemplates(ctx context.Context, tenantID string) ([]*store.Template, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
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
	if err := s.ready(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("opt-out record is nil")
	}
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
	if err := s.ready(); err != nil {
		return nil, err
	}
	list, err := s.ListOptOuts(ctx, tenantID, recipient)
	if err != nil {
		return nil, err
	}
	var specific *store.OptOutRecord
	for _, r := range list {
		if r.Active && r.Channel == "all" {
			return r, nil
		}
		if r.Active && r.Channel == channel {
			specific = r
		}
	}
	if specific != nil {
		return specific, nil
	}
	return nil, store.ErrNotFound
}

func (s *Store) ListOptOuts(ctx context.Context, tenantID, recipient string) ([]*store.OptOutRecord, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var keys, recipientKeys []string
	forms := phone.RecipientForms(recipient)
	if tenantID != "" && recipient != "" {
		for _, form := range forms {
			recipientKeys = append(recipientKeys, tenantID+"::"+form)
		}
	} else if tenantID != "" {
		var err error
		recipientKeys, err = s.indexList(ctx, colOptoutTnt, tenantID)
		if err != nil {
			return nil, err
		}
	}
	for _, key := range recipientKeys {
		part, err := s.indexList(ctx, colOptoutIdx, key)
		if err != nil {
			return nil, err
		}
		keys = append(keys, part...)
	}
	var rows [][]byte
	if len(keys) == 0 {
		var err error
		rows, err = s.col.List(ctx, colOptouts)
		if err != nil {
			return nil, err
		}
	} else {
		for _, k := range keys {
			b, err := s.col.Get(ctx, colOptouts, k)
			if err != nil {
				return nil, err
			}
			rows = append(rows, b)
		}
	}
	var out []*store.OptOutRecord
	for _, b := range rows {
		var r store.OptOutRecord
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, err
		}
		if (tenantID == "" || r.TenantID == tenantID) && (recipient == "" || phone.RecipientForms(r.Recipient)[0] == forms[0]) {
			out = append(out, &r)
		}
	}
	return out, nil
}

func (s *Store) SaveWebhookEvent(ctx context.Context, ev *store.WebhookEvent) error {
	if err := s.ready(); err != nil {
		return err
	}
	if ev == nil {
		return fmt.Errorf("webhook event is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return s.col.Put(ctx, colWebhooks, ev.TenantID+"::"+ev.ID, b)
}

func (s *Store) AppendAudit(ctx context.Context, entry *store.AuditEntry) error {
	if err := s.ready(); err != nil {
		return err
	}
	if entry == nil {
		return fmt.Errorf("audit entry is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	head, err := s.lastAudit(ctx, entry.TenantID)
	if err != nil {
		return err
	}
	if head != nil && entry.Sequence <= head.Sequence {
		return store.ErrAuditConflict
	}
	b, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	if err := s.col.Put(ctx, colAudit, entry.TenantID+"::"+entry.ID, b); err != nil {
		return err
	}
	return s.col.Put(ctx, colAuditHead, entry.TenantID, b)
}

func (s *Store) ListAudit(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if err := checkFilter(f); err != nil {
		return nil, err
	}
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
		if err := json.Unmarshal(b, &a); err != nil {
			return nil, err
		}
		if f.TenantID == "" || a.TenantID == f.TenantID {
			out = append(out, &a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })
	if f.Limit > 0 {
		out = out[min(max(0, f.Offset), len(out)):]
		out = out[:min(f.Limit, len(out))]
	}
	return out, nil
}

func (s *Store) LastAudit(ctx context.Context, tenantID string) (*store.AuditEntry, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastAudit(ctx, tenantID)
}

func (s *Store) lastAudit(ctx context.Context, tenantID string) (*store.AuditEntry, error) {
	b, err := s.col.Get(ctx, colAuditHead, tenantID)
	if err == nil {
		var a store.AuditEntry
		if json.Unmarshal(b, &a) == nil {
			return &a, nil
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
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
