// Package store defines database-agnostic notification models, persistence contracts,
// and SplitStore routing for Kenya Notify.
package store

import "time"

// Channel identifies a delivery transport.
type Channel string

const (
	ChannelSMS      Channel = "sms"
	ChannelWhatsApp Channel = "whatsapp"
	ChannelEmail    Channel = "email"
	ChannelPush     Channel = "push"
)

// Valid reports whether ch is a supported delivery channel.
func (ch Channel) Valid() bool {
	switch ch {
	case ChannelSMS, ChannelWhatsApp, ChannelEmail, ChannelPush:
		return true
	default:
		return false
	}
}

// Category controls compliance enforcement (opt-out & CA promotional quiet hours).
type Category string

const (
	CategoryTransactional Category = "transactional"
	CategoryService       Category = "service"
	CategoryMarketing     Category = "marketing"
	CategoryEmergency     Category = "emergency"
)

// Valid reports whether cat is a supported compliance category.
func (cat Category) Valid() bool {
	switch cat {
	case CategoryTransactional, CategoryService, CategoryMarketing, CategoryEmergency:
		return true
	default:
		return false
	}
}

// MessageStatus tracks notification lifecycle.
type MessageStatus string

const (
	StatusQueued    MessageStatus = "queued"
	StatusScheduled MessageStatus = "scheduled"
	StatusSending   MessageStatus = "sending"
	StatusSent      MessageStatus = "sent"
	StatusDelivered MessageStatus = "delivered"
	StatusRead      MessageStatus = "read"
	StatusFailed    MessageStatus = "failed"
	StatusBlocked   MessageStatus = "blocked"
)

// DeliveryAttempt records an individual channel/provider dispatch attempt.
type DeliveryAttempt struct {
	AttemptedAt       time.Time `json:"attempted_at"`
	Channel           Channel   `json:"channel"`
	Provider          string    `json:"provider"`
	ProviderMessageID string    `json:"provider_message_id,omitempty"`
	Status            string    `json:"status"`
	Error             string    `json:"error,omitempty"`
	LatencyMs         int64     `json:"latency_ms"`
}

// Message represents a persisted notification and its fallback delivery trace.
type Message struct {
	ID             string `json:"id"`
	TenantID       string `json:"tenant_id"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	// IdempotencyFingerprint is persistence metadata used to compare retries.
	IdempotencyFingerprint string            `json:"idempotency_fingerprint,omitempty"`
	Recipient              string            `json:"recipient"`
	NormalizedPhone        string            `json:"normalized_phone,omitempty"`
	Carrier                string            `json:"carrier,omitempty"`
	Channel                Channel           `json:"channel"`
	ActiveChannel          Channel           `json:"active_channel"`
	FallbackChannels       []Channel         `json:"fallback_channels,omitempty"`
	Category               Category          `json:"category"`
	Locale                 string            `json:"locale"`
	TemplateCode           string            `json:"template_code,omitempty"`
	Subject                string            `json:"subject,omitempty"`
	Body                   string            `json:"body"`
	Segments               int               `json:"segments,omitempty"`
	EstimatedCostKES       float64           `json:"estimated_cost_kes,omitempty"`
	Status                 MessageStatus     `json:"status"`
	Provider               string            `json:"provider,omitempty"`
	ProviderMessageID      string            `json:"provider_message_id,omitempty"`
	ScheduledFor           *time.Time        `json:"scheduled_for,omitempty"`
	SentAt                 *time.Time        `json:"sent_at,omitempty"`
	DeliveredAt            *time.Time        `json:"delivered_at,omitempty"`
	FailureReason          string            `json:"failure_reason,omitempty"`
	Attempts               []DeliveryAttempt `json:"attempts,omitempty"`
	CreatedAt              time.Time         `json:"created_at"`
	UpdatedAt              time.Time         `json:"updated_at"`
	Metadata               map[string]any    `json:"metadata,omitempty"`
}

// Template stores a multilingual (en/sw) notification template.
type Template struct {
	ID        string            `json:"id"`
	TenantID  string            `json:"tenant_id"`
	Code      string            `json:"code"`
	Category  Category          `json:"category"`
	Subjects  map[string]string `json:"subjects,omitempty"`
	Bodies    map[string]string `json:"bodies"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// OptOutRecord records a DPA §37 consent withdrawal / carrier STOP/TOKA opt-out.
type OptOutRecord struct {
	ID        string     `json:"id"`
	TenantID  string     `json:"tenant_id"`
	Recipient string     `json:"recipient"`
	Channel   string     `json:"channel"` // all, sms, whatsapp, email, push
	Reason    string     `json:"reason,omitempty"`
	Keyword   string     `json:"keyword,omitempty"`
	Active    bool       `json:"active"`
	CreatedAt time.Time  `json:"created_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

// WebhookEvent persists inbound carrier/provider DLR and reply callbacks.
type WebhookEvent struct {
	ID         string         `json:"id"`
	TenantID   string         `json:"tenant_id"`
	Provider   string         `json:"provider"`
	EventType  string         `json:"event_type"`
	ExternalID string         `json:"external_id,omitempty"`
	Recipient  string         `json:"recipient,omitempty"`
	Payload    map[string]any `json:"payload,omitempty"`
	ReceivedAt time.Time      `json:"received_at"`
}

// AuditEntry is a hash-chained, PII-redacted record in the immutable audit log.
type AuditEntry struct {
	Sequence        int64          `json:"sequence"`
	ID              string         `json:"id"`
	TenantID        string         `json:"tenant_id"`
	Timestamp       time.Time      `json:"timestamp"`
	ActorID         string         `json:"actor_id"`
	Action          string         `json:"action"`
	ResourceType    string         `json:"resource_type"`
	ResourceID      string         `json:"resource_id"`
	Outcome         string         `json:"outcome"`
	PrevHash        string         `json:"prev_hash"`
	EntryHash       string         `json:"entry_hash"`
	RedactedDetails map[string]any `json:"redacted_details,omitempty"`
}

// Filter narrows store queries.
type Filter struct {
	TenantID  string
	Recipient string
	Channel   Channel
	Category  Category
	Status    MessageStatus
	Since     *time.Time
	DueBefore *time.Time
	ExcludeID string
	Limit     int
	Offset    int
}
