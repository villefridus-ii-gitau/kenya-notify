package main

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"os"
	"path/filepath"

	sdk "github.com/kenya-notify/kenya-notify/sdk/go"
	sqlstore "github.com/kenya-notify/kenya-notify/store/sql"
	_ "github.com/kenya-notify/kenya-notify/store/sql/drivers"
)

func main() {
	tmp, _ := os.MkdirTemp("", "kn-shared-*")
	defer os.RemoveAll(tmp)

	hostDB, err := stdsql.Open("sqlite", filepath.Join(tmp, "app.db"))
	if err != nil {
		panic(err)
	}
	defer hostDB.Close()

	_, err = hostDB.Exec(`CREATE TABLE patients (id TEXT PRIMARY KEY, name TEXT, phone TEXT);
		INSERT INTO patients VALUES ('P100', 'Jane Wanjiku', '0712345678');`)
	if err != nil {
		panic(err)
	}

	hub, err := sdk.NewHub(sdk.Config{
		SharedSQLDB:          hostDB,
		Dialect:              sdk.DialectSQLite,
		TablePrefix:          "kn_",
		AutoMigrate:          true,
		SeedDefaultTemplates: true,
		SeedTenantID:         "gck",
	})
	if err != nil {
		panic(err)
	}
	defer hub.Close()

	msg, err := hub.Engine.Send(context.Background(), sdk.SendRequest{
		TenantID:     "gck",
		Recipient:    "0712345678",
		Channel:      sdk.ChannelSMS,
		Locale:       "sw",
		TemplateCode: "otp_verify",
		Vars:         map[string]any{"code": "558811"},
	})
	if err != nil {
		panic(err)
	}

	tables, _ := hub.Store.(*sqlstore.Store).DiscoverTables(context.Background())
	fmt.Printf("1. Shared DB tables (%d): %v\n", len(tables), tables)
	fmt.Printf("2. Delivered SMS id=%s phone=%s (%s) status=%s\n", msg.ID, msg.NormalizedPhone, msg.Carrier, msg.Status)
}
