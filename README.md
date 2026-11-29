# Kenya Notify

A Go library that sends **WhatsApp, SMS and email** messages from Kenya,
without making you build a messaging system yourself.

You give it the API keys for the providers you want. It handles phone number
formatting, retries, fallback channels, Kenyan opt-out rules, quiet hours,
message history and error reporting.

> **New here?** Start with the [5-minute guide](docs/getting-started.md). It
> explains every term in plain English and ends with a working program.

## What it can do for you

- Send via **Meta WhatsApp Business Cloud** (the recommended primary channel),
  including approved templates and quick-reply buttons.
- Send SMS through **more than a dozen providers** — local Kenyan gateways
  (Mobile Sasa, TextSMS, Statum, MSpace, Celcom and others) and international
  ones such as Twilio.
- Send email through **Resend, SendGrid, Zoho Mail, Postmark, Mailgun** and
  several Kenyan email gateways.
- Let you pick **one, two or all three** channels — and automatically try a
  fallback channel if the first one fails.
- Understand Kenyan phone numbers (`0712345678`, `+254712345678`, `254712345678`)
  and know the mobile network (Safaricom, Airtel, Telkom, Equitel, Faiba).
- Respect Kenyan law: honour `STOP` / `TOKA` opt-outs and avoid promotional
  messages between 21:00 and 07:00 East Africa Time.
- Save every message with a full audit trail, and redact private data from logs.

## Install

```bash
go get github.com/kenya-notify/kenya-notify
```

Go 1.26 or newer is required. No database is needed to start.

## Try it with no API keys (sandbox)

This program runs immediately. It **does not send real messages** — it uses an
in-memory sandbox so you can learn the API safely.

```go
package main

import (
    "context"
    "fmt"

    kenyanotify "github.com/kenya-notify/kenya-notify"
)

func main() {
    msg, err := kenyanotify.Send(context.Background(), "0712345678", "Habari!")
    if err != nil {
        panic(err)
    }
    fmt.Println(msg.ID, msg.Status, msg.Provider)
}
```

## Send for real with your own providers

```go
client, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{
    // WhatsApp: your Meta permanent access token.
    MetaAPIKey:    "EAAG...",
    PhoneNumberID: "104591827364510",

    // SMS: choose one provider and pass its credentials.
    SMSProvider: "mobilesasa",
    SMSCredentials: map[string]string{
        "api_key": "mbs_...", "sender_id": "ACME",
    },

    // Email: choose one provider and pass its credentials.
    EmailProvider: "resend",
    EmailCredentials: map[string]string{
        "api_key": "re_...", "from": "Acme <noreply@acme.co.ke>",
    },
})
if err != nil {
    log.Fatal(err) // all setup problems are reported together
}
defer client.Close()

msg, err := client.Send(ctx, kenyanotify.SendOptions{
    To: "0712345678", Body: "Your code is 123456", Channel: kenyanotify.ChannelSMS,
})
```

Leave out any provider you don't want. For example, omit `MetaAPIKey` to use
only SMS and email, or omit both SMS and email to use only WhatsApp. See
[choosing channels](docs/getting-started.md#4-choose-your-channels).

## Documentation

| Document | What you will learn |
| --- | --- |
| [Getting started](docs/getting-started.md) | Step-by-step: install, get keys, send your first real message, understand the result. |
| [Providers and templates](docs/providers-and-templates.md) | Which provider to choose, what credentials each needs, fallback and message templates. |
| [Using it as a Go package](docs/package.md) | All the Go helpers, sending options, and how to mount the HTTP API. |
| [Kenya rules explained](docs/kenya-compliance-and-telecom.md) | Phone numbers, opt-outs and quiet hours in plain language. |
| [CLI and HTTP API](docs/api-and-cli.md) | Run the command-line tool, serve HTTP endpoints and receive delivery webhooks. |
| [SDKs](docs/sdks.md) | Use the library from Go, Python or TypeScript. |
| [Architecture](docs/architecture.md) | How the pieces fit together and which database setup to pick. |
| [Troubleshooting](docs/troubleshooting.md) | Common errors and exactly what to do about them. |

Run the commented examples with:

```bash
go run ./examples/go/first_message
go run ./examples/go/quickstart_providers
```
