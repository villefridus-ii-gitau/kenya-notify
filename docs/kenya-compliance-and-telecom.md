# Kenyan phone numbers and messaging rules

This page explains the Kenya-specific behaviour in plain language. You do not
need to implement any of it — the library does it for you.

## 1. Phone numbers

Kenyan mobile numbers can be written in several ways. All of these are accepted:

| You pass | Library stores | Network found |
| --- | --- | --- |
| `0712345678` | `+254712345678` | safaricom |
| `+254712345678` | `+254712345678` | safaricom |
| `254712345678` | `+254712345678` | safaricom |
| `712345678` | `+254712345678` | safaricom |

```go
p, err := kenyanotify.Normalize("0712345678")
fmt.Println(p.E164, p.Carrier) // +254712345678 safaricom
```

Recognised networks are Safaricom, Airtel, Telkom, Equitel and Faiba. If the
number is invalid, you get `kenyanotify.ErrInvalidPhone`.

For logs and screens use `kenyanotify.Mask("0712345678")`, which hides the
middle digits.

SMS providers receive the number in the format they expect (international
`+254...`, local `07...` or `2547...`) — you never have to convert it yourself.

## 2. Opt-outs (STOP / TOKA)

Kenya's Data Protection Act (2019) requires businesses to stop messaging people
who withdraw consent. The library treats these words as opt-outs in English and
Swahili:

`STOP`, `UNSUBSCRIBE`, `CANCEL`, `TOKA`, `SIMAMA`, `ACHA`, `JIONDOE`

When a reply like this arrives through a webhook, the library:

1. Saves an `OptOutRecord` for that recipient,
2. Blocks future messages to them,
3. Writes a redacted entry to the audit trail.

You can check or manage this yourself:

```go
opted, err := client.IsOptedOut(ctx, "0712345678")
rec, err := client.RecordOptOut(ctx, "0712345678", "STOP")
```

Emergency messages are still allowed through, as the law permits.

## 3. Promotional quiet hours

The Communications Authority of Kenya discourages promotional SMS between
**21:00 and 07:00 East Africa Time (UTC+3)**.

The library applies this to messages with `Category: marketing`:

- By default the send is blocked and returns `ErrQuietHoursBlocked`.
- With `DeferQuiet: true`, the message is saved as `scheduled` for 07:00 EAT and
  sent automatically when you call `ProcessScheduled` (for example from a
  background job or via the HTTP endpoint).

```go
msg, err := client.Send(ctx, kenyanotify.SendOptions{
    To: "0712345678", Body: "Sale starts tomorrow",
    Category: kenyanotify.CategoryMarketing,
    DeferQuiet: true,
})
// msg.Status == "scheduled" if it is currently night time in Kenya
```

Transactional messages (OTPs, receipts, alerts) and emergencies are not held back.

```go
if kenyanotify.InQuietHours(time.Now()) {
    fmt.Println("next send window:", kenyanotify.NextWindow(time.Now()))
}
```

## 4. What you still need to do

The library enforces the rules, but you must set up the inputs:

- Point your provider's webhook URL at your running server so replies and
  delivery reports arrive. See [CLI and HTTP API](api-and-cli.md).
- Register a branded sender ID with the telco if you want messages to show your
  company name. This is done in the provider's dashboard, not in code.
- Approve WhatsApp message templates in Meta Business Suite before sending
  outside the 24-hour customer-service window.

## 5. Cost estimates

`kenyanotify.SMSSegments(text)` returns the number of SMS parts, the encoding
and an estimated cost in Kenyan shillings. A normal GSM-7 message fits 160
characters (153 when joined into a longer message); text with emoji or some
non-Latin characters uses UCS-2 and fits only 70 (67) characters, so it can cost
more parts. Actual billing is done by your provider.
