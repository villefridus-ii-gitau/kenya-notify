// Package sql implements store.Store over relational SQL databases including
// PostgreSQL, MySQL/MariaDB, SQLite, SQL Server, and Oracle.
//
// It supports both:
//   - Shared application database mode via NewFromStdDB(hostDB, opts) using a
//     configurable TablePrefix (default "kn_") or SchemaName so notification tables
//     coexist cleanly alongside host app tables without altering or closing hostDB.
//   - Separate dedicated notification database mode via Open(dialect, dsn, opts).
package sql

import (
	"context"
	stdsql "database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/kenya-notify/kenya-notify/store"
)

// Dialect selects SQL quoting, placeholder, and DDL conventions.
type Dialect string

const (
	DialectPostgres  Dialect = "postgres"
	DialectMySQL     Dialect = "mysql"
	DialectSQLite    Dialect = "sqlite"
	DialectSQLServer Dialect = "sqlserver"
	DialectOracle    Dialect = "oracle"
)

// Options configures SQL store dialect, table prefix, and optional schema isolation.
type Options struct {
	Dialect     Dialect
	TablePrefix string // Defaults to "kn_" to avoid collisions in shared app DBs
	SchemaName  string // Optional SQL schema (e.g. "notify" on PostgreSQL)
}

// Store implements store.Store over a standard *database/sql.DB.
type Store struct {
	db     *stdsql.DB
	opts   Options
	ownsDB bool
}

var safeIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func normalizeOptions(opts Options) (Options, error) {
	if opts.Dialect == "" {
		opts.Dialect = DialectPostgres
	}
	if opts.TablePrefix == "" {
		opts.TablePrefix = "kn_"
	}
	if !safeIdent.MatchString(opts.TablePrefix) {
		return opts, fmt.Errorf("invalid table prefix %q", opts.TablePrefix)
	}
	if opts.SchemaName != "" && !safeIdent.MatchString(opts.SchemaName) {
		return opts, fmt.Errorf("invalid schema name %q", opts.SchemaName)
	}
	return opts, nil
}

// NewFromStdDB wraps an existing host application *sql.DB (shared DB mode).
// Calling Close() on the resulting Store does not close the caller's *sql.DB.
func NewFromStdDB(db *stdsql.DB, opts Options) (*Store, error) {
	if db == nil {
		return nil, fmt.Errorf("nil *sql.DB")
	}
	cleanOpts, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, opts: cleanOpts, ownsDB: false}, nil
}

// Open opens a dedicated notification database connection and pings it.
func Open(dialect Dialect, dsn string, opts Options) (*Store, error) {
	opts.Dialect = dialect
	cleanOpts, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	var driver string
	switch dialect {
	case DialectPostgres:
		driver = "postgres"
	case DialectMySQL:
		driver = "mysql"
	case DialectSQLite:
		driver = "sqlite"
	case DialectSQLServer:
		driver = "sqlserver"
	case DialectOracle:
		driver = "oracle"
	default:
		return nil, fmt.Errorf("unsupported SQL dialect %q", dialect)
	}
	db, err := stdsql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	if dialect == DialectSQLite {
		db.SetMaxOpenConns(1)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, opts: cleanOpts, ownsDB: true}, nil
}

func (s *Store) Close() error {
	if s.ownsDB && s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Store) DriverInfo() string {
	info := fmt.Sprintf("sql:%s(prefix=%s,shared=%v)", s.opts.Dialect, s.opts.TablePrefix, !s.ownsDB)
	if s.opts.SchemaName != "" {
		info += "(schema=" + s.opts.SchemaName + ")"
	}
	return info
}

func (s *Store) table(base string) string {
	name := s.opts.TablePrefix + base
	if s.opts.SchemaName != "" && s.opts.Dialect == DialectPostgres {
		return s.opts.SchemaName + "." + name
	}
	return name
}

func (s *Store) ph(idx int) string {
	switch s.opts.Dialect {
	case DialectPostgres:
		return fmt.Sprintf("$%d", idx)
	case DialectSQLServer:
		return fmt.Sprintf("@p%d", idx)
	case DialectOracle:
		return fmt.Sprintf(":%d", idx)
	default:
		return "?"
	}
}

func (s *Store) Migrate(ctx context.Context) error {
	if s.opts.SchemaName != "" && s.opts.Dialect == DialectPostgres {
		if _, err := s.db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+s.opts.SchemaName); err != nil {
			return err
		}
	}
	for _, base := range []string{"messages", "templates", "optouts", "webhooks"} {
		ddl := fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s (id VARCHAR(128) PRIMARY KEY, tenant_id VARCHAR(128) NOT NULL, ref_key VARCHAR(255), payload TEXT NOT NULL)`,
			s.table(base),
		)
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("migrating %s: %w", base, err)
		}
	}
	auditDDL := fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s (id VARCHAR(128) PRIMARY KEY, tenant_id VARCHAR(128) NOT NULL, seq BIGINT NOT NULL, payload TEXT NOT NULL)`,
		s.table("audit_log"),
	)
	if _, err := s.db.ExecContext(ctx, auditDDL); err != nil {
		return fmt.Errorf("migrating audit_log: %w", err)
	}
	return nil
}

// DiscoverTables lists tables visible in the connected database.
func (s *Store) DiscoverTables(ctx context.Context) ([]string, error) {
	var q string
	switch s.opts.Dialect {
	case DialectSQLite:
		q = `SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`
	case DialectPostgres:
		q = `SELECT tablename FROM pg_tables WHERE schemaname NOT IN ('pg_catalog','information_schema') ORDER BY tablename`
	default:
		q = `SELECT table_name FROM information_schema.tables ORDER BY table_name`
	}
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil {
			out = append(out, name)
		}
	}
	return out, rows.Err()
}

func (s *Store) upsertRow(ctx context.Context, base, id, tenantID, refKey string, obj any) error {
	raw, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	tbl := s.table(base)
	upd := fmt.Sprintf(`UPDATE %s SET tenant_id=%s, ref_key=%s, payload=%s WHERE id=%s`, tbl, s.ph(1), s.ph(2), s.ph(3), s.ph(4))
	res, err := s.db.ExecContext(ctx, upd, tenantID, refKey, string(raw), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n > 0 {
		return nil
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, ref_key, payload) VALUES (%s, %s, %s, %s)`, tbl, s.ph(1), s.ph(2), s.ph(3), s.ph(4))
	_, err = s.db.ExecContext(ctx, ins, id, tenantID, refKey, string(raw))
	return err
}

func (s *Store) loadPayloads(ctx context.Context, base, tenantID string) ([][]byte, error) {
	tbl := s.table(base)
	var rows *stdsql.Rows
	var err error
	if tenantID != "" {
		rows, err = s.db.QueryContext(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id=%s`, tbl, s.ph(1)), tenantID)
	} else {
		rows, err = s.db.QueryContext(ctx, fmt.Sprintf(`SELECT payload FROM %s`, tbl))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]byte
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, []byte(p))
	}
	return out, rows.Err()
}

func (s *Store) SaveMessage(ctx context.Context, m *store.Message) error {
	return s.upsertRow(ctx, "messages", m.TenantID+"::"+m.ID, m.TenantID, m.IdempotencyKey, m)
}

func (s *Store) GetMessage(ctx context.Context, tenantID, id string) (*store.Message, error) {
	row := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE id=%s`, s.table("messages"), s.ph(1)), tenantID+"::"+id)
	var p string
	if err := row.Scan(&p); err != nil {
		if err == stdsql.ErrNoRows {
			return nil, store.ErrNotFound
		}
		return nil, err
	}
	var m store.Message
	_ = json.Unmarshal([]byte(p), &m)
	return &m, nil
}

func (s *Store) GetMessageByIdempotencyKey(ctx context.Context, tenantID, key string) (*store.Message, error) {
	if key == "" {
		return nil, store.ErrNotFound
	}
	row := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id=%s AND ref_key=%s`, s.table("messages"), s.ph(1), s.ph(2)), tenantID, key)
	var p string
	if err := row.Scan(&p); err != nil {
		if err == stdsql.ErrNoRows {
			return nil, store.ErrNotFound
		}
		return nil, err
	}
	var m store.Message
	_ = json.Unmarshal([]byte(p), &m)
	return &m, nil
}

func (s *Store) GetMessageByProviderID(ctx context.Context, providerMsgID string) (*store.Message, error) {
	payloads, err := s.loadPayloads(ctx, "messages", "")
	if err != nil {
		return nil, err
	}
	for _, b := range payloads {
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
	payloads, err := s.loadPayloads(ctx, "messages", f.TenantID)
	if err != nil {
		return nil, err
	}
	var out []*store.Message
	for _, b := range payloads {
		var m store.Message
		if json.Unmarshal(b, &m) != nil {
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
	return s.upsertRow(ctx, "templates", t.TenantID+"::"+t.Code, t.TenantID, t.Code, t)
}

func (s *Store) GetTemplate(ctx context.Context, tenantID, code string) (*store.Template, error) {
	row := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE id=%s`, s.table("templates"), s.ph(1)), tenantID+"::"+code)
	var p string
	if err := row.Scan(&p); err != nil {
		if err == stdsql.ErrNoRows {
			return nil, store.ErrNotFound
		}
		return nil, err
	}
	var t store.Template
	_ = json.Unmarshal([]byte(p), &t)
	return &t, nil
}

func (s *Store) ListTemplates(ctx context.Context, tenantID string) ([]*store.Template, error) {
	payloads, err := s.loadPayloads(ctx, "templates", tenantID)
	if err != nil {
		return nil, err
	}
	var out []*store.Template
	for _, b := range payloads {
		var t store.Template
		if json.Unmarshal(b, &t) == nil {
			out = append(out, &t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, nil
}

func (s *Store) SaveOptOut(ctx context.Context, r *store.OptOutRecord) error {
	return s.upsertRow(ctx, "optouts", r.TenantID+"::"+r.ID, r.TenantID, r.Recipient, r)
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
	payloads, err := s.loadPayloads(ctx, "optouts", tenantID)
	if err != nil {
		return nil, err
	}
	var out []*store.OptOutRecord
	for _, b := range payloads {
		var r store.OptOutRecord
		if json.Unmarshal(b, &r) == nil {
			if recipient == "" || r.Recipient == recipient {
				out = append(out, &r)
			}
		}
	}
	return out, nil
}

func (s *Store) SaveWebhookEvent(ctx context.Context, ev *store.WebhookEvent) error {
	return s.upsertRow(ctx, "webhooks", ev.TenantID+"::"+ev.ID, ev.TenantID, ev.ExternalID, ev)
}

func (s *Store) AppendAudit(ctx context.Context, entry *store.AuditEntry) error {
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, seq, payload) VALUES (%s, %s, %s, %s)`,
		s.table("audit_log"), s.ph(1), s.ph(2), s.ph(3), s.ph(4))
	_, err = s.db.ExecContext(ctx, ins, entry.TenantID+"::"+entry.ID, entry.TenantID, entry.Sequence, string(raw))
	return err
}

func (s *Store) ListAudit(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	tbl := s.table("audit_log")
	var rows *stdsql.Rows
	var err error
	if f.TenantID != "" {
		rows, err = s.db.QueryContext(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id=%s ORDER BY seq ASC`, tbl, s.ph(1)), f.TenantID)
	} else {
		rows, err = s.db.QueryContext(ctx, fmt.Sprintf(`SELECT payload FROM %s ORDER BY seq ASC`, tbl))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*store.AuditEntry
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		var a store.AuditEntry
		if json.Unmarshal([]byte(p), &a) == nil {
			out = append(out, &a)
		}
	}
	return out, rows.Err()
}

func (s *Store) LastAudit(ctx context.Context, tenantID string) (*store.AuditEntry, error) {
	tbl := s.table("audit_log")
	q := fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id=%s ORDER BY seq DESC LIMIT 1`, tbl, s.ph(1))
	row := s.db.QueryRowContext(ctx, q, tenantID)
	var p string
	if err := row.Scan(&p); err != nil {
		if err == stdsql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	var a store.AuditEntry
	_ = json.Unmarshal([]byte(p), &a)
	return &a, nil
}

// Prefix helper exported cleanly via DriverInfo; keep unused import check happy.
var _ = strings.TrimSpace
