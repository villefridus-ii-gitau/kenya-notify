# Using Kenya Notify as a Go package

This guide shows the Go API in small pieces. If you want a step-by-step
tutorial first, read [getting started](getting-started.md).

Import the library once:

```go
import kenyanotify "github.com/villefridus-ii-gitau/kenya-notify"
```

## 1. Helpers you can use without any setup

These functions do not send anything and need no API keys.

```go
// Turn any Kenyan phone format into a standard one.
p, err := kenyanotify.Normalize("0712345678")
// p.E164 == "+254712345678", p.MSISDN == "254712345678", p.Carrier == "safaricom"

// Work out how many SMS parts a message needs and its estimated cost.
parts, encoding, costKES := kenyanotify.SMSSegments("Habari Karibu")

// Hide a phone number in logs.
safe := kenyanotify.Mask("0712345678") // 071****678

// Check Kenyan messaging rules.
isStop, keyword := kenyanotify.IsStop("TOKA")   // true, "TOKA"
quiet := kenyanotify.InQuietHours(time.Now())   // 19:00–07:00 East Africa Time
next := kenyanotify.NextWindow(time.Now())      // next 07:00 EAT
```

## 2. A client for a real application

There are three ways to make a client:

| Call | When to use it |
| --- | --- |
| `kenyanotify.Send(ctx, to, body)` | A quick demo. Uses a sandbox that sends nothing real. |
| `kenyanotify.QuickStart(cfg)` | **Recommended.** You supply a Meta key and choose SMS/email providers. Everything is set up for you. |
| `kenyanotify.New(options...)` | When you need custom databases, templates, rate limits or your own provider objects. |

### QuickStart

See [getting started](getting-started.md#4-choose-your-channels) for complete
examples. In short:

```go
client, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{
    MetaAPIKey: "EAAG...", PhoneNumberID: "123",
    SMSProvider: "textsms",
    SMSCredentials: map[string]string{"api_key": "...", "partner_id": "..."},
    EmailProvider: "sendgrid",
    EmailCredentials: map[string]string{"api_key": "...", "from": "me@example.co.ke"},
})
if err != nil { log.Fatal(err) }
defer client.Close()
```

If a credential is missing or belongs to a different provider, the error lists
every problem at once. Provider names tolerate typos and give hints.

### New (advanced)

```go
client, err := kenyanotify.New(
    kenyanotify.WithSQL("sqlite", "./notify.db"),   // persist messages on disk
    kenyanotify.WithTemplates("my-tenant"),         // seed English/Swahili templates
    kenyanotify.WithRateLimit(30),                  // max 30 messages per recipient/hour
    kenyanotify.WithProvider(provider.NewAfricasTalkingSMS(provider.AfricasTalkingConfig{
        Username: "sandbox", APIKey: os.Getenv("AT_KEY"), SenderID: "ACME",
    })),
)
```

`New()` with no options creates an in-memory sandbox. `New()` with any provider
uses only the providers you give it — it never mixes in fake ones.

Other useful options:

| Option | Purpose |
| --- | --- |
| `WithSharedDB(db)` | Reuse your application's existing PostgreSQL/MySQL database. |
| `WithStore(store)` | Plug in your own storage implementation. |
| `WithProviders(...)` | Register several providers in priority order. |
| `WithClock(fn)` | Inject a clock (useful in tests). |
| `WithWebhookSecrets(...)` | Set HMAC secrets for incoming webhooks. |
| `WithAuditDB(dialect, dsn)` | Keep the audit trail in a separate database. |
| `WithSchema(name)` | Use a separate PostgreSQL schema. |

### Embed in an existing service

Use a single client per configuration. `NewContext`, `NewSetupContext` and
`QuickStartContext` accept the host's startup context. Use the request or
worker context for each later send. The `sdk/go` facade provides
`NewClientContext`, `NewSetupContext` and `QuickStartContext`.

```go
startup, cancel := context.WithTimeout(appCtx, 15*time.Second)
defer cancel()

client, err := kenyanotify.NewSetupContext(startup, providerConfig,
    kenyanotify.WithSharedDB(appDB),
    kenyanotify.WithoutAutoMigrate(),
)
if err != nil {
    return err
}
defer client.Close()
```

Choose one primary store. `WithSharedDB` keeps the host's pool open when the
client closes. `WithStore` hands responsibility for closing the supplied
store to the client. Explicit invalid storage or provider configuration
returns an error at startup.

Run migrations before startup when using `WithoutAutoMigrate()`. Set the
same prefix and schema on the migrator and client. For a shared private
SQLite in-memory database, use a host pool with a single connection so every
query sees the same tables. [Database setup and upgrades](production.md#database-and-upgrades)

## 3. Send messages

### Plain text

```go
msg, err := client.SendText(ctx, "0712345678", "Hello")
```

### Full control

```go
msg, err := client.Send(ctx, kenyanotify.SendOptions{
    Tenant:         "my-tenant",
    ActorID:        "order-service",
    To:             "0712345678",
    Channel:        kenyanotify.ChannelWhatsApp,
    Fallback:       []kenyanotify.Channel{kenyanotify.ChannelSMS},
    Category:       kenyanotify.CategoryTransactional,
    Template:       "otp_verify",
    Vars:           map[string]any{"code": "481920"},
    Subject:        "Your code",       // used for email
    IdempotencyKey: "order-9821",      // prevents duplicate sends
})
```

| Field | Explanation |
| --- | --- |
| `To` | Phone number (`0712...`) or email address, depending on the channel. |
| `Channel` | `sms`, `whatsapp`, `email` or `push`. Defaults to `sms`. |
| `Fallback` | Other channels to try if the first fails. |
| `Category` | `transactional`, `service`, `marketing` or `emergency` — controls quiet-hour rules. |
| `Template` / `Vars` | A saved template code and its placeholder values. |
| `Subject` | Email subject only. |
| `ActorID` | A trusted application or user identifier to record in the audit trail. |
| `IdempotencyKey` | A stable reference within the tenant. Replaying the same request returns the saved message and its current status. |
| `ScheduleAt` | Send at a future time. |
| `DeferQuiet` | Move promotional messages to 07:00 EAT if sent at night. |

Reuse a key with the same recipient, content, template variables, scheduling
options and metadata. Keyed requests require JSON-serializable variables and
metadata. A different normalized request with the same key returns
`ErrIdempotencyConflict`. An exact retry returns the original rendered
message even if the template has changed.

### Many messages at once

```go
messages, succeeded, failed := client.SendBatch(ctx, []kenyanotify.SendOptions{
    {To: "0712345678", Body: "Hi Jane"},
    {To: "0722000000", Body: "Hi John"},
})
```

Invalid entries count as failures; valid ones are still sent.

### Check existing messages and consent

```go
optedOut, err := client.IsOptedOut(ctx, "0712345678")
record, err := client.RecordOptOut(ctx, "0712345678", "STOP")
valid, err := client.VerifyAudit(ctx, "my-tenant")
```

## 4. Mount the HTTP API in your own server

Check the error from `client.Mount(mux, "/api/notify")` when registering the
API on a host mux. Mount prefixes are literal URL paths. You can also wrap
`client.Handler()` directly. Configure `WithHTTPBearerToken(token)`
for live administrative routes. If the host enforces access control on the
handler, use `WithTrustedHTTPMiddleware()`. Configure webhook secrets
independently. [HTTP setup and server timeouts](api-and-cli.md#2-serve-the-http-api-from-go)

For full internal access (audit log, templates, store) use `client.Hub()`.

## 5. Understand errors

```go
msg, err := client.Send(ctx, opts)
if err != nil {
    if errors.Is(err, kenyanotify.ErrIdempotencyConflict) {
        return err
    }
    switch kenyanotify.ErrorCodeOf(err) {
    case "authentication_failed":
        log.Println("check the API key")
    case "invalid_recipient":
        log.Println("check the phone number or email")
    case "rate_limited":
        log.Println("slow down")
    }
    if kenyanotify.IsRetryable(err) {
        // Check the provider outcome before resending.
    }
    log.Printf("notification failed (%s)", kenyanotify.ErrorCodeOf(err))
}
```

`msg` may still be returned on failure. Inspect its status and attempts.
If a provider accepted the message but the final storage write failed,
reconcile the saved reservation with the provider before resending. Setup
errors are returned as a `*kenyanotify.SetupError`. [Troubleshooting](troubleshooting.md)

## 6. Safety rules built in

- Webhook signatures are checked in constant time; a missing secret means the
  webhook is rejected.
- HTTP request bodies are capped at 1 MiB by default.
- A delivery report from one tenant cannot change another tenant's message.
- SQL workers reserve a message before calling a provider. A same-request
  retry returns the stored state, including an in-progress send.
- Storage errors during opt-out, rate-limit or idempotency checks stop the send.
