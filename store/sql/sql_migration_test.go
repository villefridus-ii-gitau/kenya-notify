package sql_test

import (
	"context"
	stdsql "database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-notify/store/sql"
)

func TestLegacySchemaUpgradeAndIndexedQueries(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := stdsql.Open("sqlite", dsn) // driver auto-registered by importing store/sql
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	// Simulate the pre-index schema from earlier releases.
	_, err = raw.ExecContext(ctx, `CREATE TABLE kn_messages (id VARCHAR(128) PRIMARY KEY, tenant_id VARCHAR(128) NOT NULL, ref_key VARCHAR(255), payload TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	legacy := store.Message{
		ID: "msg_legacy", TenantID: "gck", IdempotencyKey: "idk-legacy",
		Recipient: "+254712345678", NormalizedPhone: "+254712345678",
		Channel: store.ChannelSMS, ActiveChannel: store.ChannelSMS,
		Category: store.CategoryTransactional, Status: store.StatusSent,
		ProviderMessageID: "ATX_legacy", Body: "legacy", CreatedAt: created, UpdatedAt: created,
	}
	payload, _ := json.Marshal(legacy)
	_, err = raw.ExecContext(ctx, `INSERT INTO kn_messages (id, tenant_id, ref_key, payload) VALUES (?, ?, ?, ?)`,
		"gck::msg_legacy", "gck", "idk-legacy", string(payload))
	if err != nil {
		t.Fatal(err)
	}

	_, err = raw.ExecContext(ctx, `CREATE TABLE kn_optouts (id VARCHAR(128) PRIMARY KEY, tenant_id VARCHAR(128) NOT NULL, ref_key VARCHAR(255), payload TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	optout := store.OptOutRecord{ID: "opt_legacy", TenantID: "gck", Recipient: "(0712) 345-678", Channel: "all", Active: true}
	optoutJSON, _ := json.Marshal(optout)
	if _, err := raw.ExecContext(ctx, `INSERT INTO kn_optouts (id, tenant_id, ref_key, payload) VALUES (?, ?, ?, ?)`,
		"gck::opt_legacy", "gck", optout.Recipient, string(optoutJSON)); err != nil {
		t.Fatal(err)
	}

	st, err := sqlstore.Open("sqlite3", dsn, sqlstore.Options{}) // alias accepted
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate legacy schema: %v", err)
	}
	if err := st.Migrate(ctx); err != nil { // idempotent re-migration
		t.Fatalf("second Migrate: %v", err)
	}
	if got, err := st.GetActiveOptOut(ctx, "gck", "+254712345678", "sms"); err != nil || got.ID != optout.ID {
		t.Fatalf("legacy opt-out lookup: %+v %v", got, err)
	}

	var status, recipient, createdAt string
	if err := raw.QueryRowContext(ctx, `SELECT status, recipient, created_at FROM kn_messages WHERE id='gck::msg_legacy'`).Scan(&status, &recipient, &createdAt); err != nil {
		t.Fatalf("columns not backfilled: %v", err)
	}
	if status != "sent" || recipient != "+254712345678" || createdAt == "" {
		t.Fatalf("unexpected backfill: status=%s recipient=%s created=%s", status, recipient, createdAt)
	}

	if got, err := st.GetMessageByProviderID(ctx, "ATX_legacy"); err != nil || got.ID != "msg_legacy" {
		t.Fatalf("provider lookup: %+v %v", got, err)
	}
	if got, err := st.GetMessageByIdempotencyKey(ctx, "gck", "idk-legacy"); err != nil || got.ID != "msg_legacy" {
		t.Fatalf("idempotency lookup: %+v %v", got, err)
	}
	since := created.Add(-time.Hour)
	list, err := st.ListMessages(ctx, store.Filter{
		TenantID: "gck", Status: store.StatusSent, Recipient: "+254712345678",
		Channel: store.ChannelSMS, Since: &since, Limit: 5,
	})
	if err != nil || len(list) != 1 || list[0].ID != "msg_legacy" {
		t.Fatalf("filtered list: %+v %v", list, err)
	}
	list, err = st.ListMessages(ctx, store.Filter{TenantID: "gck", Status: store.StatusFailed})
	if err != nil || len(list) != 0 {
		t.Fatalf("status filter: %+v %v", list, err)
	}
}

func TestSharedDBDialectAutoDetection(t *testing.T) {
	db, err := stdsql.Open("sqlite", filepath.Join(t.TempDir(), "auto.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st, err := sqlstore.NewFromStdDB(db, sqlstore.Options{}) // no dialect supplied
	if err != nil {
		t.Fatal(err)
	}
	if got := st.DriverInfo(); got == "" || !strings.Contains(got, "sqlite") {
		t.Fatalf("expected auto-detected sqlite dialect, got %q", got)
	}
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Shared DB is never closed by the store.
	if err := db.Ping(); err != nil {
		t.Fatalf("caller DB was closed: %v", err)
	}
}

func TestInvalidDSNDoesNotAppearInConnectionError(t *testing.T) {
	_, err := sqlstore.OpenContext(context.Background(), "postgres", "postgres://user:fixture-password@[broken", sqlstore.Options{})
	if err == nil || strings.Contains(err.Error(), "fixture-password") {
		t.Fatalf("expected an error with no DSN credentials, got %v", err)
	}
}
