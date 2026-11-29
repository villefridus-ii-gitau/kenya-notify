# Kenyan phone numbers and messaging rules

This page describes how Kenya Notify handles phone numbers, opt-outs and
scheduled marketing messages. Your application owns consent records and
message classification.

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

The carrier is inferred from the prefix. Use the result as an estimate because
subscribers can port numbers between carriers. Invalid mobile numbers return
`kenyanotify.ErrInvalidPhone`. [Communications Authority numbering resources](https://ca.go.ke/market-structure)

For logs and screens use `kenyanotify.Mask("0712345678")`, which hides the
middle digits.

SMS providers receive the number in the format they expect (international
`+254...`, local `07...` or `2547...`) — you never have to convert it yourself.

## 2. Opt-outs (STOP / TOKA)

Section 37 of Kenya's Data Protection Act governs commercial use of personal
data. The Data Protection (General) Regulations also cover objections to
direct marketing and how people can opt out. Keep a record of the consent or
other lawful authority that applies to your sends. [Data Protection Act, section 37](https://new.kenyalaw.org/akn/ke/act/2019/24/eng%402022-12-31/source.pdf) · [Data Protection (General) Regulations, regulations 8 and 14–18](https://www.odpc.go.ke/wp-content/uploads/2024/03/THE-DATA-PROTECTION-GENERAL-REGULATIONS-2021-1.pdf)

The library recognizes `STOP`, `UNSUBSCRIBE`, `CANCEL`, `END`, `QUIT`,
`TOKA`, `SIMAMA`, `ACHA` and `JIONDOE` at the start of a reply.

When a reply like this arrives through a webhook, the library:

1. Saves an all-channel `OptOutRecord` for that address or phone number.
2. Checks the record before sending, including scheduled messages and fallback channels.
3. Writes a redacted entry to the audit trail.

The guard blocks marketing and service messages when an opt-out matches the
channel or applies to all channels. Transactional sends respect all-channel
opt-outs. The emergency category bypasses these restrictions, so reserve it
for the situations your application authorizes. If you have multiple contact
details for the same person, apply their consent preferences to each one.

You can check or manage this yourself:

```go
opted, err := client.IsOptedOut(ctx, "0712345678")
rec, err := client.RecordOptOut(ctx, "0712345678", "STOP")
```

## 3. Promotional quiet hours

The Communications Authority's Consumer Protection Guidelines and Customer
Care Standards describe a **07:00–19:00 East Africa Time (UTC+3)** window for
SMS marketing by covered providers. The guidelines describe exceptions for
customer-initiated requests and express consent outside the window. [CA guidelines, section 6.2.2.5](https://www.ca.go.ke/node/828)

Kenya Notify uses the 07:00–19:00 window for marketing across its channels.

- By default the send is blocked and returns `ErrQuietHoursBlocked`.
- With `DeferQuiet: true`, the message is saved as `scheduled` for 07:00 EAT and
  becomes eligible for delivery when your worker calls `ProcessScheduled`.
  A worker that runs during quiet hours moves the message to the next window.

```go
msg, err := client.Send(ctx, kenyanotify.SendOptions{
    To: "0712345678", Body: "Sale starts tomorrow",
    Category: kenyanotify.CategoryMarketing,
    DeferQuiet: true,
})
// msg.Status == "scheduled" if it is currently night time in Kenya
```

The quiet-hours check applies to marketing messages. Opt-out and rate-limit
checks run independently.

```go
if kenyanotify.InQuietHours(time.Now()) {
    fmt.Println("next send window:", kenyanotify.NextWindow(time.Now()))
}
```

## 4. What you still need to do

- Keep consent records and include an appropriate way to opt out.
- Point your provider's webhook URL at your running server so authenticated replies and
  delivery reports arrive. See [CLI and HTTP API](api-and-cli.md).
- Register a branded sender ID with the telco if you want messages to show your
  company name. This is done in the provider's dashboard, not in code.
- Approve WhatsApp message templates in Meta Business Suite before sending
  outside the 24-hour customer-service window.

## 5. Cost estimates

`kenyanotify.SMSSegments(text)` returns the number of SMS parts, the encoding
and an estimated cost in Kenyan shillings. GSM-7 uses 160 septets for a single
part and typically 153 per part for multipart messages. Extended characters
such as `€` use two septets. Unicode messages use a 70/67 code-unit limit,
and supplementary characters such as most emoji use two code units. Confirm
the final segment count and billing with your provider.
