# Goal: one-line, provider-flexible Kenya Notify

**Objective (from user, 2026-11-26):** Make the library simple enough that a user
supplies only a Meta WhatsApp API key and chooses an SMS provider and an email
provider; everything is wired up for them with good error reporting. Africa's
Talking is too expensive, so add cheap Kenyan bulk SMS alternatives plus
international providers (including Twilio and email APIs). Work until achieved.

## Acceptance criteria

- [x] Native Meta WhatsApp Business Cloud API provider — text/template/button sends
      and real Meta webhook parsing wired into the HTTP API.
- [x] Kenyan bulk SMS providers added: TextSMS, HostPinnacle, Hostraha, Mobile Sasa,
      Celcom Africa, Statum, MSpace, (plus existing Africa's Talking & Safaricom).
- [x] Other bulk SMS providers: Twilio, TalkSasa, Bulkit, Xcobean, generic gateway.
- [x] Bulk email providers added: MSpace, Celcom Africa, Xcobean, Tekhook, Bulkit,
      TalkSasa, Robil World, plus international Resend, SendGrid, Zoho Mail,
      Postmark, Mailgun and generic HTTP/SMTP.
- [x] Ergonomic setup: `QuickStart` / `NewSetup` take a Meta API key + chosen
      SMS/email providers; validation errors are aggregated and actionable,
      including strict rejection of missing or misplaced credentials per provider.
- [x] Provider catalog / discovery via `AvailableProviders()` and `kenya-notify providers`.
- [x] Good, structured, PII-safe error reporting (`provider.Error`) across all transports.
- [x] Exposed through the top-level package and `sdk/go`; documented in README and
      `docs/providers-and-templates.md`.
- [x] Defensive misuse handling: name/channel/category typo hints, credential
      typo hints, strict channel/recipient checks, nil-safety and no silent
      sandbox fallback in `NewSetup`.
- [x] Beginner documentation: README rewritten as an entry point, plus
      `docs/getting-started.md`, `docs/troubleshooting.md` and rewritten guides
      for packages, providers, compliance, API/CLI, SDKs and architecture.
- [x] Final verification: `go vet ./...` and `go test -race ./...` pass.
