# Using Kenya Notify as a Go package

The module root is an importable package: `github.com/kenya-notify/kenya-notify`.
No configuration is needed for the common helpers, and `New()` gives you a
ready-to-use client backed by an in-memory store and sandbox providers.

```go
import kenyanotify "github.com/kenya-notify/kenya-notify"

func main() {
    // Stateless helpers — no client, no database.
    p, err := kenyanotify.Normalize("0712345678")
    // p.E164 == "+254712345678", p.Carrier == "safaricom"

    segments, encoding, cost := kenyanotify.SMSSegments(p.E164)
    _ = segments; _ = encoding; _ = cost

    if kenyanotify.InQuietHours(time.Now()) {
        next := kenyanotify.NextWindow(time.Now()) // 07:00 EAT
        _ = next
    }

    if ok, keyword := kenyanotify.IsStop("TOKA!"); ok {
        _ = keyword
    }

    // One-line send (process-wide in-memory client).
    msg, err := kenyanotify.Send(context.Background(), "0712345678", "Hello")
    _ = msg; _ = err
}
```

## Long-lived application client

```go
c, err := kenyanotify.New(
    kenyanotify.WithSQL("sqlite", "./notify.db"),       // or WithSharedDB(hostDB)
    kenyanotify.WithTemplates("my-tenant"),             // seeded en/sw templates
    kenyanotify.WithProvider(provider.NewAfricasTalkingSMS(provider.AfricasTalkingConfig{
        Username: "sandbox", APIKey: os.Getenv("AT_KEY"), SenderID: "GCK",
    })),
    kenyanotify.WithRateLimit(30),                      // per recipient/hour
    kenyanotify.WithWebhookSecrets(kenyanotify.WebhookSecrets{
        WhatsAppAppSecret: os.Getenv("WA_SECRET"),
        GenericSecret:     os.Getenv("WEBHOOK_SECRET"),
    }),
)
if err != nil { log.Fatal(err) }
defer c.Close()

msg, err := c.Send(ctx, kenyanotify.SendOptions{
    Tenant: "my-tenant", To: "0712345678",
    Template: "otp_verify", Vars: map[string]any{"code": "481920"},
    Channel: kenyanotify.ChannelSMS,
    Fallback: []kenyanotify.Channel{kenyanotify.ChannelWhatsApp},
    IdempotencyKey: "order-9821",
})
```

Mount the same HTTP API into an existing server:

```go
mux := http.NewServeMux()
_ = c.Mount(mux, "/api/notify") // or c.Handler() as a plain http.Handler
```

Use `c.Hub()` when you need the full orchestrator (`Hub.Engine`, `Hub.Audit`,
`Hub.Guard`, `Hub.Templates`, `Hub.Store`). Types such as `Message`, `Channel`,
`Category`, `OptOutRecord` and `SendOptions` are aliased at the root, so most
programs never need to import subpackages. `sdk/go` mirrors the same helpers.

## Security defaults

- Webhook HMAC secrets are enforced in constant time; an unset secret fails
  closed for WhatsApp. Africa's Talking and generic webhooks accept the
  `X-Kenya-Notify-Signature: sha256=...` header when a secret is configured.
- WhatsApp's GET challenge requires `hub.verify_token` when configured.
- All request bodies are capped (default 1 MiB) and upstream error bodies are
  redacted, collapsed and truncated before being returned or stored.
- Delivery reports cannot cross tenant boundaries: a provider message ID from
  tenant A cannot mutate tenant B's message.
- Audit details are deeply redacted (normalized key matching catches
  `API-Key`, `apiKey`, `api_key`); JWTs, bearer tokens, KRA PINs and Kenyan
  IDs are masked inline.
- Idempotency lookups are serialized per key and store failures fail closed;
  rate-limit store failures also fail closed rather than allowing a burst.
- IDs use `crypto/rand` with a safe process-local fallback.

## Performance and portability notes

- SQL stores push tenant/status/recipient/channel/category/time filters into
  indexed columns; provider-ID and idempotency lookups are indexed. Legacy
  payload-only databases are upgraded automatically by `Migrate`.
- NoSQL adapters use small index collections for O(1) idempotency, provider-ID,
  opt-out and audit-head lookups; no full-log scan per audit append.
- PostgreSQL, MySQL/MariaDB and SQLite drivers are registered automatically;
  dialect aliases (`postgresql`, `mariadb`, `sqlite3`, `mssql`) are accepted,
  and `WithSharedDB` auto-detects the dialect from the driver.
- `go 1.26` minimum; the module builds and tests with `-race` and has no CGO
  requirement for SQLite.
