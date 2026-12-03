# Kenya Notify

A Go library that sends **WhatsApp, SMS and email** messages from Kenya,
without making you build a messaging system yourself.

You give it the API keys for the providers you want. It handles phone number
formatting, provider fallback, opt-outs, marketing quiet hours, message
history and error reporting.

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
- Normalize Kenyan phone numbers (`0712345678`, `+254712345678`, `254712345678`)
  and estimate the network from the prefix.
- Honour `STOP` and `TOKA` opt-outs and hold marketing messages outside
  07:00–19:00 East Africa Time.
- Save message history and keep a tamper-evident audit trail with redacted details.

## Install

```bash
go get github.com/villefridus-ii-gitau/kenya-notify
```

Use Go 1.26.11 or later in the 1.26 series, or Go 1.27.4 or later. The sandbox
runs in memory. To embed Kenya Notify in an existing service, create a
long-lived client with `NewSetupContext` or `QuickStartContext` and use your
application's startup and request contexts. [Go integration guide](docs/package.md#embed-in-an-existing-service)

## Try it with no API keys (sandbox)

This program runs immediately. It **does not send real messages** — it uses an
in-memory sandbox so you can learn the API safely.

```go
package main

import (
    "context"
    "fmt"

    kenyanotify "github.com/villefridus-ii-gitau/kenya-notify"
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
    MetaAPIKey:    os.Getenv("META_ACCESS_TOKEN"),
    PhoneNumberID: os.Getenv("META_PHONE_NUMBER_ID"),

    // SMS: choose one provider and pass its credentials.
    SMSProvider: "mobilesasa",
    SMSCredentials: map[string]string{
        "api_key": os.Getenv("MOBILE_SASA_API_KEY"), "sender_id": "ACME",
    },

    // Email: choose one provider and pass its credentials.
    EmailProvider: "resend",
    EmailCredentials: map[string]string{
        "api_key": os.Getenv("RESEND_API_KEY"), "from": "Acme <noreply@acme.co.ke>",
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

Leave out the configuration for any channel you don't use. For WhatsApp,
the configuration includes both `MetaAPIKey` and `PhoneNumberID`.
[Choosing channels](docs/getting-started.md#4-choose-your-channels)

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
| [Production deployment](docs/production.md) | Migrating a database, securing the HTTP API, scheduling delivery and verifying a rollout. |
| [Troubleshooting](docs/troubleshooting.md) | Common errors and exactly what to do about them. |

Run the commented examples with:

```bash
go run ./examples/go/first_message
go run ./examples/go/quickstart_providers
```
