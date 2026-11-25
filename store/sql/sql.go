// Package sql implements store.Store over relational SQL databases including
// PostgreSQL, MySQL/MariaDB, SQLite, SQL Server, and Oracle.
//
// It supports both:
//   - Shared application database mode via NewFromStdDB(hostDB, opts) using a
//     configurable TablePrefix (default "kn_") or SchemaName so notification tables
//     coexist cleanly alongside host app tables without altering or closing hostDB.
//   - Separate dedicated notification database mode via Open(dialect, dsn, opts).
//
// List/idempotency/provider lookups are pushed down to indexed SQL columns.
// Migrate upgrades pre-existing payload-only tables in place (adds columns,
// backfills them from the JSON payload, then creates indexes).
package sql

import (
	"context"
	stdsql "database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kenya-notify/kenya-notify/store"
	_ "github.com/kenya-notify/kenya-notify/store/sql/drivers" // auto-register pg/mysql/sqlite drivers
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

// canonicalDialect accepts common aliases so configuration coming from flags,
// environment variables or SDKs works across deployments.
func canonicalDialect(d Dialect) Dialect {
	switch strings.ToLower(strings.TrimSpace(string(d))) {
	case "postgres", "postgresql", "pg":
		return DialectPostgres
	case "mysql", "mariadb":
		return DialectMySQL
	case "sqlite", "sqlite3":
		return DialectSQLite
	case "sqlserver", "mssql":
		return DialectSQLServer
	case "oracle":
		return DialectOracle
	default:
		return d
	}
}

// detectDialect infers the dialect from a caller-owned *sql.DB driver when no
// dialect was supplied (shared-DB mode).
func detectDialect(db *stdsql.DB) Dialect {
	if db == nil {
		return DialectPostgres
	}
	name := strings.ToLower(fmt.Sprintf("%T", db.Driver()))
	switch {
	case strings.Contains(name, "sqlite"):
		return DialectSQLite
	case strings.Contains(name, "pq") || strings.Contains(name, "postgres"):
		return DialectPostgres
	case strings.Contains(name, "mysql"):
		return DialectMySQL
	case strings.Contains(name, "sqlserver") || strings.Contains(name, "mssql"):
		return DialectSQLServer
	case strings.Contains(name, "oracle"):
		return DialectOracle
	default:
		return DialectPostgres
	}
}

func normalizeOptions(opts Options) (Options, error) {
	opts.Dialect = canonicalDialect(opts.Dialect)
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
	if opts.Dialect == "" {
		opts.Dialect = detectDialect(db)
	}
	cleanOpts, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, opts: cleanOpts, ownsDB: false}, nil
}

// Open opens a dedicated notification database connection and pings it.
func Open(dialect Dialect, dsn string, opts Options) (*Store, error) {
	dialect = canonicalDialect(dialect)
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
		// modernc sqlite serializes writes; a single connection avoids
		// "database is locked" errors under concurrent access.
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
	for _, base := range []string{"templates", "optouts", "webhooks"} {
		ddl := fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s (id VARCHAR(128) PRIMARY KEY, tenant_id VARCHAR(128) NOT NULL, ref_key VARCHAR(255), payload TEXT NOT NULL)`,
			s.table(base),
		)
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("migrating %s: %w", base, err)
		}
	}
	messagesDDL := fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s (id VARCHAR(128) PRIMARY KEY, tenant_id VARCHAR(128) NOT NULL, ref_key VARCHAR(255), provider_ref VARCHAR(255), recipient VARCHAR(255), normalized_phone VARCHAR(255), channel VARCHAR(32), active_channel VARCHAR(32), category VARCHAR(32), status VARCHAR(32), created_at VARCHAR(64), payload TEXT NOT NULL)`,
		s.table("messages"),
	)
	if _, err := s.db.ExecContext(ctx, messagesDDL); err != nil {
		return fmt.Errorf("migrating messages: %w", err)
	}
	auditDDL := fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s (id VARCHAR(128) PRIMARY KEY, tenant_id VARCHAR(128) NOT NULL, seq BIGINT NOT NULL, payload TEXT NOT NULL)`,
		s.table("audit_log"),
	)
	if _, err := s.db.ExecContext(ctx, auditDDL); err != nil {
		return fmt.Errorf("migrating audit_log: %w", err)
	}

	// Upgrade tables created by older versions (payload-only columns).
	for col, typ := range map[string]string{
		"provider_ref": "VARCHAR(255)", "recipient": "VARCHAR(255)",
		"normalized_phone": "VARCHAR(255)", "channel": "VARCHAR(32)",
		"active_channel": "VARCHAR(32)", "category": "VARCHAR(32)",
		"status": "VARCHAR(32)", "created_at": "VARCHAR(64)",
	} {
		if err := s.addColumnIfMissing(ctx, "messages", col, typ); err != nil {
			return fmt.Errorf("adding messages.%s: %w", col, err)
		}
	}
	for _, idx := range []struct{ base, name, cols string }{
		{"messages", "messages_ref_idx", "tenant_id, ref_key"},
		{"messages", "messages_provider_ref_idx", "provider_ref"},
		{"messages", "messages_list_idx", "tenant_id, created_at"},
		{"messages", "messages_status_idx", "tenant_id, status, created_at"},
		{"messages", "messages_recipient_idx", "recipient"},
		{"optouts", "optouts_lookup_idx", "tenant_id, ref_key"},
		{"audit_log", "audit_seq_idx", "tenant_id, seq"},
	} {
		name := s.opts.TablePrefix + idx.name
		if err := s.createIndexIfMissing(ctx, name, s.table(idx.base), idx.cols); err != nil {
			return fmt.Errorf("creating index %s: %w", name, err)
		}
	}
	return s.backfillMessages(ctx)
}

// alreadyExists reports whether err is a benign "already present" DDL error.
func alreadyExists(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "already exists") ||
		strings.Contains(msg, "already used") || strings.Contains(msg, "exists in schema")
}

func (s *Store) addColumnIfMissing(ctx context.Context, base, col, typ string) error {
	q := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", s.table(base), col, typ)
	_, err := s.db.ExecContext(ctx, q)
	if err != nil && alreadyExists(err) {
		return nil
	}
	return err
}

func (s *Store) createIndexIfMissing(ctx context.Context, name, table, cols string) error {
	q := fmt.Sprintf("CREATE INDEX %s ON %s (%s)", name, table, cols)
	_, err := s.db.ExecContext(ctx, q)
	if err != nil && alreadyExists(err) {
		return nil
	}
	return err
}

// backfillMessages populates new columns from JSON payloads of legacy rows.
func (s *Store) backfillMessages(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
		`SELECT id, payload FROM %s WHERE created_at IS NULL OR status IS NULL`, s.table("messages")))
	if err != nil {
		return err
	}
	type legacy struct{ id, payload string }
	var pending []legacy
	for rows.Next() {
		var l legacy
		if err := rows.Scan(&l.id, &l.payload); err != nil {
			_ = rows.Close()
			return err
		}
		pending = append(pending, l)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	for _, l := range pending {
		var m store.Message
		if err := json.Unmarshal([]byte(l.payload), &m); err != nil {
			continue
		}
		if err := s.updateMessageColumns(ctx, l.id, &m); err != nil {
			return err
		}
	}
	return nil
}

func messageRef(m *store.Message) string {
	if m.ProviderMessageID != "" {
		return m.ProviderMessageID
	}
	for _, a := range m.Attempts {
		if a.ProviderMessageID != "" {
			return a.ProviderMessageID
		}
	}
	return ""
}

func messageArgs(m *store.Message) []any {
	return []any{
		m.IdempotencyKey, messageRef(m), m.Recipient, m.NormalizedPhone,
		string(m.Channel), string(m.ActiveChannel), string(m.Category),
		string(m.Status), m.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

const messageColList = "ref_key, provider_ref, recipient, normalized_phone, channel, active_channel, category, status, created_at"

func (s *Store) updateMessageColumns(ctx context.Context, id string, m *store.Message) error {
	args := messageArgs(m)
	args = append(args, id)
	upd := fmt.Sprintf(`UPDATE %s SET ref_key=%s, provider_ref=%s, recipient=%s, normalized_phone=%s, channel=%s, active_channel=%s, category=%s, status=%s, created_at=%s WHERE id=%s`,
		s.table("messages"), s.ph(1), s.ph(2), s.ph(3), s.ph(4), s.ph(5), s.ph(6), s.ph(7), s.ph(8), s.ph(9), s.ph(10))
	_, err := s.db.ExecContext(ctx, upd, args...)
	return err
}

// upsertValues performs a single-statement upsert on PostgreSQL/SQLite/MySQL
// and a SELECT-then-UPDATE/INSERT fallback on other dialects.
func (s *Store) upsertValues(ctx context.Context, base string, cols []string, vals []any) error {
	tbl := s.table(base)
	ph := make([]string, len(cols))
	for i := range cols {
		ph[i] = s.ph(i + 1)
	}
	switch s.opts.Dialect {
	case DialectPostgres, DialectSQLite:
		assign := make([]string, 0, len(cols)-1)
		for _, c := range cols[1:] {
			assign = append(assign, c+"=excluded."+c)
		}
		q := fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s) ON CONFLICT (id) DO UPDATE SET %s`,
			tbl, strings.Join(cols, ","), strings.Join(ph, ","), strings.Join(assign, ","))
		_, err := s.db.ExecContext(ctx, q, vals...)
		return err
	case DialectMySQL:
		assign := make([]string, 0, len(cols)-1)
		for _, c := range cols[1:] {
			assign = append(assign, c+"=VALUES("+c+")")
		}
		q := fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s) ON DUPLICATE KEY UPDATE %s`,
			tbl, strings.Join(cols, ","), strings.Join(ph, ","), strings.Join(assign, ","))
		_, err := s.db.ExecContext(ctx, q, vals...)
		return err
	default:
		var one int
		err := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT 1 FROM %s WHERE id=%s`, tbl, s.ph(1)), vals[0]).Scan(&one)
		if err == nil {
			assign := make([]string, 0, len(cols)-1)
			args := make([]any, 0, len(vals))
			for i, c := range cols[1:] {
				assign = append(assign, c+"="+s.ph(i+1))
				args = append(args, vals[i+1])
			}
			args = append(args, vals[0])
			q := fmt.Sprintf(`UPDATE %s SET %s WHERE id=%s`, tbl, strings.Join(assign, ","), s.ph(len(args)))
			_, err = s.db.ExecContext(ctx, q, args...)
			return err
		}
		if err != stdsql.ErrNoRows {
			return err
		}
		q := fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`, tbl, strings.Join(cols, ","), strings.Join(ph, ","))
		_, err = s.db.ExecContext(ctx, q, vals...)
		return err
	}
}

func (s *Store) upsertMessage(ctx context.Context, m *store.Message) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	vals := append([]any{m.TenantID + "::" + m.ID, m.TenantID}, messageArgs(m)...)
	vals = append(vals, string(raw))
	cols := append([]string{"id", "tenant_id"}, strings.Split(messageColList, ", ")...)
	cols = append(cols, "payload")
	return s.upsertValues(ctx, "messages", cols, vals)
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
	return s.upsertValues(ctx, base,
		[]string{"id", "tenant_id", "ref_key", "payload"},
		[]any{id, tenantID, refKey, string(raw)})
}

func (s *Store) loadPayloads(ctx context.Context, base string, where string, args ...any) ([][]byte, error) {
	q := fmt.Sprintf(`SELECT payload FROM %s`, s.table(base))
	if where != "" {
		q += " WHERE " + where
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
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
	return s.upsertMessage(ctx, m)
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
	if err := json.Unmarshal([]byte(p), &m); err != nil {
		return nil, fmt.Errorf("decoding message %s: %w", id, err)
	}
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
	if err := json.Unmarshal([]byte(p), &m); err != nil {
		return nil, fmt.Errorf("decoding message for idempotency key %s: %w", key, err)
	}
	return &m, nil
}

func (s *Store) GetMessageByProviderID(ctx context.Context, providerMsgID string) (*store.Message, error) {
	if providerMsgID == "" {
		return nil, store.ErrNotFound
	}
	// Fast path: indexed exact lookup on the provider_ref column.
	row := s.db.QueryRowContext(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE provider_ref=%s`, s.table("messages"), s.ph(1)), providerMsgID)
	var p string
	if err := row.Scan(&p); err == nil {
		var m store.Message
		if err := json.Unmarshal([]byte(p), &m); err != nil {
			return nil, fmt.Errorf("decoding message for provider id %s: %w", providerMsgID, err)
		}
		return &m, nil
	}
	// Slow path: legacy rows and fallback-attempt IDs stored only in the payload.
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
	var clauses []string
	var args []any
	add := func(format string, v ...any) {
		idx := len(args) + 1
		// Build placeholders with consecutive indices.
		parts := make([]any, len(v))
		for i, val := range v {
			parts[i] = s.ph(idx + i)
			args = append(args, val)
		}
		clauses = append(clauses, fmt.Sprintf(format, parts...))
	}
	if f.TenantID != "" {
		add("tenant_id=%s", f.TenantID)
	}
	if f.Status != "" {
		add("status=%s", string(f.Status))
	}
	if f.Recipient != "" {
		add("(recipient=%s OR normalized_phone=%s)", f.Recipient, f.Recipient)
	}
	if f.Channel != "" {
		add("(channel=%s OR active_channel=%s)", string(f.Channel), string(f.Channel))
	}
	if f.Category != "" {
		add("category=%s", string(f.Category))
	}
	if f.Since != nil {
		add("created_at>=%s", f.Since.UTC().Format(time.RFC3339Nano))
	}
	var where string
	if len(clauses) > 0 {
		where = strings.Join(clauses, " AND ")
	}
	payloads, err := s.loadPayloads(ctx, "messages", where, args...)
	if err != nil {
		return nil, err
	}
	out := make([]*store.Message, 0, len(payloads))
	for _, b := range payloads {
		var m store.Message
		if json.Unmarshal(b, &m) != nil {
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
	if err := json.Unmarshal([]byte(p), &t); err != nil {
		return nil, fmt.Errorf("decoding template %s: %w", code, err)
	}
	return &t, nil
}

func (s *Store) ListTemplates(ctx context.Context, tenantID string) ([]*store.Template, error) {
	where, args := "", []any(nil)
	if tenantID != "" {
		where, args = "tenant_id="+s.ph(1), []any{tenantID}
	}
	payloads, err := s.loadPayloads(ctx, "templates", where, args...)
	if err != nil {
		return nil, err
	}
	out := make([]*store.Template, 0, len(payloads))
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
	var clauses []string
	var args []any
	if tenantID != "" {
		clauses, args = append(clauses, "tenant_id="+s.ph(1)), append(args, tenantID)
	}
	if recipient != "" {
		clauses, args = append(clauses, "ref_key="+s.ph(len(args)+1)), append(args, recipient)
	}
	where := strings.Join(clauses, " AND ")
	payloads, err := s.loadPayloads(ctx, "optouts", where, args...)
	if err != nil {
		return nil, err
	}
	out := make([]*store.OptOutRecord, 0, len(payloads))
	for _, b := range payloads {
		var r store.OptOutRecord
		if json.Unmarshal(b, &r) == nil {
			out = append(out, &r)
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
	if err := json.Unmarshal([]byte(p), &a); err != nil {
		return nil, fmt.Errorf("decoding audit entry: %w", err)
	}
	return &a, nil
}
