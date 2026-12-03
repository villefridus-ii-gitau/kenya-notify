package sdk

// This file mirrors the top-level import-and-use API for callers that already
// depend on the sdk/go path. Both facades share the same implementation.

import (
	"context"
	stdsql "database/sql"
	"net/http"
	"time"

	kn "github.com/villefridus-ii-gitau/kenya-notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

type (
	Phone          = kn.Phone
	Client         = kn.Client
	SendOptions    = kn.SendOptions
	Option         = kn.Option
	Message        = kn.Message
	MessageStatus  = kn.MessageStatus
	WebhookSecrets = kn.WebhookSecrets
)

const (
	StatusQueued    = kn.StatusQueued
	StatusScheduled = kn.StatusScheduled
	StatusSending   = kn.StatusSending
	StatusSent      = kn.StatusSent
	StatusDelivered = kn.StatusDelivered
	StatusRead      = kn.StatusRead
	StatusFailed    = kn.StatusFailed
	StatusBlocked   = kn.StatusBlocked
)

var (
	ErrInvalidRequest      = kn.ErrInvalidRequest
	ErrIdempotencyConflict = kn.ErrIdempotencyConflict
	ErrPersistence         = kn.ErrPersistence
	ErrReceiptPending      = kn.ErrReceiptPending
)

// Normalize parses a Kenyan phone number into E.164/MSISDN/carrier form.
func Normalize(raw string) (Phone, error) { return kn.Normalize(raw) }

// NormalizeE164 returns the +254... form of a Kenyan number.
func NormalizeE164(raw string) (string, error) { return kn.NormalizeE164(raw) }

// Mask redacts the middle digits of a Kenyan phone number.
func Mask(raw string) string { return kn.Mask(raw) }

// Carrier classifies a number by Kenyan mobile network operator.
func Carrier(raw string) string { return kn.Carrier(raw) }

// Redact masks inline PII in a string.
func Redact(s string) string { return kn.Redact(s) }

// IsStop checks English/Swahili opt-out keywords.
func IsStop(text string) (bool, string) { return kn.IsStop(text) }

// InQuietHours reports whether t is outside the 07:00–19:00 EAT marketing window.
func InQuietHours(t time.Time) bool { return kn.InQuietHours(t) }

// NextWindow returns the next permissible 07:00 EAT send window.
func NextWindow(t time.Time) time.Time { return kn.NextWindow(t) }

// SMSSegments computes GSM-7/UCS-2 segments and estimated KES cost.
func SMSSegments(text string) (int, string, float64) { return kn.SMSSegments(text) }

// NewClient constructs a configured client; New() uses in-memory sandbox mode.
func NewClient(opts ...Option) (*Client, error) { return kn.New(opts...) }

// NewClientContext constructs a client using ctx for setup.
func NewClientContext(ctx context.Context, opts ...Option) (*Client, error) {
	return kn.NewContext(ctx, opts...)
}

// Send sends a plain-text SMS with the process-wide in-memory client.
func Send(ctx context.Context, to, body string) (*kn.Message, error) { return kn.Send(ctx, to, body) }

// SendMessage sends using full options with the process-wide in-memory client.
func SendMessage(ctx context.Context, o SendOptions) (*kn.Message, error) {
	return kn.SendMessage(ctx, o)
}

// WithSQL, WithSharedDB and other options are re-exported for convenience.
var (
	WithSQL                   = kn.WithSQL
	WithSharedDB              = func(db *stdsql.DB) Option { return kn.WithSharedDB(db) }
	WithStore                 = func(st store.Store) Option { return kn.WithStore(st) }
	WithProvider              = func(p provider.Provider) Option { return kn.WithProvider(p) }
	WithProviders             = func(ps ...provider.Provider) Option { return kn.WithProviders(ps...) }
	WithRateLimit             = kn.WithRateLimit
	WithClock                 = kn.WithClock
	WithTemplates             = kn.WithTemplates
	WithTablePrefix           = kn.WithTablePrefix
	WithSchema                = kn.WithSchema
	WithAuditDB               = kn.WithAuditDB
	WithWebhookSecrets        = kn.WithWebhookSecrets
	WithHTTPBearerToken       = kn.WithHTTPBearerToken
	WithTrustedHTTPMiddleware = kn.WithTrustedHTTPMiddleware
	WithoutAutoMigrate        = kn.WithoutAutoMigrate
	WithMaxBodyBytes          = kn.WithMaxBodyBytes
)

// Handler returns the HTTP API handler of the process-wide default client.
func Handler() (http.Handler, error) { return kn.Handler() }
