# Providers, One-Line Setup, Multi-Channel Fallback & Templates

## The short version (recommended)

Supply the Meta WhatsApp API key, choose an SMS provider, choose an email
provider — Kenya Notify builds and validates every transport for you:

```go
import kenyanotify "github.com/kenya-notify/kenya-notify"

client, err := kenyanotify.QuickStart(kenyanotify.QuickConfig{
    MetaAPIKey:    "EAAG...",          // Meta permanent access token
    PhoneNumberID: "104591827364510",  // WABA phone number ID

    SMSProvider: "mobilesasa",         // cheap Kenyan route
    SMSCredentials: map[string]string{
        "api_key": "mbs_xxx", "sender_id": "ACME",
    },

    EmailProvider: "resend",
    EmailCredentials: map[string]string{
        "api_key": "re_xxx", "from": "Acme <noreply@acme.co.ke>",
    },
})
if err != nil {
    // All missing/invalid credentials are reported together as *SetupError.
    log.Fatal(err)
}
defer client.Close()
```

If you literally have only the key, resolve the phone-number ID first:

```go
id, err := provider.ResolveWhatsAppPhoneNumberID(ctx, token, "")
```

`NewSetup(SetupConfig{...})` is the longer form: it also accepts SMS/email
fallback providers, webhook secrets and normal functional options (SQL,
templates, rate limits). `AvailableProviders()` (or `kenya-notify providers`)
lists every provider name, its channel and required credential keys.

## Selectable providers

### WhatsApp (primary)
| Name | Credentials | Notes |
| --- | --- | --- |
| `whatsapp_cloud` | `access_token`, `phone_number_id` | Native Meta Cloud API: text, approved templates, quick-reply buttons, real `entry[].changes[].value` webhook parsing and `X-Hub-Signature-256` verification. |

### SMS
| Name | Region | Credentials |
| --- | --- | --- |
| `africastalking` | Kenya | `username`, `api_key` |
| `safaricom_sms` | Kenya | `endpoint` (+ optional `api_key`) |
| `textsms` | Kenya | `api_key`, `partner_id` |
| `hostpinnacle` | Kenya | `api_key` |
| `hostraha` | Kenya | `api_key` |
| `mobilesasa` | Kenya | `api_key` (`mbs_` token), `sender_id` |
| `celcom` | Kenya | `api_key` |
| `statum` | Kenya | `username`, `password` (HTTP Basic) |
| `mspace` | Kenya | `api_key`, `username` |
| `talksasa`, `bulkit`, `xcobean` | Kenya | `api_key` |
| `twilio` | International | `username` (Account SID), `password` (Auth Token), `from` |
| `generic_sms` | Any | `endpoint`; configure field names/format for any HTTP gateway |

Kenyan providers normalize recipients to the number format the gateway
expects (E.164, `2547...` or `07...`) and support custom sender IDs where the
carrier allows them.

### Email
| Name | Credentials |
| --- | --- |
| `resend`, `sendgrid`, `postmark` | `api_key`, `from` |
| `zoho_mail` | `api_key`, `account_id`, `from` |
| `mailgun` | `api_key`, `domain`, `from` |
| `mspace_email`, `celcom_email`, `xcobean_email`, `tekhook`, `bulkit_email`, `talksasa_email`, `robilworld` | `api_key`, `from` |
| `smtp`, `email_http` | `smtp_addr` / `endpoint`, `from` |

> Providers whose public docs do not publish a fixed send URL (HostPinnacle,
> Hostraha, Celcom, TalkSasa, Bulkit, Xcobean and the Kenyan email gateways)
> ship with a documented default endpoint template. Pass `endpoint` in the
> credentials map to use the account-specific URL from your provider.

## Error reporting

Every transport returns a `*provider.Error` with a stable code
(`authentication_failed`, `invalid_recipient`, `insufficient_funds`,
`rate_limited`, `rejected`, `unavailable`, `timeout`, ...), the provider name,
the HTTP status, whether a retry is sensible (`provider.IsRetryable`), and a
redacted, single-line message. Upstream bodies are never stored verbatim, so
recipient PII and tokens cannot leak into logs.

## Defensive defaults

The library is built for callers who get it wrong:

- Provider names are case/space/punctuation insensitive and accept common
  aliases (`"Africa's Talking"`, `"whatsapp"`, `"zoho"`, `"safaricom"`).
  Unrecognized names return a `did you mean ...?` suggestion instead of a
  cryptic failure.
- Channel and category typos (`"smss"`, `"promotinol"`) are rejected with
  suggestions; a phone number on the email channel, an empty push token and a
  malformed Kenyan phone are rejected before anything is persisted.
- Nil clients, nil contexts, nil option structs and empty webhook payloads are
  handled without panics.
- A setup with no transports is rejected — it will never silently fall back to
  the in-memory sandbox and make fake "sent" messages look real. Sandbox mocks
  are only used by `kenyanotify.New()` with no providers.

Setup is **strict**: every selected provider declares the credential keys it
accepts (also returned in `AvailableProviders()` as `allows`). Missing required
keys and misplaced keys are both rejected up front. For example, selecting
`zoho_mail` with `domain` fails immediately with:

```
email[0]: zoho_mail: unexpected Domain for zoho_mail (Domain is a credential for mailgun)
```

Unknown keys are rejected too, with the list of accepted keys. Setup failures
are aggregated into one `*SetupError` listing all problems, e.g.:

```
kenyanotify setup: sms[0]: textsms [invalid_config]: PartnerID is required;
whatsapp: whatsapp_cloud [invalid_config]: PhoneNumberID is required;
AccessToken (Meta API key) is required
```

## Fallback and templates

- Register multiple providers across `whatsapp`, `sms`, `email`, `push` in
  priority order, or set `SMSFallbacks` / `EmailFallbacks` in `SetupConfig`.
- `Fallback: []kenyanotify.Channel{kenyanotify.ChannelSMS}` on a send cascades
  transparently when WhatsApp fails; each attempt is recorded with latency.
- `templates.Registry` supports `en`/`sw` with automatic `sw -> en` fallback and
  GSM-7 (160/153) vs UCS-2 (70/67) segment costing.
