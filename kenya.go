// Package kenyanotify is the ergonomic, import-and-use facade for the Kenya
// Multi-Channel Notification Engine.
//
// Stateless helpers need no setup at all:
//
//	p, err := kenyanotify.Normalize("0712345678")
//	fmt.Println(p.E164, p.Carrier) // +254712345678 safaricom
//	segments, encoding, cost := kenyanotify.SMSSegments("Habari")
//
// Send a notification with a single call (an isolated in-memory store is used
// by default, so nothing is persisted or shared between processes):
//
//	msg, err := kenyanotify.Send(ctx, "0712345678", "Your code is 123456")
//
// For an application, create a long-lived Client with functional options:
//
//	c, err := kenyanotify.New(
//	    kenyanotify.WithSQL("sqlite", "./notify.db"),
//	    kenyanotify.WithProvider(provider.NewAfricasTalkingSMS(...)),
//	    kenyanotify.WithRateLimit(30),
//	)
//	defer c.Close()
//	msg, err := c.SendText(ctx, "0712345678", "Hello")
//
// The full underlying packages remain available via Client.Hub() for advanced
// use (audit chain, templates, split databases, custom Store providers).
package kenyanotify

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/api"
	"github.com/villefridus-ii-gitau/kenya-notify/audit"
	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
	"github.com/villefridus-ii-gitau/kenya-notify/engine"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/redaction"
	"github.com/villefridus-ii-gitau/kenya-notify/routes"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-notify/store/sql"
	"github.com/villefridus-ii-gitau/kenya-notify/templates"
	"github.com/villefridus-ii-gitau/kenya-notify/verify"
)

// Convenience type aliases so callers rarely need to import subpackages.
type (
	Message            = store.Message
	Template           = store.Template
	OptOutRecord       = store.OptOutRecord
	Channel            = store.Channel
	Category           = store.Category
	MessageStatus      = store.MessageStatus
	Provider           = provider.Provider
	ProviderError      = provider.Error
	ErrorCode          = provider.ErrorCode
	DispatchRequest    = provider.DispatchRequest
	DispatchResult     = provider.DispatchResult
	DeliveryReport     = provider.DeliveryReport
	WebhookSecrets     = notify.WebhookSecrets
	ChainVerification  = audit.ChainVerification
	VerificationReport = verify.VerificationReport
)

const (
	DefaultTenant = "default"

	ChannelSMS      = store.ChannelSMS
	ChannelWhatsApp = store.ChannelWhatsApp
	ChannelEmail    = store.ChannelEmail
	ChannelPush     = store.ChannelPush

	CategoryTransactional = store.CategoryTransactional
	CategoryService       = store.CategoryService
	CategoryMarketing     = store.CategoryMarketing
	CategoryEmergency     = store.CategoryEmergency

	StatusQueued    = store.StatusQueued
	StatusScheduled = store.StatusScheduled
	StatusSending   = store.StatusSending
	StatusSent      = store.StatusSent
	StatusDelivered = store.StatusDelivered
	StatusRead      = store.StatusRead
	StatusFailed    = store.StatusFailed
	StatusBlocked   = store.StatusBlocked
)

var (
	ErrInvalidPhone        = phone.ErrInvalidKenyanPhone
	ErrRecipientOptedOut   = compliance.ErrRecipientOptedOut
	ErrQuietHoursBlocked   = compliance.ErrQuietHoursBlocked
	ErrRateLimitExceeded   = compliance.ErrRateLimitExceeded
	ErrNotFound            = store.ErrNotFound
	ErrInvalidRequest      = engine.ErrInvalidRequest
	ErrIdempotencyConflict = engine.ErrIdempotencyConflict
	ErrPersistence         = engine.ErrPersistence
	ErrReceiptPending      = engine.ErrReceiptPending
)

// Phone is a normalized Kenyan mobile number.
type Phone struct {
	E164    string // +254712345678
	MSISDN  string // 254712345678
	Carrier string // safaricom, airtel, telkom, equitel, faiba or unknown
}

// Normalize converts 0712345678, +254712345678, 254712345678 or 712345678
// into a canonical Phone with carrier classification.
func Normalize(raw string) (Phone, error) {
	e164, msisdn, carrier, err := phone.Normalize(raw)
	if err != nil {
		return Phone{}, err
	}
	return Phone{E164: e164, MSISDN: msisdn, Carrier: carrier}, nil
}

// NormalizeE164 returns only the +254... form of a Kenyan number.
func NormalizeE164(raw string) (string, error) {
	p, err := Normalize(raw)
	return p.E164, err
}

// Carrier returns the Kenyan MNO for raw, or "unknown" when invalid.
func Carrier(raw string) string {
	p, err := Normalize(raw)
	if err != nil {
		return "unknown"
	}
	return p.Carrier
}

// Mask redacts the middle digits of a number for safe logs and UI.
func Mask(raw string) string { return phone.Mask(raw) }

// Redact masks inline PII (phones, emails, KRA PINs, national IDs, tokens).
func Redact(s string) string { return redaction.RedactString(s) }

// IsStop reports whether text is an English or Kiswahili opt-out keyword.
func IsStop(text string) (bool, string) { return compliance.IsStopKeyword(text) }

// InQuietHours reports whether t is outside the 07:00–19:00 EAT marketing window.
func InQuietHours(t time.Time) bool { return compliance.IsQuietHoursEAT(t) }

// NextWindow returns the next 07:00 EAT send window when t is inside quiet hours.
func NextWindow(t time.Time) time.Time { return compliance.NextPermissibleWindowEAT(t) }

// SMSSegments returns the GSM-7/UCS-2 segment count, encoding and estimated KES cost.
func SMSSegments(text string) (int, string, float64) { return templates.CalculateSMSSegments(text) }

// VerifyWhatsAppSignature validates Meta's X-Hub-Signature-256 header (fails closed).
func VerifyWhatsAppSignature(secret string, body []byte, header string) bool {
	return provider.VerifyWhatsAppSignature(secret, body, header)
}

// SignWhatsAppPayload computes an X-Hub-Signature-256 header value.
func SignWhatsAppPayload(secret string, body []byte) string {
	return provider.SignWhatsAppPayload(secret, body)
}

// ResolveWhatsAppPhoneNumberID discovers the WABA phone-number ID from a Meta
// access token, so a caller holding only the key can call QuickStart.
func ResolveWhatsAppPhoneNumberID(ctx context.Context, accessToken, baseURL string) (string, error) {
	return provider.ResolveWhatsAppPhoneNumberID(ctx, accessToken, baseURL)
}

// IsRetryable reports whether err is likely temporary. Verify the provider's
// outcome before repeating a send whose acceptance is uncertain.
func IsRetryable(err error) bool { return provider.IsRetryable(err) }

// ErrorCodeOf returns a short machine-readable label for err, such as
// "authentication_failed" or "rate_limited". Returns "unknown" for plain errors.
func ErrorCodeOf(err error) string { return string(provider.CodeOf(err)) }

// AllRoutes lists the predefined HTTP routes.
func AllRoutes() []routes.RouteSpec { return routes.AllRoutes() }

// SendOptions is the high-level input to Client.Send / SendMessage.
type SendOptions struct {
	Tenant         string
	ActorID        string // Trusted application identity to record in the audit trail
	To             string
	Channel        Channel
	Fallback       []Channel
	Category       Category
	Template       string
	Vars           map[string]any
	Subject        string
	Body           string
	Locale         string
	IdempotencyKey string
	ScheduleAt     *time.Time
	DeferQuiet     bool
	Metadata       map[string]any
}

func (o SendOptions) request() engine.SendRequest {
	tenant := strings.TrimSpace(o.Tenant)
	if tenant == "" {
		tenant = DefaultTenant
	}
	ch := o.Channel
	if ch == "" {
		ch = ChannelSMS
	}
	return engine.SendRequest{
		TenantID: tenant, Recipient: o.To, Channel: ch, FallbackChannels: o.Fallback,
		Category: o.Category, Locale: o.Locale, TemplateCode: o.Template, Vars: o.Vars,
		Subject: o.Subject, Body: o.Body, IdempotencyKey: strings.TrimSpace(o.IdempotencyKey), ActorID: o.ActorID,
		ScheduleAt: o.ScheduleAt, DeferOnQuietHours: o.DeferQuiet, Metadata: o.Metadata,
	}
}

// Option configures Client construction.
type Option func(*config)

type config struct {
	notifyCfg     notify.Config
	skipMigration bool
	err           error
}

// WithSQL uses a dedicated SQL database. Dialect accepts postgres/mysql/sqlite
// (and common aliases such as postgresql, mariadb, sqlite3).
func WithSQL(dialect, dsn string) Option {
	return func(c *config) {
		if strings.TrimSpace(dsn) == "" {
			c.err = errors.Join(c.err, errors.New("notification database DSN is required"))
			return
		}
		c.notifyCfg.Dialect, c.notifyCfg.DSN = sqlstore.Dialect(dialect), dsn
	}
}

// WithSharedDB reuses an application-owned *sql.DB; the dialect is auto-detected
// from the driver and the caller's DB is never closed (TablePrefix defaults to kn_).
func WithSharedDB(db *stdsql.DB) Option {
	return func(c *config) {
		if db == nil {
			c.err = errors.Join(c.err, errors.New("shared database is nil"))
			return
		}
		c.notifyCfg.SharedSQLDB = db
	}
}

// WithStore supplies a custom store. The client closes it after use.
func WithStore(st store.Store) Option {
	return func(c *config) {
		if st == nil {
			c.err = errors.Join(c.err, errors.New("custom store is nil"))
			return
		}
		c.notifyCfg.Store = st
	}
}

// WithProvider registers a transport; multiple calls add providers in priority order.
func WithProvider(p provider.Provider) Option {
	return WithProviders(p)
}

// WithProviders registers several transports at once.
func WithProviders(ps ...provider.Provider) Option {
	return func(c *config) {
		c.notifyCfg.Providers = append(c.notifyCfg.Providers, ps...)
	}
}

// WithRateLimit sets the per-recipient hourly notification cap (0 disables it).
func WithRateLimit(perHour int) Option {
	return func(c *config) {
		if perHour < 0 {
			c.err = errors.Join(c.err, fmt.Errorf("rate limit per hour must not be negative (got %d); use 0 to disable", perHour))
			return
		}
		c.notifyCfg.RateLimitPerHour = perHour
	}
}

// WithClock injects a clock for deterministic scheduling and tests.
func WithClock(fn func() time.Time) Option {
	return func(c *config) { c.notifyCfg.Clock = fn }
}

// WithTemplates seeds the bilingual en/sw starter templates for tenant.
func WithTemplates(tenant ...string) Option {
	return func(c *config) {
		c.notifyCfg.SeedDefaultTemplates = true
		if len(tenant) > 1 {
			c.err = errors.Join(c.err, errors.New("WithTemplates accepts at most one tenant; pass a single tenant ID"))
			return
		}
		if len(tenant) == 1 {
			if tid := strings.TrimSpace(tenant[0]); tid != "" {
				c.notifyCfg.SeedTenantID = tid
			}
		}
	}
}

// WithTablePrefix changes shared-DB table prefix (default "kn_").
func WithTablePrefix(prefix string) Option {
	return func(c *config) { c.notifyCfg.TablePrefix = prefix }
}

// WithSchema selects a PostgreSQL schema for isolation.
func WithSchema(name string) Option {
	return func(c *config) { c.notifyCfg.SchemaName = name }
}

// WithAuditDB stores the tamper-evident audit chain in a separate database.
func WithAuditDB(dialect, dsn string) Option {
	return func(c *config) {
		if strings.TrimSpace(dsn) == "" {
			c.err = errors.Join(c.err, errors.New("audit database DSN is required"))
			return
		}
		c.notifyCfg.AuditDBDialect, c.notifyCfg.AuditDBDSN = sqlstore.Dialect(dialect), dsn
	}
}

// WithWebhookSecrets configures HMAC authentication for inbound webhooks.
func WithWebhookSecrets(s WebhookSecrets) Option {
	return func(c *config) { c.notifyCfg.WebhookSecrets = s }
}

// WithHTTPBearerToken protects the administrative HTTP routes with a shared
// bearer token. Its holder can access every tenant in this hub.
func WithHTTPBearerToken(token string) Option {
	return func(c *config) { c.notifyCfg.HTTPBearerToken = token }
}

// WithTrustedHTTPMiddleware delegates access control to the host's middleware
// when embedding the handler with no built-in bearer token.
func WithTrustedHTTPMiddleware() Option {
	return func(c *config) { c.notifyCfg.TrustHTTPMiddleware = true }
}

// WithoutAutoMigrate skips table creation and migrations when the database
// has already been provisioned.
func WithoutAutoMigrate() Option {
	return func(c *config) { c.skipMigration = true }
}

// WithMaxBodyBytes caps inbound HTTP request bodies (default 1 MiB).
func WithMaxBodyBytes(n int64) Option {
	return func(c *config) {
		if n < 0 {
			c.err = errors.Join(c.err, fmt.Errorf("max body bytes must not be negative (got %d); use 0 for the 1 MiB default", n))
			return
		}
		c.notifyCfg.WebhookMaxBodyBytes = n
	}
}

// Client is a ready-to-use notification client.
type Client struct {
	hub *notify.NotifyHub
}

var (
	validChannels   = []string{string(ChannelSMS), string(ChannelWhatsApp), string(ChannelEmail), string(ChannelPush)}
	validCategories = []string{string(CategoryTransactional), string(CategoryService), string(CategoryMarketing), string(CategoryEmergency)}
)

// safeContext substitutes a usable context for nil, so a caller that passes
// nil never causes a panic deep inside an HTTP transport.
func safeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (c *Client) check() error {
	if c == nil || c.hub == nil {
		return fmt.Errorf("kenyanotify: nil Client (call New(), NewSetup() or Default() first)")
	}
	if c.hub.Closed() {
		return fmt.Errorf("kenyanotify: client is closed (create a new one with New(), NewSetup() or Default())")
	}
	return nil
}

// validateSendOptions catches the mistakes callers make most often — a typoed
// channel/category, a phone number on the email channel, an empty recipient —
// and returns an actionable error before anything is persisted.
func validateSendOptions(o *SendOptions) error {
	if o == nil {
		return fmt.Errorf("kenyanotify: nil SendOptions")
	}
	if o.Channel != "" {
		normalized := Channel(strings.ToLower(strings.TrimSpace(string(o.Channel))))
		if !oneOfChannel(normalized) {
			if hint := provider.SuggestNearest(string(normalized), validChannels); hint != "" {
				return fmt.Errorf("%w: unknown channel %q; did you mean %q? (valid: %s)",
					ErrInvalidRequest, o.Channel, hint, strings.Join(validChannels, ", "))
			}
			return fmt.Errorf("%w: unknown channel %q (valid: %s)", ErrInvalidRequest, o.Channel, strings.Join(validChannels, ", "))
		}
		o.Channel = normalized
	}
	if o.Category != "" {
		cat := Category(strings.ToLower(strings.TrimSpace(string(o.Category))))
		if !oneOf(string(cat), validCategories) {
			hint := provider.SuggestNearest(string(cat), validCategories)
			if hint != "" {
				return fmt.Errorf("%w: unknown category %q; did you mean %q?", ErrInvalidRequest, o.Category, hint)
			}
			return fmt.Errorf("%w: unknown category %q (valid: %s)", ErrInvalidRequest, o.Category, strings.Join(validCategories, ", "))
		}
		o.Category = cat
	}
	for i, ch := range o.Fallback {
		c := Channel(strings.ToLower(strings.TrimSpace(string(ch))))
		if !oneOfChannel(c) {
			if hint := provider.SuggestNearest(string(c), validChannels); hint != "" {
				return fmt.Errorf("%w: unknown fallback channel %q; did you mean %q? (valid: %s)",
					ErrInvalidRequest, ch, hint, strings.Join(validChannels, ", "))
			}
			return fmt.Errorf("%w: unknown fallback channel %q (valid: %s)", ErrInvalidRequest, ch, strings.Join(validChannels, ", "))
		}
		o.Fallback[i] = c
	}
	return nil
}

func oneOfChannel(ch Channel) bool {
	for _, v := range validChannels {
		if string(ch) == v {
			return true
		}
	}
	return false
}

func oneOf(v string, allowed []string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// New constructs a Client. With no options it uses an isolated in-memory store
// and sandbox mock providers, making it safe for demos and tests.
func New(opts ...Option) (*Client, error) {
	return NewContext(context.Background(), opts...)
}

// NewContext constructs a Client with a context for setup. The returned client
// uses the caller's context for each later operation.
func NewContext(ctx context.Context, opts ...Option) (*Client, error) {
	ctx = safeContext(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var c config
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	if c.err != nil {
		return nil, c.err
	}
	c.notifyCfg.AutoMigrate = !c.skipMigration
	hub, err := notify.NewContext(ctx, c.notifyCfg)
	if err != nil {
		return nil, err
	}
	return &Client{hub: hub}, nil
}

// Send dispatches a notification described by o.
func (c *Client) Send(ctx context.Context, o SendOptions) (*Message, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	if err := validateSendOptions(&o); err != nil {
		return nil, err
	}
	return c.hub.Engine.Send(safeContext(ctx), o.request())
}

// SendText sends a plain-text message to to using the default tenant and SMS.
func (c *Client) SendText(ctx context.Context, to, body string) (*Message, error) {
	return c.Send(ctx, SendOptions{To: to, Body: body})
}

// SendTemplate renders a bilingual template for to and sends it.
func (c *Client) SendTemplate(ctx context.Context, to, code string, vars map[string]any) (*Message, error) {
	return c.Send(ctx, SendOptions{To: to, Template: code, Vars: vars})
}

// SendBatch dispatches several notifications, returning messages and counts.
func (c *Client) SendBatch(ctx context.Context, os []SendOptions) ([]*Message, int, int) {
	if err := c.check(); err != nil {
		return nil, 0, len(os)
	}
	reqs := make([]engine.SendRequest, 0, len(os))
	var skipped int
	for i := range os {
		o := os[i] // do not mutate the caller's slice
		if err := validateSendOptions(&o); err != nil {
			skipped++
			continue
		}
		reqs = append(reqs, o.request())
	}
	msgs, ok, failed := c.hub.Engine.SendBatch(safeContext(ctx), reqs)
	return msgs, ok, failed + skipped
}

// IsOptedOut checks a recipient's DPA §37 opt-out status.
func (c *Client) IsOptedOut(ctx context.Context, recipient string) (bool, error) {
	if err := c.check(); err != nil {
		return false, err
	}
	opted, _, err := c.hub.Guard.IsOptedOut(safeContext(ctx), DefaultTenant, recipient, "all")
	return opted, err
}

// RecordOptOut withdraws consent for a recipient (STOP/TOKA equivalent).
func (c *Client) RecordOptOut(ctx context.Context, recipient, keyword string) (*OptOutRecord, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	return c.hub.Guard.RecordOptOut(safeContext(ctx), DefaultTenant, recipient, "all", keyword, "manual opt-out")
}

// VerifyAudit verifies the SHA-256 hash chain for tenant (or the default tenant).
func (c *Client) VerifyAudit(ctx context.Context, tenant string) (*ChainVerification, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		tenant = DefaultTenant
	}
	return c.hub.Audit.VerifyChain(safeContext(ctx), tenant)
}

// IngestDeliveryReport applies a provider DLR / inbound reply.
func (c *Client) IngestDeliveryReport(ctx context.Context, tenant string, rep *DeliveryReport) (*Message, *OptOutRecord, error) {
	if err := c.check(); err != nil {
		return nil, nil, err
	}
	if rep == nil {
		return nil, nil, fmt.Errorf("kenyanotify: nil DeliveryReport")
	}
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		tenant = DefaultTenant
	}
	return c.hub.Engine.IngestDeliveryReport(safeContext(ctx), tenant, rep)
}

// Handler returns the full HTTP/JSON API as an http.Handler.
func (c *Client) Handler() http.Handler {
	if err := c.check(); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		})
	}
	return api.NewServer(c.hub)
}

// Mount attaches the HTTP API under prefix (e.g. "/api/notify") onto mux.
func (c *Client) Mount(mux *http.ServeMux, prefix string) error {
	if err := c.check(); err != nil {
		return err
	}
	if mux == nil {
		return fmt.Errorf("kenyanotify: nil *http.ServeMux")
	}
	_, err := api.Mount(mux, c.hub, api.MountOptions{Prefix: prefix})
	return err
}

// Hub exposes the full underlying orchestrator for advanced usage.
func (c *Client) Hub() *notify.NotifyHub {
	if err := c.check(); err != nil {
		return nil
	}
	return c.hub
}

// Store exposes the active persistence backend.
func (c *Client) Store() store.Store {
	if err := c.check(); err != nil {
		return nil
	}
	return c.hub.Store
}

// Close releases resources owned by this client (never closes a shared DB).
func (c *Client) Close() error {
	if c == nil || c.hub == nil {
		return nil
	}
	return c.hub.Close()
}

var (
	defaultMu     sync.Mutex
	defaultClient *Client
)

// Default returns a lazily created, process-wide in-memory Client.
func Default() (*Client, error) {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	if defaultClient == nil {
		client, err := New()
		if err != nil {
			return nil, err
		}
		defaultClient = client
	}
	return defaultClient, nil
}

// ResetDefault closes and discards the process-wide default Client. Useful in
// tests that require isolation.
func ResetDefault() error {
	defaultMu.Lock()
	client := defaultClient
	defaultClient = nil
	defaultMu.Unlock()
	return client.Close()
}

// Send sends a plain-text SMS with the process-wide in-memory Client.
func Send(ctx context.Context, to, body string) (*Message, error) {
	c, err := Default()
	if err != nil {
		return nil, err
	}
	return c.SendText(ctx, to, body)
}

// SendMessage sends with the process-wide in-memory Client using full options.
func SendMessage(ctx context.Context, o SendOptions) (*Message, error) {
	c, err := Default()
	if err != nil {
		return nil, err
	}
	return c.Send(ctx, o)
}

// Handler returns the process-wide default Client's HTTP handler.
func Handler() (http.Handler, error) {
	c, err := Default()
	if err != nil {
		return nil, err
	}
	return c.Handler(), nil
}

// Mount attaches the default Client's HTTP API onto mux under prefix.
func Mount(mux *http.ServeMux, prefix string) error {
	c, err := Default()
	if err != nil {
		return err
	}
	return c.Mount(mux, prefix)
}

// IsOptedOut checks a recipient's opt-out with the default Client.
func IsOptedOut(ctx context.Context, recipient string) (bool, error) {
	c, err := Default()
	if err != nil {
		return false, err
	}
	return c.IsOptedOut(ctx, recipient)
}

// RecordOptOut withdraws consent with the default Client.
func RecordOptOut(ctx context.Context, recipient, keyword string) (*OptOutRecord, error) {
	c, err := Default()
	if err != nil {
		return nil, err
	}
	return c.RecordOptOut(ctx, recipient, keyword)
}

// VerifyAudit verifies the default Client's audit hash chain for tenant.
func VerifyAudit(ctx context.Context, tenant string) (*ChainVerification, error) {
	c, err := Default()
	if err != nil {
		return nil, err
	}
	return c.VerifyAudit(ctx, tenant)
}

// IsNotFound reports whether err is a missing-record error.
func IsNotFound(err error) bool { return errors.Is(err, store.ErrNotFound) }
