package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/villefridus-ii-gitau/kenya-notify/api"
	"github.com/villefridus-ii-gitau/kenya-notify/audit"
	"github.com/villefridus-ii-gitau/kenya-notify/engine"
	"github.com/villefridus-ii-gitau/kenya-notify/notify"
	"github.com/villefridus-ii-gitau/kenya-notify/phone"
	"github.com/villefridus-ii-gitau/kenya-notify/provider"
	"github.com/villefridus-ii-gitau/kenya-notify/routes"
	"github.com/villefridus-ii-gitau/kenya-notify/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-notify/store/sql"
	_ "github.com/villefridus-ii-gitau/kenya-notify/store/sql/drivers"
	"github.com/villefridus-ii-gitau/kenya-notify/verify"
)

// version is stamped into release binaries by CI via
// -ldflags "-X main.version=vX.Y.Z" (see .github/workflows/release.yml).
// Local builds report "dev".
var version = "dev"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "version", "-version", "--version":
		fmt.Printf("kenya-notify %s\n", version)
		return
	case "routes":
		fs := flag.NewFlagSet("routes", flag.ExitOnError)
		cat := fs.String("category", "all", "Route category (all, system, messages, templates, optouts, webhooks, audit)")
		_ = fs.Parse(os.Args[2:])
		mustNoArgs(fs)
		list, err := routes.ResolvePredefined(*cat)
		must(err)
		printJSON(list)

	case "normalize":
		fs := flag.NewFlagSet("normalize", flag.ExitOnError)
		num := fs.String("phone", "", "Kenyan phone number")
		_ = fs.Parse(os.Args[2:])
		mustNoArgs(fs)
		e164, msisdn, car, err := phone.Normalize(*num)
		must(err)
		printJSON(map[string]any{"e164": e164, "msisdn": msisdn, "carrier": car, "masked": phone.Mask(e164)})

	case "providers":
		fs := flag.NewFlagSet("providers", flag.ExitOnError)
		channel := fs.String("channel", "all", "Filter by channel (sms, whatsapp, email, push)")
		_ = fs.Parse(os.Args[2:])
		mustNoArgs(fs)
		ch := strings.ToLower(strings.TrimSpace(*channel))
		switch ch {
		case "all", "sms", "whatsapp", "email", "push":
		default:
			if hint := provider.SuggestNearest(ch, []string{"all", "sms", "whatsapp", "email", "push"}); hint != "" {
				must(fmt.Errorf("--channel %q is not valid; did you mean %q? (valid: all, sms, whatsapp, email, push)", *channel, hint))
			}
			must(fmt.Errorf("--channel %q is not valid (valid: all, sms, whatsapp, email, push)", *channel))
		}
		list := provider.Catalog()
		if ch != "all" {
			var filtered []provider.CatalogEntry
			for _, e := range list {
				if string(e.Channel) == ch {
					filtered = append(filtered, e)
				}
			}
			list = filtered
		}
		printJSON(list)

	case "migrate":
		fs := flag.NewFlagSet("migrate", flag.ExitOnError)
		dialect := fs.String("db-dialect", "sqlite", "SQL dialect")
		dsn := fs.String("db-dsn", databaseDSN("notify.db"), "Database DSN")
		prefix := fs.String("table-prefix", "kn_", "Table prefix")
		schema := fs.String("db-schema", "", "Optional SQL schema")
		_ = fs.Parse(os.Args[2:])
		mustNoArgs(fs)
		st := openSQLStore(*dialect, *dsn, *prefix, *schema)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err := st.Migrate(ctx)
		stop()
		must(errors.Join(err, st.Close()))
		fmt.Printf("Migrated Kenya Notify tables (%s)\n", st.DriverInfo())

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
		mustNoArgs(fs)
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
		dsn := fs.String("db-dsn", databaseDSN("notify.db"), "Database DSN")
		prefix := fs.String("table-prefix", "kn_", "Table prefix")
		schema := fs.String("db-schema", "", "Optional SQL schema")
		tenant := fs.String("tenant", "default", "Tenant ID")
		_ = fs.Parse(os.Args[2:])
		mustNoArgs(fs)
		st := openSQLStore(*dialect, *dsn, *prefix, *schema)
		ver, err := audit.NewLogger(st).VerifyChain(context.Background(), *tenant)
		must(errors.Join(err, st.Close()))
		printJSON(ver)
		if !ver.Valid {
			os.Exit(2)
		}

	case "verify":
		fs := flag.NewFlagSet("verify", flag.ExitOnError)
		dialect := fs.String("db-dialect", "memory", "Database dialect")
		dsn := fs.String("db-dsn", "", "Sandbox database DSN")
		prefix := fs.String("table-prefix", "kn_", "Table prefix")
		baseURL := fs.String("base-url", "", "Running server URL for read-only checks")
		tenant := fs.String("tenant", "cli-verify", "Tenant ID")
		asJSON := fs.Bool("json", false, "Print JSON")
		_ = fs.Parse(os.Args[2:])
		mustNoArgs(fs)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		opts := verify.Options{BaseURL: *baseURL, TenantID: *tenant, BearerToken: os.Getenv("KENYA_NOTIFY_API_TOKEN")}
		if *baseURL == "" {
			h := openHub(*dialect, *dsn, *prefix, "")
			defer h.Close()
			h.WebhookSecrets = notify.WebhookSecrets{TenantID: *tenant, AfricasTalkingSecret: rand.Text()}
			opts.Hub, opts.Handler = h, api.NewServer(h)
		}
		rep, err := verify.NewRunner(opts).RunAll(ctx)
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
		addr := fs.String("addr", "127.0.0.1:8092", "HTTP listen address")
		dialect := fs.String("db-dialect", "memory", "Database dialect")
		dsn := fs.String("db-dsn", os.Getenv("KENYA_NOTIFY_DB_DSN"), "Database DSN")
		prefix := fs.String("table-prefix", "kn_", "Table prefix")
		schema := fs.String("db-schema", "", "Optional SQL schema")
		_ = fs.Parse(os.Args[2:])
		mustNoArgs(fs)
		token := strings.TrimSpace(os.Getenv("KENYA_NOTIFY_API_TOKEN"))
		must(validateListenAddress(*addr, token))
		h := openHub(*dialect, *dsn, *prefix, *schema)
		h.HTTPBearerToken = token
		h.WebhookSecrets = notify.WebhookSecrets{
			TenantID:             os.Getenv("KENYA_NOTIFY_WEBHOOK_TENANT"),
			WhatsAppAppSecret:    os.Getenv("KENYA_NOTIFY_WHATSAPP_APP_SECRET"),
			WhatsAppVerifyToken:  os.Getenv("KENYA_NOTIFY_WHATSAPP_VERIFY_TOKEN"),
			AfricasTalkingSecret: os.Getenv("KENYA_NOTIFY_AFRICAS_TALKING_SECRET"),
			GenericSecret:        os.Getenv("KENYA_NOTIFY_GENERIC_WEBHOOK_SECRET"),
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err := serve(ctx, *addr, h)
		stop()
		must(errors.Join(err, h.Close()))

	default:
		cmd := os.Args[1]
		if hint := provider.SuggestNearest(cmd, cliCommands); hint != "" {
			fmt.Fprintf(os.Stderr, "error: unknown command %q; did you mean %q?\n\n", cmd, hint)
		} else {
			fmt.Fprintf(os.Stderr, "error: unknown command %q\n\n", cmd)
		}
		printUsage()
		os.Exit(1)
	}
}

var cliCommands = []string{"version", "routes", "normalize", "providers", "migrate", "send", "verify-audit", "verify", "serve"}

// mustNoArgs rejects stray positional arguments (e.g. "normalize 0712345678"
// without --phone): the flag package stops parsing at the first positional,
// so ignoring them would silently run with empty flag values.
func mustNoArgs(fs *flag.FlagSet) {
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "error: unexpected argument(s) %s for %q (flags must be given as --name value; run with -h for usage)\n", strings.Join(fs.Args(), " "), fs.Name())
		os.Exit(2)
	}
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, _ := netip.ParseAddr(host)
	return ip.Unmap().IsLoopback()
}

func validateListenAddress(addr, token string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen address must be host:port: %w", err)
	}
	if token == "" && !isLoopback(host) {
		return fmt.Errorf("KENYA_NOTIFY_API_TOKEN is required for a non-loopback listener")
	}
	return nil
}

func serve(ctx context.Context, addr string, hub *notify.NotifyHub) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	handler := api.NewServer(hub)
	srv := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      75 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host, _, err := net.SplitHostPort(r.Host)
			if err != nil {
				host = strings.Trim(r.Host, "[]")
			}
			if hub.HTTPBearerToken == "" && !isLoopback(host) {
				http.Error(w, "loopback host required", http.StatusForbidden)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
			defer cancel()
			handler.ServeHTTP(w, r.WithContext(ctx))
		}),
	}
	fmt.Printf("kenya-notify sandbox listening at http://%s (store=%s)\n", listener.Addr(), hub.Store.DriverInfo())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := srv.Shutdown(drain); err != nil {
			_ = srv.Close()
			return err
		}
		return nil
	}
}

func openHub(dialect, dsn, prefix, schema string) *notify.NotifyHub {
	cfg := notify.Config{
		TablePrefix: prefix, SchemaName: schema, AutoMigrate: true, SeedDefaultTemplates: true,
	}
	if dialect == "memory" && dsn != "" {
		must(fmt.Errorf("select a SQL dialect when supplying a database DSN"))
	}
	if dialect != "memory" {
		if dsn == "" {
			must(fmt.Errorf("database DSN is required for %s", dialect))
		}
		cfg.Dialect = sqlstore.Dialect(dialect)
		cfg.DSN = dsn
	}
	h, err := notify.New(cfg)
	must(err)
	return h
}

func openSQLStore(dialect, dsn, prefix, schema string) *sqlstore.Store {
	if strings.TrimSpace(dsn) == "" {
		must(fmt.Errorf("database DSN is required"))
	}
	st, err := sqlstore.Open(sqlstore.Dialect(dialect), dsn, sqlstore.Options{TablePrefix: prefix, SchemaName: schema})
	must(err)
	return st
}

func databaseDSN(fallback string) string {
	if dsn := os.Getenv("KENYA_NOTIFY_DB_DSN"); dsn != "" {
		return dsn
	}
	return fallback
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
  kenya-notify version
  kenya-notify routes [--category all|system|messages|templates|optouts|webhooks|audit]
  kenya-notify providers [--channel all|sms|whatsapp|email]
  kenya-notify normalize --phone 0712345678
  kenya-notify migrate --db-dialect sqlite --db-dsn notify.db --table-prefix kn_
  kenya-notify send --to 0712345678 --channel sms --body "Hello from Kenya Notify"
  kenya-notify verify-audit --db-dialect sqlite --db-dsn notify.db --tenant gck
  kenya-notify verify [--db-dialect sqlite --db-dsn sandbox.db] [--base-url http://localhost:8092]
  kenya-notify serve [--addr 127.0.0.1:8092] [--db-dialect sqlite --db-dsn notify.db]`)
}
