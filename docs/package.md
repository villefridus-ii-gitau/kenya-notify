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
quiet := kenyanotify.InQuietHours(time.Now())   // 21:00–07:00 East Africa Time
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
| `IdempotencyKey` | Your own reference. Sending twice with the same key returns the first message instead of sending again. |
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

```go
mux := http.NewServeMux()
err := client.Mount(mux, "/api/notify")
http.ListenAndServe(":8092", mux)
```

Or use `client.Handler()` as a plain `http.Handler`. Your endpoints then live
under `/api/notify/v1/...`, the webhook URLs under `/api/notify/v1/webhooks/...`,
and a small web UI at `/api/notify/ui/`. See [CLI and HTTP API](api-and-cli.md).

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
        // try again later
    }
    log.Println(err) // already redacted and safe to log
}
```

`msg` may still be returned on failure. Its `Status` will be `failed`,
`blocked` or `scheduled`, and `Attempts` / `FailureReason` explain what
happened. Setup errors are a `*kenyanotify.SetupError` and list all problems at
once. See [troubleshooting](troubleshooting.md).

## 6. Safety rules built in

- Webhook signatures are checked in constant time; a missing secret means the
  webhook is rejected.
- Message bodies are capped at 1 MiB and private data is redacted from logs.
- A delivery report from one tenant cannot change another tenant's message.
- Sending twice with the same idempotency key is safe.
- Rate-limit and idempotency lookup failures stop sending rather than allowing
  a burst of duplicates.
