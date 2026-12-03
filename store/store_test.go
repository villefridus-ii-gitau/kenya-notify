package store_test

import (
	"context"
	stdsql "database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/store"
	"github.com/villefridus-ii-gitau/kenya-notify/store/nosql"
	sqlstore "github.com/villefridus-ii-gitau/kenya-notify/store/sql"
	_ "github.com/villefridus-ii-gitau/kenya-notify/store/sql/drivers"
)

func runStoreSuite(t *testing.T, st store.Store) {
	t.Helper()
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate (%s): %v", st.DriverInfo(), err)
	}
	now := time.Now().UTC()

	msg := &store.Message{
		ID: "msg_1", TenantID: "gck", IdempotencyKey: "idk-1",
		Recipient: "+254712345678", NormalizedPhone: "+254712345678",
		Channel: store.ChannelSMS, ActiveChannel: store.ChannelSMS,
		Category: store.CategoryTransactional, Locale: "en",
		Body: "OTP is 123456", Status: store.StatusSent, Provider: "africastalking",
		ProviderMessageID: "ATXid_1", CreatedAt: now, UpdatedAt: now,
	}
	if err := st.SaveMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetMessageByIdempotencyKey(ctx, "gck", "idk-1"); err != nil || got.ID != "msg_1" {
		t.Fatalf("GetMessageByIdempotencyKey: %+v err=%v", got, err)
	}
	if got, err := st.GetMessageByProviderID(ctx, "ATXid_1"); err != nil || got.ID != "msg_1" {
		t.Fatalf("GetMessageByProviderID: %+v err=%v", got, err)
	}

	if err := st.SaveTemplate(ctx, &store.Template{
		ID: "tpl_1", TenantID: "gck", Code: "otp", Category: store.CategoryTransactional,
		Bodies: map[string]string{"en": "OTP {{.code}}", "sw": "Nambari {{.code}}"}, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if tpls, err := st.ListTemplates(ctx, "gck"); err != nil || len(tpls) != 1 {
		t.Fatalf("ListTemplates: %d err=%v", len(tpls), err)
	}

	if err := st.SaveOptOut(ctx, &store.OptOutRecord{
		ID: "opt_1", TenantID: "gck", Recipient: "+254712345678", Channel: "sms", Active: true, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if o, err := st.GetActiveOptOut(ctx, "gck", "+254712345678", "sms"); err != nil || o.ID != "opt_1" {
		t.Fatalf("GetActiveOptOut: %+v err=%v", o, err)
	}

	if err := st.AppendAudit(ctx, &store.AuditEntry{
		Sequence: 1, ID: "aud_1", TenantID: "gck", Timestamp: now,
		ActorID: "sys", Action: "message.sent", ResourceType: "message", ResourceID: "msg_1", Outcome: "ok",
	}); err != nil {
		t.Fatal(err)
	}
	if last, err := st.LastAudit(ctx, "gck"); err != nil || last == nil || last.Sequence != 1 {
		t.Fatalf("LastAudit: %+v err=%v", last, err)
	}
}

func TestStoreAcrossSharedDedicatedSplitAndNoSQL(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Memory NoSQL
	runStoreSuite(t, nosql.NewMemoryStore())

	// 2. Shared Host SQLite DB preserving existing host tables
	hostDB, err := stdsql.Open("sqlite", filepath.Join(tmp, "shared_app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer hostDB.Close()
	if _, err := hostDB.ExecContext(ctx, `CREATE TABLE users (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	shared, err := sqlstore.NewFromStdDB(hostDB, sqlstore.Options{Dialect: sqlstore.DialectSQLite, TablePrefix: "kn_"})
	if err != nil {
		t.Fatal(err)
	}
	runStoreSuite(t, shared)
	tables, err := shared.DiscoverTables(ctx)
	if err != nil || len(tables) != 6 {
		t.Fatalf("expected 6 tables (users + 5 kn_*), got %v err=%v", tables, err)
	}

	// 3. Dedicated + Split Audit DB
	ded, err := sqlstore.Open(sqlstore.DialectSQLite, filepath.Join(tmp, "ded.db"), sqlstore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer ded.Close()
	aud, err := sqlstore.Open(sqlstore.DialectSQLite, filepath.Join(tmp, "audit.db"), sqlstore.Options{TablePrefix: "audit_"})
	if err != nil {
		t.Fatal(err)
	}
	defer aud.Close()
	split := &store.SplitStore{Primary: ded, Audit: aud}
	runStoreSuite(t, split)
}
