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

## Goal: misuse-proofing for every caller (2026-12-07)

**Objective:** assume everyone will use the library wrongly — misspelled
providers/channels/categories/credentials/locales, malformed phones and
emails, nil everything, panicking custom providers, copy-paste accidents —
and make each mistake a clear, actionable error (or a forgiving
normalization) instead of a panic, a silent mis-send, or an opaque
upstream failure. Commit at each coherent step.

- [x] Templates: missing/typoed variables fail the send (no `<no value>`
      OTPs), syntax validated at save, locale/code/category normalization.
- [x] Phones: dotted/tabbed separators, `00254` prefix, stray `+` rejected,
      01x ranges explicitly covered.
- [x] Engine/client: panicking providers recovered with fallback intact,
      typo hints everywhere, body-size/metadata/push-token guards,
      use-after-close errors, negative-option validation.
- [x] Providers: construction-time validation (From, SMTP host:port, Twilio
      callback, WhatsApp ID/token/BaseURL), empty-body refusal, structured
      errors, nil-context safety, header-injection rejection.
- [x] Setup/hub/SQL: common credential spellings accepted, blank values
      treated as absent, empty SQL dialect is an error, dialect typo hints.
- [x] HTTP API: strict JSON field checking, validated enum query params,
      honest 400/404/422 mapping, webhook status-typo rejection.
- [x] Stores/compliance/redaction/audit/jurisdiction: nil-safety and
      negative-filter guards, opt-out channel validation, separator-aware
      phone redaction, compound sensitive-key detection, depth-capped
      redaction recursion.
- [x] CLI/SDK/routes/verify: command and category suggestions, positional-arg
      rejection, BaseURL validation, SDK facade parity with the root package.

## Goal: CI completeness (2026-12-07)

**Assessment:** per-push Checks were strong for correctness gating but had
no stress testing, no coverage/lint gates, and no release builds. All gaps
closed:

- [x] Stress: nightly `-race -shuffle=on -count=5 ./...` workflow with
      benchmark smoke runs and 45s fuzzing per target; 9 fuzz targets and
      12 benchmarks added (fuzzing immediately found a redaction overlap
      bug, fixed and seeded as a regression corpus entry).
- [x] SQL job runs the full `./tests` package against real Postgres/MySQL
      instead of a single `-run` pattern.
- [x] Coverage: atomic coverprofile on Linux, total printed, 50% floor
      enforced (baseline ~54.5%), artifact uploaded per commit.
- [x] Lint: golangci-lint v2.15.0 pinned job + `.golangci.yml`; findings
      fixed (0 issues locally and in CI config).
- [x] Tests are cache-proof per push (`-count=1`, `-shuffle=on`) and the
      declared Go 1.26 minimum is verified with `GOTOOLCHAIN=local`.
- [x] Releases: tag-triggered workflow cross-compiles the CLI for
      linux/darwin/windows × amd64/arm64, stamps `kenya-notify version`
      via ldflags, checksums, and publishes a GitHub Release.
