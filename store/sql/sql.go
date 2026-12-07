// Package sql implements store.Store over relational SQL databases including
// PostgreSQL, MySQL/MariaDB, and SQLite.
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
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	_ "github.com/villefridus-ii-gitau/kenya-notify/store/sql/drivers" // auto-register pg/mysql/sqlite drivers
	"modernc.org/sqlite"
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

type connectionError struct {
	operation string
	dialect   Dialect
	cause     error
}

func (e *connectionError) Error() string {
	return fmt.Sprintf("could not %s %s notification database", e.operation, e.dialect)
}

func (e *connectionError) Unwrap() error { return e.cause }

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

func suggestDialect(v string) string {
	if len(v) > 64 {
		return ""
	}
	v = strings.ToLower(strings.TrimSpace(v))
	best, bestDist := "", 1<<30
	for _, c := range []string{"postgres", "postgresql", "mysql", "mariadb", "sqlite", "sqlite3"} {
		d := levenshtein(v, c)
		if d < bestDist {
			best, bestDist = c, d
		}
	}
	if bestDist <= 3 {
		return best
	}
	return ""
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = minInt(cur[j-1]+1, minInt(prev[j]+1, prev[j-1]+cost))
		}
		prev, cur = cur, prev
	}
	return prev[lb]
}

func minInt(a, b int) int {
	if b < a {
		return b
	}
	return a
}

func normalizeOptions(opts Options) (Options, error) {
	opts.Dialect = canonicalDialect(opts.Dialect)
	if opts.Dialect == "" {
		return opts, fmt.Errorf("SQL dialect is required (valid: postgres, mysql, sqlite)")
	}
	switch opts.Dialect {
	case DialectPostgres, DialectMySQL, DialectSQLite:
	default:
		msg := fmt.Sprintf("unsupported SQL dialect %q (valid: postgres, mysql, sqlite; common aliases: postgresql, mariadb, sqlite3)", opts.Dialect)
		if hint := suggestDialect(string(opts.Dialect)); hint != "" {
			msg += fmt.Sprintf("; did you mean %q?", hint)
		}
		return opts, fmt.Errorf("%s", msg)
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
	if opts.SchemaName != "" && opts.Dialect != DialectPostgres {
		return opts, fmt.Errorf("schema isolation requires PostgreSQL; use a table prefix with %s", opts.Dialect)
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
	return OpenContext(context.Background(), dialect, dsn, opts)
}

// OpenContext opens a dedicated database and bounds its initial connection check
// by ctx and the store's ping timeout.
func OpenContext(ctx context.Context, dialect Dialect, dsn string, opts Options) (*Store, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dialect = canonicalDialect(dialect)
	opts.Dialect = dialect
	cleanOpts, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	var driver string
	switch cleanOpts.Dialect {
	case DialectPostgres:
		driver = "postgres"
	case DialectMySQL:
		driver = "mysql"
	case DialectSQLite:
		driver = "sqlite"
		// Give concurrent processes time to release a file lock.
		base, query, _ := strings.Cut(dsn, "?")
		params, err := url.ParseQuery(query)
		if err != nil {
			return nil, fmt.Errorf("invalid SQLite DSN parameters")
		}
		if !params.Has("_busy_timeout") && !params.Has("_timeout") {
			params.Set("_busy_timeout", "5000")
		}
		dsn = base + "?" + params.Encode()
	}
	db, err := stdsql.Open(driver, dsn)
	if err != nil {
		return nil, &connectionError{operation: "open", dialect: cleanOpts.Dialect, cause: err}
	}
	if cleanOpts.Dialect == DialectSQLite {
		// modernc sqlite serializes writes; a single connection avoids
		// "database is locked" errors under concurrent access.
		db.SetMaxOpenConns(1)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &connectionError{operation: "connect to", dialect: cleanOpts.Dialect, cause: err}
	}
	return &Store{db: db, opts: cleanOpts, ownsDB: true}, nil
}

func (s *Store) ready() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("sql store is not configured (nil *sql.DB)")
	}
	return nil
}

func checkFilter(f store.Filter) error {
	if f.Limit < 0 || f.Offset < 0 {
		return fmt.Errorf("limit and offset must not be negative (got limit=%d offset=%d)", f.Limit, f.Offset)
	}
	return nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	if s.ownsDB && s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Store) DriverInfo() string {
	if s == nil || s.db == nil {
		return "sql:<nil>"
	}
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
	if s.opts.Dialect == DialectPostgres {
		return fmt.Sprintf("$%d", idx)
	}
	return "?"
}

func (s *Store) Migrate(ctx context.Context) error {
	if err := s.ready(); err != nil {
		return err
	}
	if s.opts.SchemaName != "" && s.opts.Dialect == DialectPostgres {
		if _, err := s.db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+s.opts.SchemaName); err != nil {
			return err
		}
	}
	payloadType := "TEXT"
	tableOptions := ""
	if s.opts.Dialect == DialectMySQL {
		payloadType = "LONGTEXT"
		tableOptions = " DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"
	}
	for _, base := range []string{"templates", "optouts", "webhooks"} {
		ddl := fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s (id VARCHAR(128) PRIMARY KEY, tenant_id VARCHAR(128) NOT NULL, ref_key VARCHAR(255), payload %s NOT NULL)%s`,
			s.table(base), payloadType, tableOptions,
		)
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("migrating %s: %w", base, err)
		}
	}
	messagesDDL := fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s (id VARCHAR(128) PRIMARY KEY, tenant_id VARCHAR(128) NOT NULL, ref_key VARCHAR(255), provider_ref VARCHAR(255), recipient VARCHAR(255), normalized_phone VARCHAR(255), channel VARCHAR(32), active_channel VARCHAR(32), category VARCHAR(32), status VARCHAR(32), created_at VARCHAR(64), scheduled_for VARCHAR(64), payload %s NOT NULL)%s`,
		s.table("messages"), payloadType, tableOptions,
	)
	if _, err := s.db.ExecContext(ctx, messagesDDL); err != nil {
		return fmt.Errorf("migrating messages: %w", err)
	}
	auditDDL := fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s (id VARCHAR(128) PRIMARY KEY, tenant_id VARCHAR(128) NOT NULL, seq BIGINT NOT NULL, payload %s NOT NULL)%s`,
		s.table("audit_log"), payloadType, tableOptions,
	)
	if _, err := s.db.ExecContext(ctx, auditDDL); err != nil {
		return fmt.Errorf("migrating audit_log: %w", err)
	}

	// Upgrade tables created by older versions (payload-only columns).
	for col, typ := range map[string]string{
		"provider_ref": "VARCHAR(255)", "recipient": "VARCHAR(255)",
		"normalized_phone": "VARCHAR(255)", "channel": "VARCHAR(32)",
		"active_channel": "VARCHAR(32)", "category": "VARCHAR(32)",
		"status": "VARCHAR(32)", "created_at": "VARCHAR(64)", "scheduled_for": "VARCHAR(64)",
	} {
		if err := s.addColumnIfMissing(ctx, "messages", col, typ); err != nil {
			return fmt.Errorf("adding messages.%s: %w", col, err)
		}
	}
	if err := s.addColumnIfMissing(ctx, "optouts", "recipient_key", "VARCHAR(255)"); err != nil {
		return fmt.Errorf("adding optouts.recipient_key: %w", err)
	}
	for _, idx := range []struct {
		base, name, cols string
		unique           bool
	}{
		{"messages", "messages_ref_idx", "tenant_id, ref_key", false},
		{"messages", "messages_provider_ref_idx", "provider_ref, tenant_id", false},
		{"messages", "messages_list_idx", "tenant_id, created_at", false},
		{"messages", "messages_status_idx", "tenant_id, status, created_at", false},
		{"messages", "messages_due_idx", "status, scheduled_for", false},
		{"messages", "messages_recipient_idx", "recipient", false},
		{"optouts", "optouts_recipient_idx", "tenant_id, recipient_key", false},
		{"audit_log", "audit_seq_unique", "tenant_id, seq", true},
	} {
		name := s.opts.TablePrefix + idx.name
		if err := s.createIndexIfMissing(ctx, name, s.table(idx.base), idx.cols, idx.unique); err != nil {
			return fmt.Errorf("creating index %s: %w", name, err)
		}
	}
	if s.opts.Dialect == DialectMySQL {
		for _, base := range []string{"templates", "optouts", "webhooks", "messages", "audit_log"} {
			var typ string
			err := s.db.QueryRowContext(ctx, `SELECT DATA_TYPE FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = 'payload'`, s.table(base)).Scan(&typ)
			if err != nil {
				return err
			}
			if typ != "longtext" {
				if _, err := s.db.ExecContext(ctx, "ALTER TABLE "+s.table(base)+" MODIFY payload LONGTEXT NOT NULL"); err != nil {
					return err
				}
			}
		}
	}
	if err := s.backfill(ctx, "messages", "scheduled_for", s.backfillMessage); err != nil {
		return err
	}
	return s.backfill(ctx, "optouts", "recipient_key", s.backfillOptOut)
}

func isMySQLError(err error, code uint16) bool {
	var target *mysql.MySQLError
	return errors.As(err, &target) && target.Number == code
}

func isUniqueViolation(err error) bool {
	var pg *pq.Error
	var lite *sqlite.Error
	const sqliteConstraintUnique = 2067
	return isMySQLError(err, 1062) || (errors.As(err, &pg) && pg.Code == "23505") ||
		(errors.As(err, &lite) && lite.Code() == sqliteConstraintUnique)
}

func (s *Store) addColumnIfMissing(ctx context.Context, base, col, typ string) error {
	q := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", s.table(base), col, typ)
	if s.opts.Dialect == DialectPostgres {
		q = fmt.Sprintf("ALTER TABLE %s ADD COLUMN IF NOT EXISTS %s %s", s.table(base), col, typ)
	}
	_, err := s.db.ExecContext(ctx, q)
	if isMySQLError(err, 1060) || (err != nil && s.opts.Dialect == DialectSQLite && strings.Contains(err.Error(), "duplicate column name: ")) {
		return nil
	}
	return err
}

func (s *Store) createIndexIfMissing(ctx context.Context, name, table, cols string, unique bool) error {
	kind := "INDEX"
	if unique {
		kind = "UNIQUE INDEX"
	}
	if s.opts.Dialect != DialectMySQL {
		kind += " IF NOT EXISTS"
	}
	q := fmt.Sprintf("CREATE %s %s ON %s (%s)", kind, name, table, cols)
	_, err := s.db.ExecContext(ctx, q)
	if isMySQLError(err, 1061) {
		return nil
	}
	return err
}

// backfill batches legacy rows so even a single-connection store can update
// them without loading the full table into memory.
func (s *Store) backfill(ctx context.Context, table, marker string, update func(context.Context, string, string) error) error {
	type legacy struct{ id, payload string }
	cursor := ""
	for {
		rows, err := s.db.QueryContext(ctx, fmt.Sprintf(
			`SELECT id, payload FROM %s WHERE %s IS NULL AND id > %s ORDER BY id LIMIT 128`, s.table(table), marker, s.ph(1)), cursor)
		if err != nil {
			return err
		}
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
		if err != nil || len(pending) == 0 {
			return err
		}
		for _, l := range pending {
			if err := update(ctx, l.id, l.payload); err != nil {
				return fmt.Errorf("backfilling %s row %s: %w", table, l.id, err)
			}
			cursor = l.id
		}
	}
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
		string(m.Status), formatTime(m.CreatedAt), formatScheduledTime(m.ScheduledFor),
	}
}

const messageColList = "ref_key, provider_ref, recipient, normalized_phone, channel, active_channel, category, status, created_at, scheduled_for"

func formatTime(t time.Time) string {
	// Fixed-width fractional seconds keep text comparisons chronological.
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

func formatScheduledTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return formatTime(*t)
}

func (s *Store) backfillMessage(ctx context.Context, id, payload string) error {
	var m store.Message
	if err := json.Unmarshal([]byte(payload), &m); err != nil {
		return err
	}
	args := messageArgs(&m)
	args = append(args, id)
	upd := fmt.Sprintf(`UPDATE %s SET %s WHERE id=%s AND scheduled_for IS NULL`,
		s.table("messages"), s.assignments(strings.Split(messageColList, ", ")), s.ph(len(args)))
	_, err := s.db.ExecContext(ctx, upd, args...)
	return err
}

func (s *Store) backfillOptOut(ctx context.Context, id, payload string) error {
	var optout store.OptOutRecord
	if err := json.Unmarshal([]byte(payload), &optout); err != nil {
		return err
	}
	q := fmt.Sprintf(`UPDATE %s SET recipient_key=%s WHERE id=%s AND recipient_key IS NULL`,
		s.table("optouts"), s.ph(1), s.ph(2))
	_, err := s.db.ExecContext(ctx, q, phone.RecipientForms(optout.Recipient)[0], id)
	return err
}

func (s *Store) assignments(columns []string) string {
	assignments := make([]string, 0, len(columns))
	for i, col := range columns {
		assignments = append(assignments, col+"="+s.ph(i+1))
	}
	return strings.Join(assignments, ",")
}

func (s *Store) upsertValues(ctx context.Context, base string, cols []string, vals []any) error {
	tbl := s.table(base)
	q := s.insertStatement(tbl, cols)
	assign := make([]string, 0, len(cols)-1)
	if s.opts.Dialect == DialectMySQL {
		for _, c := range cols[1:] {
			assign = append(assign, c+"=VALUES("+c+")")
		}
		q += " ON DUPLICATE KEY UPDATE "
	} else {
		for _, c := range cols[1:] {
			assign = append(assign, c+"=excluded."+c)
		}
		q += " ON CONFLICT (id) DO UPDATE SET "
	}
	_, err := s.db.ExecContext(ctx, q+strings.Join(assign, ","), vals...)
	return err
}

func (s *Store) insertStatement(table string, cols []string) string {
	ph := make([]string, len(cols))
	for i := range cols {
		ph[i] = s.ph(i + 1)
	}
	return fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`, table, strings.Join(cols, ","), strings.Join(ph, ","))
}

var messageColumns = strings.Split("id, tenant_id, "+messageColList+", payload", ", ")

func messageValues(m *store.Message) ([]any, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	vals := append([]any{m.TenantID + "::" + m.ID, m.TenantID}, messageArgs(m)...)
	return append(vals, string(raw)), nil
}

// DiscoverTables lists tables visible in the connected database.
func (s *Store) DiscoverTables(ctx context.Context) ([]string, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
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
	if err := s.ready(); err != nil {
		return err
	}
	if m == nil {
		return fmt.Errorf("message is nil")
	}
	vals, err := messageValues(m)
	if err != nil {
		return err
	}
	return s.upsertValues(ctx, "messages", messageColumns, vals)
}

// InsertMessage persists a delivery reservation without replacing an existing row.
func (s *Store) InsertMessage(ctx context.Context, m *store.Message) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	if m == nil {
		return false, fmt.Errorf("message is nil")
	}
	vals, err := messageValues(m)
	if err != nil {
		return false, err
	}
	q := s.insertStatement(s.table("messages"), messageColumns)
	if s.opts.Dialect != DialectMySQL {
		q += " ON CONFLICT (id) DO NOTHING"
	}
	result, err := s.db.ExecContext(ctx, q, vals...)
	if isMySQLError(err, 1062) {
		return false, nil
	}
	return rowChanged(result, err)
}

// UpdateMessageIfCurrent applies a state transition while the original status
// and schedule still match.
func (s *Store) UpdateMessageIfCurrent(ctx context.Context, before, after *store.Message) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	if before == nil || after == nil {
		return false, fmt.Errorf("before and after messages are required")
	}
	if before.ID != after.ID || before.TenantID != after.TenantID {
		return false, fmt.Errorf("message identity changed during update")
	}
	vals, err := messageValues(after)
	if err != nil {
		return false, err
	}
	columns := messageColumns[2:]
	args := append(vals[2:], vals[0], vals[1], string(before.Status), formatScheduledTime(before.ScheduledFor))
	first := len(columns) + 1
	q := fmt.Sprintf(`UPDATE %s SET %s WHERE id=%s AND tenant_id=%s AND status=%s AND scheduled_for=%s`,
		s.table("messages"), s.assignments(columns), s.ph(first), s.ph(first+1), s.ph(first+2), s.ph(first+3))
	result, err := s.db.ExecContext(ctx, q, args...)
	return rowChanged(result, err)
}

func rowChanged(result stdsql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *Store) GetMessage(ctx context.Context, tenantID, id string) (*store.Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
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
	if m.TenantID != tenantID || m.ID != id {
		return nil, store.ErrNotFound
	}
	return &m, nil
}

func (s *Store) GetMessageByIdempotencyKey(ctx context.Context, tenantID, key string) (*store.Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if key == "" {
		return nil, store.ErrNotFound
	}
	q := fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id=%s AND ref_key=%s ORDER BY created_at, id`, s.table("messages"), s.ph(1), s.ph(2))
	return s.findMessage(ctx, q, []any{tenantID, key}, func(m *store.Message) bool {
		return m.TenantID == tenantID && m.IdempotencyKey == key
	})
}

// GetProviderMessage locates a successful dispatch without scanning unrelated messages.
func (s *Store) GetProviderMessage(ctx context.Context, tenantID, provider, providerMsgID string) (*store.Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	q := fmt.Sprintf(`SELECT payload FROM %s WHERE provider_ref=%s AND tenant_id=%s`, s.table("messages"), s.ph(1), s.ph(2))
	return s.findMessage(ctx, q, []any{providerMsgID, tenantID}, func(m *store.Message) bool {
		return m.TenantID == tenantID && m.Provider == provider && m.ProviderMessageID == providerMsgID
	})
}

func (s *Store) findMessage(ctx context.Context, query string, args []any, match func(*store.Message) bool) (*store.Message, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		if match(m) {
			return m, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return nil, store.ErrNotFound
}

func scanMessage(rows *stdsql.Rows) (*store.Message, error) {
	var p string
	if err := rows.Scan(&p); err != nil {
		return nil, err
	}
	var m store.Message
	if err := json.Unmarshal([]byte(p), &m); err != nil {
		return nil, fmt.Errorf("decoding stored message: %w", err)
	}
	return &m, nil
}

func (s *Store) GetMessageByProviderID(ctx context.Context, providerMsgID string) (*store.Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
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
	} else if !errors.Is(err, stdsql.ErrNoRows) {
		return nil, err
	}
	// Slow path: legacy rows and fallback-attempt IDs stored only in the payload.
	return s.findMessage(ctx, "SELECT payload FROM "+s.table("messages"), nil, func(m *store.Message) bool {
		if m.ProviderMessageID == providerMsgID {
			return true
		}
		for _, a := range m.Attempts {
			if a.ProviderMessageID == providerMsgID {
				return true
			}
		}
		return false
	})
}

func (s *Store) ListMessages(ctx context.Context, f store.Filter) ([]*store.Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if err := checkFilter(f); err != nil {
		return nil, err
	}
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
		add("created_at>=%s", formatTime(*f.Since))
	}
	if f.DueBefore != nil {
		add("scheduled_for<>'' AND scheduled_for<=%s", formatTime(*f.DueBefore))
	}
	if f.ExcludeID != "" && f.TenantID != "" {
		add("id<>%s", f.TenantID+"::"+f.ExcludeID)
	}
	q := "SELECT payload FROM " + s.table("messages")
	if len(clauses) > 0 {
		q += " WHERE " + strings.Join(clauses, " AND ")
	}
	q += " ORDER BY created_at, id"
	if f.Limit > 0 {
		q += " LIMIT " + s.ph(len(args)+1)
		args = append(args, f.Limit)
		if f.Offset > 0 {
			q += " OFFSET " + s.ph(len(args)+1)
			args = append(args, f.Offset)
		}
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*store.Message, 0)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		if f.TenantID == "" || m.TenantID == f.TenantID {
			out = append(out, m)
		}
	}
	return out, rows.Err()
}

func (s *Store) SaveTemplate(ctx context.Context, t *store.Template) error {
	if err := s.ready(); err != nil {
		return err
	}
	if t == nil {
		return fmt.Errorf("template is nil")
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	table := s.table("templates")
	cols := []string{"id", "tenant_id", "ref_key", "payload"}
	args := []any{t.TenantID + "::" + t.Code, t.TenantID, t.Code, string(raw)}
	if s.opts.Dialect == DialectMySQL {
		// Legacy databases can compare keys case-insensitively. Match both
		// components byte-for-byte before updating an existing row.
		query := s.insertStatement(table, cols) + " ON DUPLICATE KEY UPDATE payload=IF(" +
			"BINARY tenant_id=BINARY VALUES(tenant_id) AND BINARY ref_key=BINARY VALUES(ref_key), VALUES(payload), payload)"
		result, err := s.db.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil || rows == 2 {
			return err
		}
		// Inserts and unchanged rows can report the same count. Verify the
		// stored identity to distinguish a rejected write.
		if _, err := s.GetTemplate(ctx, t.TenantID, t.Code); errors.Is(err, store.ErrNotFound) {
			return store.ErrTemplateConflict
		} else {
			return err
		}
	}
	query := s.insertStatement(table+" AS existing", cols) +
		" ON CONFLICT (id) DO UPDATE SET payload=excluded.payload" +
		" WHERE existing.tenant_id=excluded.tenant_id AND existing.ref_key=excluded.ref_key"
	changed, err := rowChanged(s.db.ExecContext(ctx, query, args...))
	if err == nil && !changed {
		return store.ErrTemplateConflict
	}
	return err
}

func (s *Store) GetTemplate(ctx context.Context, tenantID, code string) (*store.Template, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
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
	if t.TenantID != tenantID || t.Code != code {
		return nil, store.ErrNotFound
	}
	return &t, nil
}

func (s *Store) ListTemplates(ctx context.Context, tenantID string) ([]*store.Template, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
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
		if json.Unmarshal(b, &t) == nil && (tenantID == "" || t.TenantID == tenantID) {
			out = append(out, &t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, nil
}

func (s *Store) SaveOptOut(ctx context.Context, r *store.OptOutRecord) error {
	if err := s.ready(); err != nil {
		return err
	}
	if r == nil {
		return fmt.Errorf("opt-out record is nil")
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.upsertValues(ctx, "optouts",
		[]string{"id", "tenant_id", "ref_key", "recipient_key", "payload"},
		[]any{r.TenantID + "::" + r.ID, r.TenantID, r.Recipient, phone.RecipientForms(r.Recipient)[0], string(raw)})
}

func (s *Store) GetActiveOptOut(ctx context.Context, tenantID, recipient, channel string) (*store.OptOutRecord, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	list, err := s.ListOptOuts(ctx, tenantID, recipient)
	if err != nil {
		return nil, err
	}
	var specific *store.OptOutRecord
	for _, r := range list {
		if r.Active && r.Channel == "all" {
			return r, nil
		}
		if r.Active && r.Channel == channel {
			specific = r
		}
	}
	if specific != nil {
		return specific, nil
	}
	return nil, store.ErrNotFound
}

func (s *Store) ListOptOuts(ctx context.Context, tenantID, recipient string) ([]*store.OptOutRecord, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	var clauses []string
	var args []any
	canonical := phone.RecipientForms(recipient)[0]
	if tenantID != "" {
		clauses, args = append(clauses, "tenant_id="+s.ph(1)), append(args, tenantID)
	}
	if recipient != "" {
		clauses, args = append(clauses, "recipient_key="+s.ph(len(args)+1)), append(args, canonical)
	}
	where := strings.Join(clauses, " AND ")
	payloads, err := s.loadPayloads(ctx, "optouts", where, args...)
	if err != nil {
		return nil, err
	}
	out := make([]*store.OptOutRecord, 0, len(payloads))
	for _, b := range payloads {
		var r store.OptOutRecord
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("decoding opt-out record: %w", err)
		}
		if (tenantID == "" || r.TenantID == tenantID) &&
			(recipient == "" || phone.RecipientForms(r.Recipient)[0] == canonical) {
			out = append(out, &r)
		}
	}
	return out, nil
}

func (s *Store) SaveWebhookEvent(ctx context.Context, ev *store.WebhookEvent) error {
	if err := s.ready(); err != nil {
		return err
	}
	if ev == nil {
		return fmt.Errorf("webhook event is nil")
	}
	return s.upsertRow(ctx, "webhooks", ev.TenantID+"::"+ev.ID, ev.TenantID, ev.ExternalID, ev)
}

func (s *Store) AppendAudit(ctx context.Context, entry *store.AuditEntry) error {
	if err := s.ready(); err != nil {
		return err
	}
	if entry == nil {
		return fmt.Errorf("audit entry is nil")
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, seq, payload) VALUES (%s, %s, %s, %s)`,
		s.table("audit_log"), s.ph(1), s.ph(2), s.ph(3), s.ph(4))
	_, err = s.db.ExecContext(ctx, ins, entry.TenantID+"::"+entry.ID, entry.TenantID, entry.Sequence, string(raw))
	if isUniqueViolation(err) {
		return store.ErrAuditConflict
	}
	return err
}

func (s *Store) ListAudit(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if err := checkFilter(f); err != nil {
		return nil, err
	}
	tbl := s.table("audit_log")
	q := "SELECT payload FROM " + tbl
	var args []any
	if f.TenantID != "" {
		q += " WHERE tenant_id=" + s.ph(1)
		args = append(args, f.TenantID)
	}
	q += " ORDER BY seq, id"
	if f.Limit > 0 {
		q += " LIMIT " + s.ph(len(args)+1)
		args = append(args, f.Limit)
		if f.Offset > 0 {
			q += " OFFSET " + s.ph(len(args)+1)
			args = append(args, f.Offset)
		}
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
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
		if err := json.Unmarshal([]byte(p), &a); err != nil {
			return nil, fmt.Errorf("decoding audit entry: %w", err)
		}
		if f.TenantID == "" || a.TenantID == f.TenantID {
			out = append(out, &a)
		}
	}
	return out, rows.Err()
}

func (s *Store) LastAudit(ctx context.Context, tenantID string) (*store.AuditEntry, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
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
	if a.TenantID != tenantID {
		return nil, nil
	}
	return &a, nil
}
