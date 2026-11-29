# Providers and templates

A **provider** is the company that carries your message. A **template** is a
pre-approved message you send on WhatsApp when the customer has not replied to
you in the last 24 hours.

## 1. Pick your providers

You do not have to use every provider. Choose one SMS provider, one email
provider, and optionally Meta WhatsApp.

The library can tell you what each provider needs:

```go
for _, p := range kenyanotify.AvailableProviders() {
    fmt.Printf("%-16s %-9s needs %v\n", p.Name, p.Channel, p.Requires)
}
```

Or use the CLI:

```bash
kenya-notify providers --channel sms
kenya-notify providers --channel email
```

Provider names are forgiving: `"Africa's Talking"`, `"africas-talking"` and
`"africastalking"` all work. If you misspell one, the error suggests the right
name instead of failing silently.

## 2. WhatsApp (Meta) — recommended

| Name | What you need | Notes |
| --- | --- | --- |
| `whatsapp_cloud` | `access_token`, `phone_number_id` | Native Meta Cloud API. Plain text, approved templates and up to three quick-reply buttons. |

Meta requires an approved **template** for the first message to a customer or
any message outside the 24-hour reply window. Inside 24 hours you can send plain
text.

Set the webhook in Meta Business Suite to your server's
`/v1/webhooks/whatsapp` endpoint and set the app secret in `QuickConfig` so
signatures can be checked.

If you only have the access token, the library can find the phone number ID:

```go
id, err := kenyanotify.ResolveWhatsAppPhoneNumberID(ctx, token, "")
```

## 3. SMS providers

| Name | Where | Credentials you pass | How to think about it |
| --- | --- | --- | --- |
| `mobilesasa` | Kenya | `api_key`, `sender_id` | Local routes for Safaricom, Airtel, Telkom and Equitel. |
| `textsms` | Kenya | `api_key`, `partner_id`, `sender_id` | Kenyan gateway with bulk and scheduled sends. |
| `statum` | Kenya | `username`, `password`, `sender_id` | REST API with HTTP Basic authentication. |
| `mspace` | Kenya | `api_key`, `username`, `sender_id` | Kenyan bulk SMS with branded sender IDs. |
| `hostpinnacle` | Kenya | `api_key`, `sender_id` | CA-licensed gateway; supplied endpoint template may need overriding. |
| `hostraha` | Kenya | `api_key`, `sender_id` | Pan-African gateway; account-specific endpoint may be needed. |
| `celcom` | Kenya | `api_key`, `sender_id` | Kenyan and wider African coverage. |
| `talksasa`, `bulkit`, `xcobean` | Kenya | `api_key`, `sender_id` | Other local or regional gateways. |
| `africastalking` | Kenya | `username`, `api_key`, `sender_id` | Reliable but relatively expensive — included for existing accounts. |
| `safaricom_sms` | Kenya | `endpoint`, `sender_id` | Direct Safaricom-compatible JSON gateway URL. |
| `twilio` | International | `username` (Account SID), `password` (Auth Token), `from` | Global coverage; requires a Twilio phone number. |
| `generic_sms` | Anywhere | `endpoint` plus your own field names | For any HTTP gateway not listed here. |

Numbers are automatically converted to whatever format the chosen gateway
expects. You always pass `0712345678`, `+254712345678` or `254712345678` — the
library handles the rest.

> Some gateways do not publish a fixed send URL. For HostPinnacle, Hostraha,
> Celcom, TalkSasa, Bulkit and Xcobean, a default template URL is supplied. If
> your account uses a different URL, add `"endpoint": "https://..."` to the
> credentials map.

## 4. Email providers

| Name | Credentials you pass | Notes |
| --- | --- | --- |
| `resend` | `api_key`, `from` | Simple developer-friendly API. |
| `sendgrid` | `api_key`, `from` | Widely used transactional email. |
| `postmark` | `api_key`, `from` | Deliverability-focused transactional email. |
| `zoho_mail` | `api_key`, `account_id`, `from` | Zoho Mail account OAuth token. |
| `mailgun` | `api_key`, `domain`, `from` | Requires your sending domain. |
| `mspace_email` | `api_key`, `from` | Kenyan bulk email. |
| `celcom_email` | `api_key`, `from` | Kenyan transactional email. |
| `xcobean_email`, `tekhook`, `bulkit_email`, `talksasa_email`, `robilworld` | `api_key`, `from` | Other regional providers. |
| `smtp` | `smtp_addr`, `from`, optionally `smtp_username` / `smtp_password` | Any SMTP relay. |
| `email_http` | `endpoint`, `from`, optionally `api_key` | A simple JSON email relay. |

`from` is the address recipients see, e.g. `"Acme <noreply@acme.co.ke>"`.

## 5. Strict credential checks

Every provider declares which credential keys it accepts. If you pass a key
that belongs to another provider, setup fails immediately:

```
kenyanotify setup: email[0]: zoho_mail: unexpected Domain for zoho_mail
(Domain is a credential for mailgun)
```

Missing keys and misspelled keys are reported the same way, all in one error.
This protects you from accidentally sending through the wrong (possibly more
expensive) provider.

## 6. Fallback: what happens if a provider fails

List providers in priority order, or set a fallback on a single message:

```go
msg, err := client.Send(ctx, kenyanotify.SendOptions{
    To:       "0712345678",
    Body:     "Your code is 123456",
    Channel:  kenyanotify.ChannelWhatsApp,
    Fallback: []kenyanotify.Channel{kenyanotify.ChannelSMS},
})
```

If WhatsApp fails, the library tries SMS and records both attempts in
`msg.Attempts`. You can also configure backup providers in setup:

```go
client, err := kenyanotify.NewSetup(kenyanotify.SetupConfig{
    WhatsApp: &kenyanotify.WhatsAppSetup{AccessToken: "...", PhoneNumberID: "..."},
    SMS: &kenyanotify.ProviderSetup{Name: "mobilesasa", Credentials: map[string]string{...}},
    SMSFallbacks: []kenyanotify.ProviderSetup{
        {Name: "textsms", Credentials: map[string]string{...}},
    },
})
```

## 7. Message templates

Templates are saved in the store and can be written in English and Swahili.
Seed the starter set with `kenyanotify.WithTemplates("my-tenant")`, then send:

```go
msg, err := client.SendTemplate(ctx, "0712345678", "otp_verify",
    map[string]any{"code": "123456"})
```

If a Swahili version is missing, the English one is used automatically.

For WhatsApp specifically, templates must also be approved in Meta Business
Manager before Meta will deliver them. The library sends the approved name and
your values as Meta expects:

```go
wa, _ := provider.NewWhatsAppCloudValidated(provider.WhatsAppConfig{
    AccessToken: token, PhoneNumberID: id,
})
wa.SendTemplate(ctx, req, provider.WhatsAppTemplate{
    Name: "order_confirmation", Language: "en",
    Parameters: []string{"Amina", "INV-9021"},
})
```

## 8. Provider errors

Errors carry a stable code you can branch on:

```go
fmt.Println(kenyanotify.ErrorCodeOf(err)) // authentication_failed, rate_limited, ...
if kenyanotify.IsRetryable(err) { /* try again later */ }
```

Messages are redacted, so they are safe to write to your logs. See
[troubleshooting](troubleshooting.md) for fixes.
