# kenya-notify — Kenya Multi-Channel Notifications SDK

A modular, database-agnostic **Kenya Multi-Channel Notification Engine (SMS, WhatsApp, Email, Push)** aligned with Kenyan telecom carriers, **Kenya DPA 2019 §37 opt-out rules**, and **Communications Authority (CA) promotional quiet hours (21:00–07:00 EAT)**.

## Core Capabilities

- **Kenyan MSISDN Normalizer & Carrier Detection** ([`phone/phone.go`](phone/phone.go)): Normalizes `07..`/`01..`/`7..`/`+254..` into `+254XXXXXXXXX` / `254XXXXXXXXX`, identifies Safaricom, Airtel, Telkom, Equitel, and Faiba, and masks logs.
- **Pluggable Providers & Multi-Channel Fallback** ([`provider/`](provider/provider.go)): native Meta WhatsApp Business Cloud API (text/templates/buttons + signed webhooks), 14 SMS transports (TextSMS, HostPinnacle, Hostraha, Mobile Sasa, Celcom, Statum, MSpace, Twilio, Africa's Talking, Safaricom, TalkSasa, Bulkit, Xcobean, generic HTTP) and 14 email transports (Resend, SendGrid, Zoho Mail, Postmark, Mailgun, MSpace, Celcom, Xcobean, Tekhook, Bulkit, TalkSasa, Robil World, SMTP, generic HTTP). See [`docs/providers-and-templates.md`](docs/providers-and-templates.md).
- **One-Line Setup**: `kenyanotify.QuickStart` takes a Meta API key plus the SMS/email provider of your choice and wires, validates and reports everything for you.
- **Kenya DPA §37 & CA Compliance Guard** ([`compliance/compliance.go`](compliance/compliance.go)): Blocks marketing during 21:00–07:00 EAT (or auto-defers to 07:00 EAT), honors English (`STOP`/`UNSUBSCRIBE`) and Swahili (`TOKA`/`SIMAMA`/`ACHA`) opt-out keywords, while letting `emergency` & critical alerts through.
- **Bilingual (`en`/`sw`) Templates & GSM-7/UCS-2 Costing** ([`templates/templates.go`](templates/templates.go)).
- **Database-Agnostic Persistence** ([`store/`](store/store.go)): Shared Host SQL DB (`kn_` table prefix), Dedicated Notify DB, Split Audit DB (`store.SplitStore`), or NoSQL / In-Memory.
- **Immutable SHA-256 Audit Chain & Kenya PII Redactor** ([`audit/`](audit/audit.go), [`redaction/`](redaction/redaction.go)).
- **Predefined Routes, Smart 404 Suggestions, Embedded Studio UI (`/ui/`), CLI, Go/Python/TS SDKs**.

## Use it as a package (import and go)

```go
import kenyanotify "github.com/kenya-notify/kenya-notify"

// Pure helpers — no setup required.
p, _ := kenyanotify.Normalize("0712345678") // +254712345678, safaricom
segments, encoding, cost := kenyanotify.SMSSegments("Habari")

// One-line send with an isolated in-memory client + sandbox providers.
msg, err := kenyanotify.Send(ctx, "0712345678", "Hello")

// Or choose your providers in one line.
c, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{
    MetaAPIKey: "EAAG...", PhoneNumberID: "104591827364510",
    SMSProvider: "mobilesasa", SMSCredentials: map[string]string{"api_key": "mbs_...", "sender_id": "ACME"},
    EmailProvider: "resend", EmailCredentials: map[string]string{"api_key": "re_...", "from": "Acme <noreply@acme.co.ke>"},
})

// For advanced control, build a fully custom client instead.
custom, _ := kenyanotify.New(
    kenyanotify.WithSQL("sqlite", "./notify.db"),
    kenyanotify.WithTemplates("my-tenant"),
    kenyanotify.WithRateLimit(30),
)
defer custom.Close()
msg, err = custom.Send(ctx, kenyanotify.SendOptions{
    Tenant: "my-tenant", To: "0712345678", Template: "otp_verify",
    Vars: map[string]any{"code": "123456"}, IdempotencyKey: "order-9821",
})
```

Full guide: [`docs/package.md`](docs/package.md). Run `go run ./examples/go/import_and_use`.

## Quick Start

```bash
go vet ./...
go test -race -cover ./...
go build -o bin/kenya-notify ./cli

./bin/kenya-notify verify --db-dialect sqlite --db-dsn ./notify.db --tenant gck
./bin/kenya-notify serve --addr :8092 --db-dialect sqlite --db-dsn ./notify.db
```

### Examples

- `go run ./examples/go/shared_db_app`
- `go run ./examples/go/separate_notify_db`
- `go run ./examples/go/multichannel_fallback`
- `go run ./examples/go/kenya_compliance_optout`
- `PYTHONPATH=sdk/python python3 examples/python/quickstart.py`
- `node examples/typescript/quickstart.ts`
