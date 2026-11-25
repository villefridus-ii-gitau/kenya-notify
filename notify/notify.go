// Package notify provides the unified NotifyHub orchestrator wiring store persistence,
// PII-redacted hash-chained audit logging, Kenya DPA §37 & CA quiet hours compliance,
// bilingual English/Swahili templates, and multi-channel provider routing.
package notify

import (
	"context"
	stdsql "database/sql"
	"time"

	"github.com/kenya-notify/kenya-notify/audit"
	"github.com/kenya-notify/kenya-notify/compliance"
	"github.com/kenya-notify/kenya-notify/engine"
	"github.com/kenya-notify/kenya-notify/provider"
	"github.com/kenya-notify/kenya-notify/store"
	"github.com/kenya-notify/kenya-notify/store/nosql"
	sqlstore "github.com/kenya-notify/kenya-notify/store/sql"
	_ "github.com/kenya-notify/kenya-notify/store/sql/drivers" // register pg/mysql/sqlite drivers for import-and-use ergonomics
	"github.com/kenya-notify/kenya-notify/templates"
)

// WebhookSecrets configures authentication for inbound provider webhooks.
// Any non-empty secret is enforced in constant time; an empty secret disables
// validation for that specific webhook (use only behind a trusted gateway).
type WebhookSecrets struct {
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
}

// New initializes NotifyHub with shared DB, dedicated DB, SplitStore, or in-memory persistence.
func New(cfg Config) (*NotifyHub, error) {
	st := cfg.Store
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
		case cfg.DSN != "":
			s, err := sqlstore.Open(cfg.Dialect, cfg.DSN, sqlstore.Options{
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
		audStore, err := sqlstore.Open(audDialect, cfg.AuditDBDSN, sqlstore.Options{TablePrefix: "audit_"})
		if err != nil {
			_ = st.Close()
			return nil, err
		}
		st = &store.SplitStore{Primary: st, Audit: audStore}
	}

	if cfg.AutoMigrate {
		if err := st.Migrate(context.Background()); err != nil {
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
		if err := tpl.SeedDefaults(context.Background(), tid); err != nil {
			_ = st.Close()
			return nil, err
		}
	}

	return &NotifyHub{
		Store: st, Audit: aud, Guard: guard, Templates: tpl, Engine: eng, Mocks: mocks,
		WebhookSecrets: cfg.WebhookSecrets, WebhookMaxBodyBytes: cfg.WebhookMaxBodyBytes,
	}, nil
}

// Close releases managed SQL/NoSQL store connections (shared host *sql.DB is never closed).
func (h *NotifyHub) Close() error {
	if h.Store != nil {
		return h.Store.Close()
	}
	return nil
}
