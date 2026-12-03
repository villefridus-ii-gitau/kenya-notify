package main

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"os"
	"path/filepath"

	sdk "github.com/villefridus-ii-gitau/kenya-notify/sdk/go"
	_ "github.com/villefridus-ii-gitau/kenya-notify/store/sql/drivers"
)

func main() {
	tmp, _ := os.MkdirTemp("", "kn-split-*")
	defer os.RemoveAll(tmp)

	notifyDB := filepath.Join(tmp, "notify.db")
	auditDB := filepath.Join(tmp, "audit.db")

	hub, err := sdk.NewHub(sdk.Config{
		Dialect:              sdk.DialectSQLite,
		DSN:                  notifyDB,
		TablePrefix:          "kn_",
		AuditDBDialect:       sdk.DialectSQLite,
		AuditDBDSN:           auditDB,
		AutoMigrate:          true,
		SeedDefaultTemplates: true,
		SeedTenantID:         "gck",
	})
	if err != nil {
		panic(err)
	}
	defer hub.Close()

	ctx := context.Background()
	_, _ = hub.Engine.Send(ctx, sdk.SendRequest{
		TenantID: "gck", Recipient: "0722334455", Channel: sdk.ChannelSMS, Body: "Isolated audit test",
	})

	okVer, _ := hub.Audit.VerifyChain(ctx, "gck")
	fmt.Printf("1. Store driver: %s\n", hub.Store.DriverInfo())
	fmt.Printf("2. Audit chain before tamper: valid=%v entries=%d head=%.12s\n", okVer.Valid, okVer.EntryCount, okVer.HeadHash)

	rawAud, _ := stdsql.Open("sqlite", auditDB)
	defer rawAud.Close()
	_, _ = rawAud.Exec(`UPDATE audit_audit_log SET payload = replace(payload, 'message.sent', 'forged') WHERE seq = 1`)

	badVer, _ := hub.Audit.VerifyChain(ctx, "gck")
	fmt.Printf("3. Audit chain after SQL tamper: valid=%v brokenAtSeq=%d reason=%s\n", badVer.Valid, badVer.BrokenAtSequence, badVer.Reason)
}
