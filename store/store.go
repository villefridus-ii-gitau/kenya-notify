package store

import (
	"context"
	"errors"
	"fmt"
)

// ErrNotFound is returned when a record does not exist.
var ErrNotFound = errors.New("record not found")

// ErrAuditConflict signals that another writer already appended this sequence.
var ErrAuditConflict = errors.New("audit sequence already exists")

// ErrTemplateConflict means a stored template key belongs to another template.
var ErrTemplateConflict = errors.New("template storage key already in use")

// Store defines the persistence contract shared across SQL and NoSQL backends.
// Message records must preserve IdempotencyFingerprint and use tenant-scoped
// identity for primary-key and idempotency lookups.
type Store interface {
	Migrate(ctx context.Context) error
	Close() error
	DriverInfo() string

	SaveMessage(ctx context.Context, msg *Message) error
	GetMessage(ctx context.Context, tenantID, id string) (*Message, error)
	GetMessageByIdempotencyKey(ctx context.Context, tenantID, key string) (*Message, error)
	GetMessageByProviderID(ctx context.Context, providerMsgID string) (*Message, error)
	ListMessages(ctx context.Context, f Filter) ([]*Message, error)

	SaveTemplate(ctx context.Context, tpl *Template) error
	GetTemplate(ctx context.Context, tenantID, code string) (*Template, error)
	ListTemplates(ctx context.Context, tenantID string) ([]*Template, error)

	SaveOptOut(ctx context.Context, rec *OptOutRecord) error
	GetActiveOptOut(ctx context.Context, tenantID, recipient, channel string) (*OptOutRecord, error)
	ListOptOuts(ctx context.Context, tenantID, recipient string) ([]*OptOutRecord, error)

	SaveWebhookEvent(ctx context.Context, ev *WebhookEvent) error

	AppendAudit(ctx context.Context, entry *AuditEntry) error
	ListAudit(ctx context.Context, f Filter) ([]*AuditEntry, error)
	LastAudit(ctx context.Context, tenantID string) (*AuditEntry, error)
}

// MessageStateStore optionally provides atomic delivery state changes.
// InsertMessage returns false if that tenant and message ID already exist.
// UpdateMessageIfCurrent returns false if status or scheduled time changed
// since before was read. The before and after values identify the same message.
type MessageStateStore interface {
	InsertMessage(ctx context.Context, msg *Message) (bool, error)
	UpdateMessageIfCurrent(ctx context.Context, before, after *Message) (bool, error)
}

// ProviderMessageStore optionally provides a tenant- and provider-scoped lookup
// for the successful dispatch referenced by an incoming delivery receipt.
type ProviderMessageStore interface {
	GetProviderMessage(ctx context.Context, tenantID, provider, providerMsgID string) (*Message, error)
}

// SplitStore isolates immutable audit logs into a dedicated secondary database
// while storing operational notification records in Primary.
type SplitStore struct {
	Primary Store
	Audit   Store
}

func (s *SplitStore) ready() error {
	if s == nil || s.Primary == nil {
		return fmt.Errorf("split store is not configured (nil primary store)")
	}
	return nil
}

func (s *SplitStore) Migrate(ctx context.Context) error {
	if err := s.ready(); err != nil {
		return err
	}
	if err := s.Primary.Migrate(ctx); err != nil {
		return err
	}
	if s.Audit != nil && s.Audit != s.Primary {
		return s.Audit.Migrate(ctx)
	}
	return nil
}

func (s *SplitStore) Close() error {
	if s == nil {
		return nil
	}
	var err error
	if s.Primary != nil {
		err = s.Primary.Close()
	}
	if s.Audit != nil && s.Audit != s.Primary {
		if e2 := s.Audit.Close(); e2 != nil && err == nil {
			err = e2
		}
	}
	return err
}

func (s *SplitStore) DriverInfo() string {
	if s == nil || s.Primary == nil {
		return "split(<nil>)"
	}
	if s.Audit == nil || s.Audit == s.Primary {
		return s.Primary.DriverInfo()
	}
	return "split(" + s.Primary.DriverInfo() + "+audit:" + s.Audit.DriverInfo() + ")"
}

func (s *SplitStore) SaveMessage(ctx context.Context, m *Message) error {
	if err := s.ready(); err != nil {
		return err
	}
	return s.Primary.SaveMessage(ctx, m)
}
func (s *SplitStore) GetMessage(ctx context.Context, tenantID, id string) (*Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.Primary.GetMessage(ctx, tenantID, id)
}
func (s *SplitStore) GetMessageByIdempotencyKey(ctx context.Context, tenantID, key string) (*Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.Primary.GetMessageByIdempotencyKey(ctx, tenantID, key)
}
func (s *SplitStore) GetMessageByProviderID(ctx context.Context, providerMsgID string) (*Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.Primary.GetMessageByProviderID(ctx, providerMsgID)
}
func (s *SplitStore) ListMessages(ctx context.Context, f Filter) ([]*Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.Primary.ListMessages(ctx, f)
}
func (s *SplitStore) SaveTemplate(ctx context.Context, t *Template) error {
	if err := s.ready(); err != nil {
		return err
	}
	return s.Primary.SaveTemplate(ctx, t)
}
func (s *SplitStore) GetTemplate(ctx context.Context, tenantID, code string) (*Template, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.Primary.GetTemplate(ctx, tenantID, code)
}
func (s *SplitStore) ListTemplates(ctx context.Context, tenantID string) ([]*Template, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.Primary.ListTemplates(ctx, tenantID)
}
func (s *SplitStore) SaveOptOut(ctx context.Context, r *OptOutRecord) error {
	if err := s.ready(); err != nil {
		return err
	}
	return s.Primary.SaveOptOut(ctx, r)
}
func (s *SplitStore) GetActiveOptOut(ctx context.Context, tenantID, recipient, channel string) (*OptOutRecord, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.Primary.GetActiveOptOut(ctx, tenantID, recipient, channel)
}
func (s *SplitStore) ListOptOuts(ctx context.Context, tenantID, recipient string) ([]*OptOutRecord, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.Primary.ListOptOuts(ctx, tenantID, recipient)
}
func (s *SplitStore) SaveWebhookEvent(ctx context.Context, ev *WebhookEvent) error {
	if err := s.ready(); err != nil {
		return err
	}
	return s.Primary.SaveWebhookEvent(ctx, ev)
}
func (s *SplitStore) AppendAudit(ctx context.Context, entry *AuditEntry) error {
	if err := s.ready(); err != nil {
		return err
	}
	if s.Audit != nil {
		return s.Audit.AppendAudit(ctx, entry)
	}
	return s.Primary.AppendAudit(ctx, entry)
}
func (s *SplitStore) ListAudit(ctx context.Context, f Filter) ([]*AuditEntry, error) {
	if s == nil {
		return nil, fmt.Errorf("split store is not configured (nil primary store)")
	}
	if s.Audit != nil {
		return s.Audit.ListAudit(ctx, f)
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.Primary.ListAudit(ctx, f)
}
func (s *SplitStore) LastAudit(ctx context.Context, tenantID string) (*AuditEntry, error) {
	if s == nil {
		return nil, fmt.Errorf("split store is not configured (nil primary store)")
	}
	if s.Audit != nil {
		return s.Audit.LastAudit(ctx, tenantID)
	}
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.Primary.LastAudit(ctx, tenantID)
}
