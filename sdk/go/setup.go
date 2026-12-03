package sdk

// One-line setup is mirrored here for callers that depend on sdk/go instead of
// the root import path. Both facades share the same implementation.

import (
	"context"

	kn "github.com/villefridus-ii-gitau/kenya-notify"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
)

type (
	WhatsAppSetup = kn.WhatsAppSetup
	ProviderSetup = kn.ProviderSetup
	SetupConfig   = kn.SetupConfig
	SetupError    = kn.SetupError
	QuickConfig   = kn.QuickConfig
)

// NewSetup builds a client from Meta credentials + chosen SMS/email providers.
func NewSetup(cfg SetupConfig, opts ...Option) (*Client, error) { return kn.NewSetup(cfg, opts...) }

// NewSetupContext validates and initializes live transports using ctx for setup.
func NewSetupContext(ctx context.Context, cfg SetupConfig, opts ...Option) (*Client, error) {
	return kn.NewSetupContext(ctx, cfg, opts...)
}

// QuickStart wires WhatsApp + chosen SMS/email transports in one call.
func QuickStart(cfg QuickConfig, opts ...Option) (*Client, error) { return kn.QuickStart(cfg, opts...) }

// QuickStartContext wires the configured transports using ctx for setup.
func QuickStartContext(ctx context.Context, cfg QuickConfig, opts ...Option) (*Client, error) {
	return kn.QuickStartContext(ctx, cfg, opts...)
}

// AvailableProviders lists every selectable provider and its credentials.
func AvailableProviders() []provider.CatalogEntry { return kn.AvailableProviders() }

// ResolveWhatsAppPhoneNumberID discovers the WABA number ID from a Meta token.
func ResolveWhatsAppPhoneNumberID(ctx context.Context, token, baseURL string) (string, error) {
	return kn.ResolveWhatsAppPhoneNumberID(ctx, token, baseURL)
}

// IsRetryable reports whether a provider failure is likely temporary.
func IsRetryable(err error) bool { return kn.IsRetryable(err) }

// ErrorCodeOf returns a short label such as "authentication_failed".
func ErrorCodeOf(err error) string { return kn.ErrorCodeOf(err) }
