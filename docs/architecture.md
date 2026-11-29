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
| `Engine` | Decides which channel and provider to use, handles fallback and retries. |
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
2. A template is rendered if you supplied one.
3. The compliance guard checks consent and quiet hours. It may block the
   message or schedule it for 07:00 EAT.
4. Providers for the chosen channel are tried in order. Each attempt is
   recorded with its duration.
5. The first success sets the status to `sent` and saves the provider's message
   ID. If every provider fails, the status becomes `failed` with a reason.
6. Later webhooks update the status to `delivered`, `read` or `failed`.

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
| **Custom store** | `WithStore(myStore)` | MongoDB, Redis, DynamoDB or a test double. |

Migrations run automatically with `New()`. The SQL dialect is auto-detected when
you pass a shared database, and common aliases (`postgresql`, `mariadb`,
`sqlite3`) are accepted.

## Security by default

- Provider and webhook secrets are read from your configuration; they are never
  written to the message history.
- Webhook signatures use constant-time HMAC comparison, and an unset secret
  rejects the request (fail closed).
- Phone numbers, email addresses, tokens, KRA PINs and national IDs are redacted
  from error messages and audit details.
- Upstream responses are limited to 1 MiB before parsing.
- Delivery reports cannot cross tenant boundaries.
- Idempotency keys are serialized, so two concurrent sends with the same key
  cannot produce two messages.

## Running as a service

`client.Handler()` gives you an `http.Handler`, or `client.Mount(mux, prefix)`
attaches the endpoints to your own server. You can run the bundled CLI with
`kenya-notify serve` instead if you do not need to write Go code. Both expose
the same HTTP API and the small Studio UI at `/ui/`.

See [CLI and HTTP API](api-and-cli.md) for the endpoint list.
