package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/kenya-notify/kenya-notify/api"
	"github.com/kenya-notify/kenya-notify/engine"
	"github.com/kenya-notify/kenya-notify/notify"
	"github.com/kenya-notify/kenya-notify/phone"
	"github.com/kenya-notify/kenya-notify/provider"
	"github.com/kenya-notify/kenya-notify/routes"
	"github.com/kenya-notify/kenya-notify/store"
	sqlstore "github.com/kenya-notify/kenya-notify/store/sql"
	_ "github.com/kenya-notify/kenya-notify/store/sql/drivers"
	"github.com/kenya-notify/kenya-notify/verify"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "routes":
		fs := flag.NewFlagSet("routes", flag.ExitOnError)
		cat := fs.String("category", "all", "Route category (all, system, messages, templates, optouts, webhooks, audit)")
		_ = fs.Parse(os.Args[2:])
		list, err := routes.ResolvePredefined(*cat)
		must(err)
		printJSON(list)

	case "normalize":
		fs := flag.NewFlagSet("normalize", flag.ExitOnError)
		num := fs.String("phone", "", "Kenyan phone number")
		_ = fs.Parse(os.Args[2:])
		e164, msisdn, car, err := phone.Normalize(*num)
		must(err)
		printJSON(map[string]any{"e164": e164, "msisdn": msisdn, "carrier": car, "masked": phone.Mask(e164)})

	case "providers":
		fs := flag.NewFlagSet("providers", flag.ExitOnError)
		channel := fs.String("channel", "all", "Filter by channel (sms, whatsapp, email)")
		_ = fs.Parse(os.Args[2:])
		list := provider.Catalog()
		if *channel != "all" {
			var filtered []provider.CatalogEntry
			for _, e := range list {
				if string(e.Channel) == *channel {
					filtered = append(filtered, e)
				}
			}
			list = filtered
		}
		printJSON(list)

	case "migrate":
		fs := flag.NewFlagSet("migrate", flag.ExitOnError)
		dialect := fs.String("db-dialect", "sqlite", "SQL dialect")
		dsn := fs.String("db-dsn", "notify.db", "Database DSN")
		prefix := fs.String("table-prefix", "kn_", "Table prefix")
		schema := fs.String("db-schema", "", "Optional SQL schema")
		_ = fs.Parse(os.Args[2:])
		h := openHub(*dialect, *dsn, *prefix, *schema)
		defer h.Close()
		fmt.Printf("Migrated Kenya Notify tables cleanly (%s)\n", h.Store.DriverInfo())

	case "send":
		fs := flag.NewFlagSet("send", flag.ExitOnError)
		dialect := fs.String("db-dialect", "memory", "DB dialect")
		dsn := fs.String("db-dsn", "", "Database DSN")
		prefix := fs.String("table-prefix", "kn_", "Table prefix")
		tenant := fs.String("tenant", "default", "Tenant ID")
		to := fs.String("to", "", "Recipient")
		ch := fs.String("channel", "sms", "Channel (sms, whatsapp, email, push)")
		body := fs.String("body", "", "Message body")
		_ = fs.Parse(os.Args[2:])
		h := openHub(*dialect, *dsn, *prefix, "")
		defer h.Close()
		msg, err := h.Engine.Send(context.Background(), engine.SendRequest{
			TenantID: *tenant, Recipient: *to, Channel: store.Channel(*ch), Body: *body,
		})
		must(err)
		printJSON(msg)

	case "verify-audit":
		fs := flag.NewFlagSet("verify-audit", flag.ExitOnError)
		dialect := fs.String("db-dialect", "sqlite", "Database dialect")
		dsn := fs.String("db-dsn", "", "Database DSN")
		prefix := fs.String("table-prefix", "kn_", "Table prefix")
		tenant := fs.String("tenant", "default", "Tenant ID")
		_ = fs.Parse(os.Args[2:])
		h := openHub(*dialect, *dsn, *prefix, "")
		defer h.Close()
		ver, err := h.Audit.VerifyChain(context.Background(), *tenant)
		must(err)
		printJSON(ver)
		if !ver.Valid {
			os.Exit(2)
		}

	case "verify":
		fs := flag.NewFlagSet("verify", flag.ExitOnError)
		dialect := fs.String("db-dialect", "sqlite", "Database dialect")
		dsn := fs.String("db-dsn", "", "Database DSN")
		prefix := fs.String("table-prefix", "kn_", "Table prefix")
		baseURL := fs.String("base-url", "", "Optional running server URL")
		tenant := fs.String("tenant", "cli-verify", "Tenant ID")
		asJSON := fs.Bool("json", false, "Print JSON")
		_ = fs.Parse(os.Args[2:])
		h := openHub(*dialect, *dsn, *prefix, "")
		defer h.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		rep, err := verify.NewRunner(verify.Options{
			BaseURL: *baseURL, Handler: api.NewServer(h), Hub: h, TenantID: *tenant,
		}).RunAll(ctx)
		must(err)
		if *asJSON {
			printJSON(rep)
		} else {
			fmt.Print(rep.FormatText())
		}
		if !rep.Passed {
			os.Exit(2)
		}

	case "serve":
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		addr := fs.String("addr", ":8092", "HTTP listen address")
		dialect := fs.String("db-dialect", "sqlite", "Database dialect")
		dsn := fs.String("db-dsn", "", "Database DSN")
		prefix := fs.String("table-prefix", "kn_", "Table prefix")
		schema := fs.String("db-schema", "", "Optional SQL schema")
		_ = fs.Parse(os.Args[2:])
		h := openHub(*dialect, *dsn, *prefix, *schema)
		defer h.Close()
		fmt.Printf("kenya-notify listening on http://localhost%s (store=%s)\n", *addr, h.Store.DriverInfo())
		must(http.ListenAndServe(*addr, api.NewServer(h)))

	default:
		printUsage()
		os.Exit(1)
	}
}

func openHub(dialect, dsn, prefix, schema string) *notify.NotifyHub {
	cfg := notify.Config{
		TablePrefix: prefix, SchemaName: schema, AutoMigrate: true, SeedDefaultTemplates: true,
	}
	if dialect != "memory" && dsn != "" {
		cfg.Dialect = sqlstore.Dialect(dialect)
		cfg.DSN = dsn
	}
	h, err := notify.New(cfg)
	must(err)
	return h
}

func printJSON(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`kenya-notify — Kenya Multi-Channel Notification SDK CLI

Usage:
  kenya-notify routes [--category all|system|messages|templates|optouts|webhooks|audit]
  kenya-notify providers [--channel all|sms|whatsapp|email]
  kenya-notify normalize --phone 0712345678
  kenya-notify migrate --db-dialect sqlite --db-dsn notify.db --table-prefix kn_
  kenya-notify send --to 0712345678 --channel sms --body "Hello from Kenya Notify"
  kenya-notify verify-audit --db-dialect sqlite --db-dsn notify.db --tenant gck
  kenya-notify verify [--db-dialect sqlite --db-dsn notify.db] [--base-url http://localhost:8092]
  kenya-notify serve --addr :8092 [--db-dialect sqlite --db-dsn notify.db]`)
}
