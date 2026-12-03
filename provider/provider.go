// Package provider defines pluggable Kenyan telecom and messaging transports
// (Africa's Talking SMS, Safaricom Bulk SMS, Meta WhatsApp Cloud API, SMTP/HTTP Email, FCM Push, and Mock).
package provider

import (
	"context"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
)

// DispatchRequest carries normalized message payload passed to a Provider.
type DispatchRequest struct {
	TenantID     string
	MessageID    string
	Channel      store.Channel
	Recipient    string
	Subject      string
	Body         string
	TemplateCode string
	Locale       string
	Metadata     map[string]any
}

// DispatchResult reports provider acknowledgement details.
type DispatchResult struct {
	Provider          string `json:"provider"`
	ProviderMessageID string `json:"provider_message_id"`
	Status            string `json:"status"` // sent, queued
	Cost              string `json:"cost,omitempty"`
}

// DeliveryReport represents a normalized inbound DLR or reply event from a provider webhook.
type DeliveryReport struct {
	Provider          string
	ProviderMessageID string
	Status            store.MessageStatus
	Recipient         string
	InboundText       string
	FailureReason     string
	OccurredAt        time.Time
	Raw               map[string]any
}

// Provider sends notifications over a specific Channel.
type Provider interface {
	Name() string
	Channel() store.Channel
	Send(ctx context.Context, req DispatchRequest) (*DispatchResult, error)
}
