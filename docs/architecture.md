# How it works

This page explains the moving parts so you can choose the right setup. You do
not need to understand it to send your first message.

## The big picture

```
Your code
   |
   |  SendOptions (to, body, channel...)
   v
Client  -------------------- helpers: Normalize, Redact, SMSSegments
   |
   v
Engine  ---> Compliance Guard ---> Templates ---> Providers
   |              |                    |             |
   |         opt-outs,           en/sw text    WhatsApp / SMS / email
   |         quiet hours                        provider APIs
   v
Store  ---> messages, attempts, webhooks, opt-outs, audit trail
```

| Part | Job |
| --- | --- |
| `Client` | The friendly API you call. Created with `QuickStart` or `New`. |
| `Engine` | Validates requests, reserves delivery state, and tries configured providers and fallback channels. |
| `Compliance Guard` | Applies Kenyan opt-out and quiet-hour rules. |
| `Templates` | Renders English/Swahili messages with your variables. |
| `Provider` | A thin adapter for one company's API (Meta, Mobile Sasa, Resend, ...). |
| `Store` | Saves messages, delivery attempts, opt-outs and the audit chain. |
| `Audit` | Adds a tamper-evident SHA-256 record for each important event. |

Each part can be replaced. `QuickStart` wires the common ones for you;
`New(...)` lets you supply your own providers or store.

## What happens when you send

1. The recipient is normalised (a phone number for SMS/WhatsApp, an email
   address for email).
2. A keyed send compares its normalized request with the saved fingerprint.
   An exact replay returns the saved message. A fresh send renders any
   selected template.
3. The compliance guard checks consent and quiet hours. It may block the
   message or schedule it for 07:00 EAT.
4. The engine persists a `sending` reservation before contacting a provider.
   It validates the actual recipient of each fallback and checks policy again.
5. The first acceptance sets the status to `sent` and saves the provider's
   message ID. If every provider fails, the status becomes `failed`.
6. Later webhooks match the tenant, provider and provider message ID. A late
   receipt cannot move a message back from `read` to `delivered` or `sent`.

## Choosing where to store data

You do not need a database to try the library. The default is an in-memory store
that disappears when the process exits. For production, choose one of these:

| Setup | Code | Good for |
| --- | --- | --- |
| **In memory** | `New()` with no database options | Demos and tests. |
| **Dedicated SQLite file** | `WithSQL("sqlite", "./notify.db")` | A single small service; no extra server needed. |
| **Dedicated PostgreSQL / MySQL** | `WithSQL("postgres", dsn)` | Production services that want isolation. |
| **Shared application DB** | `WithSharedDB(db)` | Reusing your existing database pool. Tables use the `kn_` prefix so they don't clash with your tables. Your DB is never closed by the library. |
| **Separate audit DB** | `WithAuditDB(dialect, dsn)` | Keeping the audit trail in its own database for compliance. |
| **Custom store** | `WithStore(myStore)` | An application-provided implementation of the store contract. |

Migrations run by default with `New()`. Use `WithoutAutoMigrate()` after
provisioning the tables separately. The SQL dialect is inferred for a shared
database. PostgreSQL, MySQL/MariaDB and SQLite have bundled drivers.

## Security by default

- Administrative routes for live providers require a bearer token or trusted
  host authorization. HTTPS is required for non-loopback provider endpoints.
- Webhook signatures use constant-time HMAC comparison, and an unset secret
  rejects the request (fail closed).
- Audit details and provider errors apply redaction for known sensitive fields
  and patterns. Treat stored messages and callback records as sensitive data.
- Upstream responses are limited to 1 MiB before parsing.
- Delivery reports cannot cross tenant boundaries.
- The SQL store uses atomic delivery reservations and scheduled state
  transitions. A custom store can implement `store.MessageStateStore` for
  the same guarantees across instances. Custom stores persist the message's
  idempotency fingerprint along with its other fields. The document adapter's mutex
  coordinates callers to a single store instance.

## Running as a service

`client.Handler()` gives you an `http.Handler`, or `client.Mount(mux, prefix)`
attaches the endpoints to your own server. Run `kenya-notify serve` for a
local sandbox with the HTTP API and Studio at `/ui/`.

See the [HTTP API](api-and-cli.md) and [production deployment guide](production.md).
