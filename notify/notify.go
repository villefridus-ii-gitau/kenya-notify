// Package notify provides the unified NotifyHub orchestrator wiring store persistence,
// PII-redacted hash-chained audit logging, Kenya DPA §37 & CA quiet hours compliance,
// bilingual English/Swahili templates, and multi-channel provider routing.
package notify

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/audit"
	"github.com/villefridus-ii-gitau/kenya-notify/compliance"
	"github.com/villefridus-ii-gitau/kenya-notify/engine"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
	sqlstore "github.com/villefridus-ii-gitau/kenya-notify/store/sql"
	_ "github.com/villefridus-ii-gitau/kenya-notify/store/sql/drivers" // register pg/mysql/sqlite drivers for import-and-use ergonomics
	"github.com/villefridus-ii-gitau/kenya-notify/templates"
)

// WebhookSecrets configures authentication for inbound provider webhooks.
// An empty secret leaves that webhook disabled. TenantID binds the Meta and
// Africa's Talking endpoints to one tenant and defaults to "default".
type WebhookSecrets struct {
	TenantID             string
	WhatsAppAppSecret    string
	WhatsAppVerifyToken  string
	AfricasTalkingSecret string
	GenericSecret        string
}

// Config configures database backends, Kenya compliance limits, templates, and channel providers.
type Config struct {
	Store          store.Store
	SharedSQLDB    *stdsql.DB
	Dialect        sqlstore.Dialect
	DSN            string
	TablePrefix    string
	SchemaName     string
	AuditDBDialect sqlstore.Dialect
	AuditDBDSN     string
	AutoMigrate    bool

	Providers            []provider.Provider
	SeedDefaultTemplates bool
	SeedTenantID         string
	RateLimitPerHour     int
	Clock                func() time.Time
	HTTPBearerToken      string // Administrative API credential with access to all tenants
	TrustHTTPMiddleware  bool   // Host middleware authenticates and authorizes the embedded API

	// WebhookSecrets authenticates inbound webhooks. Configure these when the
	// HTTP API is exposed to the internet (see api.MountOptions for overrides).
	WebhookSecrets WebhookSecrets
	// WebhookMaxBodyBytes caps inbound webhook bodies (default 1 MiB).
	WebhookMaxBodyBytes int64
}

// NotifyHub is the top-level orchestrator for Kenya Notify.
type NotifyHub struct {
	Store     store.Store
	Audit     *audit.Logger
	Guard     *compliance.Guard
	Templates *templates.Registry
	Engine    *engine.Engine
	Mocks     map[store.Channel]*provider.MockProvider

	WebhookSecrets      WebhookSecrets
	WebhookMaxBodyBytes int64
	HTTPBearerToken     string
	TrustHTTPMiddleware bool

	closeOnce sync.Once
	closeErr  error
	closed    atomic.Bool
}

// New initializes NotifyHub with shared DB, dedicated DB, SplitStore, or in-memory persistence.
func New(cfg Config) (*NotifyHub, error) {
	return NewContext(context.Background(), cfg)
}

// NewContext initializes a hub, using ctx for database connections, migrations
// and template seeding. The startup context is released when setup finishes.
func NewContext(ctx context.Context, cfg Config) (*NotifyHub, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	startup, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := startup.Err(); err != nil {
		return nil, err
	}
	if cfg.AuditDBDialect != "" && strings.TrimSpace(cfg.AuditDBDSN) == "" {
		return nil, fmt.Errorf("audit database DSN is required")
	}
	if cfg.RateLimitPerHour < 0 {
		return nil, fmt.Errorf("rate limit per hour must not be negative (got %d); use 0 to disable", cfg.RateLimitPerHour)
	}
	if cfg.WebhookMaxBodyBytes < 0 {
		return nil, fmt.Errorf("webhook max body bytes must not be negative (got %d); use 0 for the default", cfg.WebhookMaxBodyBytes)
	}
	if cfg.HTTPBearerToken != "" && strings.TrimSpace(cfg.HTTPBearerToken) == "" {
		return nil, fmt.Errorf("HTTP bearer token must not be blank (fix the token or omit it entirely)")
	}
	cfg.SeedTenantID = strings.TrimSpace(cfg.SeedTenantID)
	for i, p := range cfg.Providers {
		if isNil(p) {
			return nil, fmt.Errorf("provider %d is nil", i+1)
		}
		ch, panicked := safeProviderChannel(p)
		if panicked {
			return nil, fmt.Errorf("provider %d (%s) panicked when reporting its channel", i+1, safeProviderName(p))
		}
		if !ch.Valid() {
			return nil, fmt.Errorf("provider %d (%s) has an unsupported channel %q (valid: sms, whatsapp, email, push)", i+1, safeProviderName(p), string(ch))
		}
	}
	st := cfg.Store
	if st != nil && isNil(st) {
		return nil, fmt.Errorf("custom store is nil")
	}
	if (st != nil && cfg.SharedSQLDB != nil) ||
		(cfg.DSN != "" && (st != nil || cfg.SharedSQLDB != nil)) {
		return nil, fmt.Errorf("configure one notification store: custom store, shared SQL database, or SQL DSN")
	}
	if st == nil {
		switch {
		case cfg.SharedSQLDB != nil:
			s, err := sqlstore.NewFromStdDB(cfg.SharedSQLDB, sqlstore.Options{
				Dialect: cfg.Dialect, TablePrefix: cfg.TablePrefix, SchemaName: cfg.SchemaName,
			})
			if err != nil {
				return nil, err
			}
			st = s
		case cfg.Dialect != "" || cfg.DSN != "":
			if strings.TrimSpace(cfg.DSN) == "" {
				return nil, fmt.Errorf("notification database DSN is required")
			}
			s, err := sqlstore.OpenContext(startup, cfg.Dialect, cfg.DSN, sqlstore.Options{
				TablePrefix: cfg.TablePrefix, SchemaName: cfg.SchemaName,
			})
			if err != nil {
				return nil, err
			}
			st = s
		default:
			st = nosql.NewMemoryStore()
		}
	}

	if cfg.AuditDBDSN != "" {
		audDialect := cfg.AuditDBDialect
		if audDialect == "" {
			audDialect = cfg.Dialect
		}
		audStore, err := sqlstore.OpenContext(startup, audDialect, cfg.AuditDBDSN, sqlstore.Options{TablePrefix: "audit_"})
		if err != nil {
			_ = st.Close()
			return nil, err
		}
		st = &store.SplitStore{Primary: st, Audit: audStore}
	}

	if cfg.AutoMigrate {
		if err := st.Migrate(startup); err != nil {
			_ = st.Close()
			return nil, err
		}
	}

	aud := audit.NewLogger(st)
	guard := compliance.NewGuard(st, aud, cfg.RateLimitPerHour)
	tpl := templates.NewRegistry(st)
	eng := engine.New(st, tpl, guard, aud, cfg.Clock)

	mocks := map[store.Channel]*provider.MockProvider{}
	if len(cfg.Providers) == 0 {
		for _, ch := range []store.Channel{store.ChannelSMS, store.ChannelWhatsApp, store.ChannelEmail, store.ChannelPush} {
			m := provider.NewMockProvider(ch, "sandbox_"+string(ch))
			mocks[ch] = m
			eng.RegisterProvider(m)
		}
	} else {
		for _, p := range cfg.Providers {
			eng.RegisterProvider(p)
		}
	}

	if cfg.SeedDefaultTemplates {
		tid := cfg.SeedTenantID
		if tid == "" {
			tid = "default"
		}
		if err := tpl.SeedDefaults(startup, tid); err != nil {
			_ = st.Close()
			return nil, err
		}
	}
	if err := startup.Err(); err != nil {
		_ = st.Close()
		return nil, err
	}

	return &NotifyHub{
		Store: st, Audit: aud, Guard: guard, Templates: tpl, Engine: eng, Mocks: mocks,
		WebhookSecrets: cfg.WebhookSecrets, WebhookMaxBodyBytes: cfg.WebhookMaxBodyBytes,
		HTTPBearerToken: cfg.HTTPBearerToken, TrustHTTPMiddleware: cfg.TrustHTTPMiddleware,
	}, nil
}

// safeProviderChannel reports p's channel, converting a panic in a custom
// provider into a detectable failure instead of crashing hub construction.
func safeProviderChannel(p provider.Provider) (ch store.Channel, panicked bool) {
	defer func() {
		if rec := recover(); rec != nil {
			panicked = true
		}
	}()
	return p.Channel(), false
}

func safeProviderName(p provider.Provider) (name string) {
	defer func() {
		if rec := recover(); rec != nil {
			name = "unknown"
		}
	}()
	name = p.Name()
	if name == "" {
		name = "unknown"
	}
	return name
}

// isNil also checks typed nil values passed as interface implementations.
func isNil(v any) bool {
	if v == nil {
		return true
	}
	value := reflect.ValueOf(v)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

// Closed reports whether Close has been called.
func (h *NotifyHub) Closed() bool {
	if h == nil {
		return true
	}
	return h.closed.Load()
}

// Close releases the managed store once. The caller retains its shared *sql.DB.
func (h *NotifyHub) Close() error {
	if h == nil {
		return nil
	}
	h.closeOnce.Do(func() {
		h.closed.Store(true)
		if h.Store != nil {
			h.closeErr = h.Store.Close()
		}
	})
	return h.closeErr
}
