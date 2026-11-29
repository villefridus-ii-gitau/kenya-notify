# Using Kenya Notify as a Go package

This guide shows the Go API in small pieces. If you want a step-by-step
tutorial first, read [getting started](getting-started.md).

Import the library once:

```go
import kenyanotify "github.com/kenya-notify/kenya-notify"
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

Always call `defer client.Close()` when you are done.

## 3. Send messages

### Plain text

```go
msg, err := client.SendText(ctx, "0712345678", "Hello")
```

### Full control

```go
msg, err := client.Send(ctx, kenyanotify.SendOptions{
    Tenant:         "my-tenant",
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
| `IdempotencyKey` | A stable reference within the tenant. Reuse it to retrieve the original send and its current status. |
| `ScheduleAt` | Send at a future time. |
| `DeferQuiet` | Move promotional messages to 07:00 EAT if sent at night. |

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

Use `client.Mount(mux, "/api/notify")` to serve the API at a prefix, or
use `client.Handler()` directly. Configure `WithHTTPBearerToken(token)`
for live administrative routes. If the host enforces access control on the
handler, use `WithTrustedHTTPMiddleware()`. Configure webhook secrets
independently. [HTTP setup and server timeouts](api-and-cli.md#2-serve-the-http-api-from-go)

For full internal access (audit log, templates, store) use `client.Hub()`.

## 5. Understand errors

```go
msg, err := client.Send(ctx, opts)
if err != nil {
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
- SQL workers reserve a message before calling a provider. Reusing the same
  idempotency key returns the stored state, including an in-progress send.
- Storage errors during opt-out, rate-limit or idempotency checks stop the send.
