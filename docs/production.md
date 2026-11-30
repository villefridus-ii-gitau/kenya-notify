# Production deployment

## Database and upgrades

Use PostgreSQL or MySQL for shared deployments. A persistent SQLite file is
suitable for a small deployment on one host. Mount its directory on durable
storage. Use a database and backups with encryption and restricted access.
Message history contains recipient addresses, message bodies and metadata.
Create a retention and deletion policy before storing real messages.

Set `KENYA_NOTIFY_DB_DSN` from your secret manager. Run migrations using a
database role with DDL permissions.

```bash
go build -trimpath -o bin/kenya-notify ./cli
./bin/kenya-notify migrate --db-dialect postgres
```

Pass the same prefix and schema used by the application. `--db-schema` is
available for PostgreSQL. Use `--table-prefix` with any supported database.
For an upgrade, back up the database and stop writers from the previous
version before migrating. The migration backfills message timestamps and
canonical opt-out keys and creates a unique audit sequence index. If existing audit sequences
conflict, verify the affected tenant's chain against the backup before
resuming writes. The migration can be rerun after a partial failure.

Use `kenyanotify.WithoutAutoMigrate()` with a provisioned database so the app
can run with a narrower database role. Seed default templates once if you use
them. For a separate audit database, provision the same tables with prefix
`audit_` and grant the runtime role read and append access to the audit table.
Keep a trusted copy of audit chain heads if you need to detect deletion of
entries from the end of the chain.

## Live providers and HTTP

Build your service using `NewSetup` with the providers you operate. The
bundled CLI's `send` and `serve` commands use sandbox transports.

```go
token := strings.TrimSpace(os.Getenv("KENYA_NOTIFY_API_TOKEN"))
if token == "" {
    log.Fatal("KENYA_NOTIFY_API_TOKEN is required")
}
startup, cancel := context.WithTimeout(appCtx, 15*time.Second)
defer cancel()
client, err := kenyanotify.NewSetupContext(startup, kenyanotify.SetupConfig{
    SMS: &kenyanotify.ProviderSetup{
        Name: "mobilesasa",
        Credentials: map[string]string{
            "api_key":   os.Getenv("SMS_API_KEY"),
            "sender_id": os.Getenv("SMS_SENDER_ID"),
        },
    },
    WebhookSecrets: kenyanotify.WebhookSecrets{
        GenericSecret: os.Getenv("KENYA_NOTIFY_GENERIC_WEBHOOK_SECRET"),
    },
}, kenyanotify.WithSQL("postgres", os.Getenv("KENYA_NOTIFY_DB_DSN")),
    kenyanotify.WithHTTPBearerToken(token), kenyanotify.WithoutAutoMigrate())
if err != nil {
    log.Fatal(err)
}
defer client.Close()
```

Mount the HTTP handler behind HTTPS, enforce request and connection timeouts,
and shut down the HTTP server before closing the client. Keep administrative
routes private. Treat the bearer as an administrative credential for the
entire hub. For tenant-scoped access, have your host authenticate callers
and authorize the tenant and operation before forwarding to a handler
configured with `WithTrustedHTTPMiddleware()`. The request's `tenant_id`
identifies a tenant within that trusted caller's scope.

Configure the enabled providers' callback secrets. The native Meta and
Africa's Talking endpoints are bound to `WebhookSecrets.TenantID`, which
defaults to `default`. Deploy separate bindings for separate provider accounts
and tenant scopes. Configure your callback adapter to sign the raw request
with the correct secret after authenticating the provider. See the signing
headers in the [HTTP API guide](api-and-cli.md#3-webhooks-delivery-reports-and-replies).

## Delivery and monitoring

- Run a worker periodically with `Engine.ProcessScheduled` or
  `POST /v1/messages/process-scheduled`. Each call checks up to 100 due
  messages. Track the age of the oldest due message and the number of blocked
  or failed messages.
- Assign each business event a stable `IdempotencyKey` within its tenant.
  Reuse it for the same request. A different request with that key returns
  `ErrIdempotencyConflict` in Go and HTTP 409. Existing records created
  before request fingerprints were stored retain their original replay
  behavior. SQL reserves the send or claims the scheduled row before
  contacting the provider.
- `sent` means the provider accepted the message. After a timeout or crash,
  a `sending` or `failed` record can represent an uncertain outcome. Check
  provider records before manually resending. A timeout followed by provider
  fallback can also result in delivery on both routes.
- Use `GET /health` for liveness. Use your database and provider monitoring
  for readiness and alerting. If you enforce a quota across replicas, apply it
  at the shared ingress or queue in addition to the library's per-recipient
  history check.
- Keep raw callback bodies, message content, bearer tokens and Meta
  verification query parameters out of proxy and application logs.

## Verify the release

Run the tests and vulnerability scanner using a patched Go release.

```bash
go mod verify
go vet ./...
go test -race ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
./bin/kenya-notify verify
```

The local verification command exercises mock sends in a sandbox. Use
`verify --base-url https://notify.example.com` to run the stateless HTTP
checks on a deployed service. Set `KENYA_NOTIFY_API_TOKEN` for its
administrative checks. Before routing traffic, verify a send, receipt and
opt-out using each configured provider's staging account or a recipient you
control.
