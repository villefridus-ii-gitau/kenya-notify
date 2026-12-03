# Getting started (beginner friendly)

This guide assumes you have never used this library before. By the end you will
have sent a message and understood what the library did for you.

## Words you will see

| Word | Meaning here |
| --- | --- |
| **Channel** | A kind of message: `whatsapp`, `sms` or `email`. |
| **Provider** | The company that actually delivers the message, e.g. `mobilesasa` for SMS or `resend` for email. |
| **API key** | The secret the provider gives you in its dashboard. Think of it as a password for your application. |
| **Tenant** | A label for your organisation. `default` is used when you don't choose one. |
| **Webhook** | A URL the provider calls to tell you "your message was delivered" or "the customer replied STOP". |
| **Template** | A pre-approved WhatsApp message with placeholders, needed to message someone outside a 24-hour chat window. |

## 1. Install the library

Use a patched Go release, at least 1.26.11 in the 1.26 series or 1.27.4 in
the 1.27 series. From your project folder, install the library.

```bash
go get github.com/villefridus-ii-gitau/kenya-notify
```

## 2. Practise with the sandbox (no keys needed)

The sandbox is a pretend provider. Nothing leaves your computer, so you can
experiment freely. In your own Go project, save this as `main.go` and run
`go run .` (after `go mod init` and `go get`):

```go
package main

import (
    "context"
    "fmt"
    "log"

    kenyanotify "github.com/villefridus-ii-gitau/kenya-notify"
)

func main() {
    message, err := kenyanotify.Send(context.Background(), "0712345678", "Habari!")
    if err != nil {
        log.Fatal(err)
    }
    fmt.Printf("ID=%s status=%s provider=%s\n", message.ID, message.Status, message.Provider)
}
```

You should see something like:

```
ID=msg_9f3a... status=sent provider=sandbox_sms
```

There is also a ready-made version with extra comments:

```bash
go run ./examples/go/first_message
```

## 3. Get the keys you need

The library never guesses your credentials. Get these from the provider dashboards:

- **WhatsApp (Meta)**: a *permanent access token* and a *phone number ID* from
  Meta Business Suite. If you only have the token, ask the library to find the ID:
  ```go
  id, err := kenyanotify.ResolveWhatsAppPhoneNumberID(ctx, token, "")
  ```
- **SMS**: an API key/token from your chosen gateway. TextSMS also needs a
  *partner ID*; Statum needs a username and password; Twilio needs an account
  SID, auth token and a sending number.
- **Email**: an API key and a `from` address. Zoho also needs an account ID;
  Mailgun also needs a domain.

Not sure which name to use? Ask the library — it prints every provider with the
credentials it needs:

```bash
go run ./cli providers                   # using the CLI
```

or in Go:

```go
for _, p := range kenyanotify.AvailableProviders() {
    fmt.Printf("%s (%s) needs %v\n", p.Name, p.Channel, p.Requires)
}
```

You can also just look at the tables in [providers and templates](providers-and-templates.md).

## 4. Choose your channels

You decide by what you put in `QuickConfig`. Include only what you have keys for.

### WhatsApp only

```go
client, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{
    MetaAPIKey: "EAAG...", PhoneNumberID: "104591827364510",
})
```

### WhatsApp + SMS

```go
client, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{
    MetaAPIKey: "EAAG...", PhoneNumberID: "104591827364510",
    SMSProvider: "mobilesasa",
    SMSCredentials: map[string]string{"api_key": "mbs_...", "sender_id": "ACME"},
})
```

### WhatsApp + email

```go
client, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{
    MetaAPIKey: "EAAG...", PhoneNumberID: "104591827364510",
    EmailProvider: "resend",
    EmailCredentials: map[string]string{"api_key": "re_...", "from": "Acme <noreply@acme.co.ke>"},
})
```

### All three

Add both `SMSProvider` and `EmailProvider` to the WhatsApp example.

> If you configure nothing at all, `QuickStart` returns an error. It will never
> quietly pretend to send messages. The sandbox behaviour only applies to
> `kenyanotify.New()` and the package-level `kenyanotify.Send()`.

## 5. Send your first real message

Here is a complete program using WhatsApp with SMS as a backup:

```go
package main

import (
    "context"
    "fmt"
    "log"
    "os"

    kenyanotify "github.com/villefridus-ii-gitau/kenya-notify"
)

func main() {
    client, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{
        MetaAPIKey:    os.Getenv("META_TOKEN"),
        PhoneNumberID: os.Getenv("META_PHONE_ID"),
        SMSProvider:   "mobilesasa",
        SMSCredentials: map[string]string{
            "api_key":   os.Getenv("MOBILESASA_TOKEN"),
            "sender_id": "ACME",
        },
    })
    if err != nil {
        log.Fatal(err) // tells you every missing or misplaced credential at once
    }
    defer client.Close()

    message, err := client.Send(context.Background(), kenyanotify.SendOptions{
        To:       "0712345678",
        Body:     "Your verification code is 123456",
        Channel:  kenyanotify.ChannelWhatsApp,
        Fallback: []kenyanotify.Channel{kenyanotify.ChannelSMS},
    })
    if err != nil {
        log.Fatal(err)
    }
    fmt.Printf("Sent with %s: %s (status=%s)\n", message.Provider, message.ID, message.Status)
}
```

Keep secrets in environment variables, not in source code.

### What the result tells you

| Field | Meaning |
| --- | --- |
| `ID` | The library's ID for this message. Keep it for support questions. |
| `Status` | `sent` means the provider acknowledged acceptance. `delivered` and `read` arrive later by webhook. `failed` means the engine received no acceptance. |
| `Provider` | Which company actually sent it. If WhatsApp failed, this will show the SMS provider. |
| `Attempts` | One entry per try, including failures — useful when debugging. |
| `FailureReason` | Why it failed, if it did. Private details are removed. |

## 6. Receive delivery updates (webhooks)

By default a message stops at `sent`. To learn when it was delivered, give the
provider a webhook URL from your running HTTP server:

```
POST /v1/webhooks/whatsapp   (Meta)
POST /v1/webhooks/africastalking
POST /v1/webhooks/generic     (most other providers)
```

The library verifies the signature, updates the message status, and records
`STOP` / `TOKA` replies as opt-outs. See [CLI and HTTP API](api-and-cli.md) for
setup details.

## 7. When something goes wrong

Setup problems come back all at once, for example:

```
kenyanotify setup: sms[0]: textsms: missing PartnerID; whatsapp:
whatsapp_cloud [invalid_config]: PhoneNumberID is required
```

Provider failures include a code you can check in your own code:

```go
if err != nil {
    fmt.Println(kenyanotify.ErrorCodeOf(err)) // e.g. "authentication_failed"
    if kenyanotify.IsRetryable(err) {
        // Reconcile the provider outcome before resending.
    }
}
```

See [troubleshooting](troubleshooting.md) for a full list of common problems
and fixes.

## 8. What to read next

- [Providers and templates](providers-and-templates.md) — pick the cheapest or
  most reliable gateway, and learn about WhatsApp templates.
- [Using it as a Go package](package.md) — batches, templates, databases and
  mounting the HTTP API in your own server.
- [Kenya rules explained](kenya-compliance-and-telecom.md) — opt-outs and quiet hours.
