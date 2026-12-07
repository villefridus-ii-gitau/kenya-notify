# Troubleshooting

Start here when something does not work. Each row gives the message you might
see and the fix.

## Setup errors

| Message | Cause | Fix |
| --- | --- | --- |
| `no transports configured` | `QuickStart` was called with no WhatsApp, SMS or email details. | Add at least one provider. If you only want to experiment, use `kenyanotify.New()` or `kenyanotify.Send()` (sandbox). |
| `missing PartnerID` / `missing APIKey` / `missing From` | A required credential was not supplied. | Check the provider's table in [providers and templates](providers-and-templates.md) or run `kenya-notify providers`. |
| `unexpected Domain for zoho_mail (Domain is a credential for mailgun)` | A credential for another provider was pasted into this one. | Remove that key, or change the provider name to the one it belongs to. |
| `unknown provider "txtsms"; did you mean "textsms"?` | Provider name misspelled. | Use the suggested name. |
| `unknown channel "smss"; did you mean "sms"?` | Typo in `Channel`. | Use `ChannelSMS`, `ChannelWhatsApp`, `ChannelEmail` or `ChannelPush`. |
| `unknown category` | Category typo. | Use `transactional`, `service`, `marketing` or `emergency`. |
| `BaseURL must use HTTPS or loopback HTTP` | The provider override is missing a scheme or uses cleartext on a remote host. | Use HTTPS for remote providers and loopback HTTP for local tests. |
| `did you mean partner_id?` | Credential key misspelled. | Use the suggested key. |

All setup problems are returned together as `*kenyanotify.SetupError`, so fix
the whole list at once. Keys are case-insensitive: `api_key`, `apiKey` and
`APIKEY` all work.

## Common mistakes the library catches for you

These used to fail silently or as confusing upstream errors; they are now
validated up front with a message naming the exact problem:

| Mistake | What happens now |
| --- | --- |
| Template variable typo (`cod` instead of `code` in `Vars`) | Send/render fails naming the missing variable. Nothing is delivered with `<no value>` in it. |
| Template syntax error | Rejected when the template is saved (`Upsert`), not at send time. |
| `Body` and `Template` both set in one send | Error: provide either, not both. |
| Phone written `0712.345.678`, `00254712345678`, `+254 712 345 678` | Accepted and normalized (01x ranges included). `++254...` is rejected. |
| Locale written `swahili`, `en-US`, `SW_KE` | Normalized to `sw`/`en` before rendering. |
| Credential keys `apiToken`, `from_address`, `api_url`, split `smtp_host`+`smtp_port` | Accepted as the obvious intended credential. |
| Empty-string credential values | Treated as absent (unset-env pattern); an empty key name is an explicit error. |
| Whitespace inside a Meta token, non-numeric WhatsApp phone-number ID, `BaseURL` already ending in `/messages` | Setup/config error naming the likely copy-paste problem. |
| HTTP JSON field typo (`recipent`) | HTTP 400 naming the unknown field instead of a missing-recipient error later. |
| Typoed `?channel=smss` / `?status=deliverd` query values | HTTP 400 with a did-you-mean suggestion instead of an empty list. |
| Webhook status typo (`deliverd`) on generic/flat WhatsApp webhooks | HTTP 400 with a suggestion instead of a silently ignored 200. |
| Sending after `Close()` | Clear `client is closed` error instead of silently messaging into a closed store. |
| A custom provider whose `Send` panics | Recorded as a failed attempt; fallback providers still deliver. |
| CLI typo (`kenya-notify sned`), stray positional args, `--channel smss` | Suggestion / explicit rejection instead of running with empty values. |

## Send errors

| Message / status | Meaning | Fix |
| --- | --- | --- |
| `invalid sms recipient` / `ErrInvalidPhone` | The phone number is not a valid Kenyan mobile number. | Use `0712345678`, `+254712345678`, `254712345678` or `712345678`. Check with `kenyanotify.Normalize`. |
| `invalid email recipient` | An email channel send used a phone number. | Use an address like `name@example.co.ke`. |
| `push recipient (device token) is required` | Push channel used an empty token. | Put the device token in `To`. |
| `no provider configured for channel email` | That channel wasn't included in setup. | Add `EmailProvider`, or don't send to that channel. |
| `all delivery attempts failed` | Every provider rejected the message. | Read `message.Attempts` and `message.FailureReason` for the exact provider error. |
| `ErrRecipientOptedOut` | The recipient sent STOP/TOKA. | Do not message them again unless they consent again. You can review with `IsOptedOut`. |
| `ErrQuietHoursBlocked` | A marketing message was attempted between 19:00 and 07:00 EAT. | Use `DeferQuiet: true` and run the scheduler. |
| `ErrRateLimitExceeded` | Too many messages to one recipient in an hour. | Raise `WithRateLimit(n)` or wait. |
| `ErrIdempotencyConflict` / HTTP 409 | The key is already reserved for a different send. | Retry with the original request. Use a new key for a separate business event. |

## Provider error codes

Use `kenyanotify.ErrorCodeOf(err)` to see the code, and
`kenyanotify.IsRetryable(err)` to decide whether to try again.

| Code | Usual cause | Fix |
| --- | --- | --- |
| `authentication_failed` | Wrong or expired API key/token. | Check the provider dashboard. For Meta, generate a new permanent token. |
| `authorization_failed` | The key is valid but not allowed for this action. | Check account permissions and sender-ID approval. |
| `invalid_recipient` | Bad number, or a number the provider cannot route. | Normalise the number and check the carrier. |
| `insufficient_funds` | No credit or balance. | Top up the provider account. |
| `rate_limited` | Too many requests to the provider. | Wait and retry; `IsRetryable` will be true. |
| `rejected` | The provider refused the message (e.g. Meta 24-hour window rule). | Use an approved template for WhatsApp, or check the sender ID. |
| `timeout` / `unavailable` | Network problem or provider outage. | Check whether the provider accepted the message before resending. |
| `invalid_config` | Missing endpoint, sender or address. | Read the error text; it names the missing field. |

Use provider error codes for logs. Limit access to stored attempts and
failure details, which can contain information from the provider.

## Webhook problems

| Symptom | Fix |
| --- | --- |
| HTTP 401 with `invalid WhatsApp X-Hub-Signature-256` | Set `AppSecret` in `WhatsAppSetup` to the same app secret used in Meta, and paste the raw body without re-serialising JSON. |
| HTTP 401 with `invalid generic webhook signature` | Set `GenericSecret` and send `X-Kenya-Notify-Signature: sha256=<hex HMAC>` computed over the exact raw body. |
| Meta GET challenge fails | Set `VerifyToken` and check `hub.mode=subscribe`, `hub.verify_token` and `hub.challenge`. |
| Status stays `sent` | Check the callback configuration, tenant binding, provider name and `provider_message_id`. |
| STOP/TOKA not recorded | Inbound replies must arrive via a webhook with `inbound_text` (generic) or a Meta message event. |

## Useful checks

```bash
# Show all provider names and required credentials
./bin/kenya-notify providers

# Check phone formatting
./bin/kenya-notify normalize --phone 0712345678

# Run database/HTTP/compliance checks
./bin/kenya-notify verify

# Check the audit chain
./bin/kenya-notify verify-audit --db-dialect sqlite --db-dsn notify.db --tenant my-tenant
```

In Go, inspect a failed message directly:

```go
if msg != nil && (err != nil || msg.Status == kenyanotify.StatusFailed) {
    fmt.Println(msg.FailureReason)
    for _, a := range msg.Attempts {
        fmt.Printf("%s: %s (%d ms)\n", a.Provider, a.Error, a.LatencyMs)
    }
}
```

If you are still stuck, include the error code, the provider name, the
`Attempts` list and the output of `kenya-notify providers` when asking for help.
Never include real API keys.
