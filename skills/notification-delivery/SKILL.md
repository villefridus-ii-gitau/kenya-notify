# Notification delivery skill

## Trigger
Use when adding a provider, template, channel, compliance rule or delivery worker.

## Workflow
1. Read `docs/providers-and-templates.md` and `docs/kenya-compliance-and-telecom.md`.
2. Bind tenant and actor; keep PII out of logs and use the redaction package.
3. Preserve idempotency semantics: keyed locks plus durable idempotency lookup. Add concurrent tests for new locks.
4. Fail closed when a configured provider or template is missing.
5. Bound HTTP timeouts, response bodies and queue sizes for every outbound call.
6. Run `go test ./...` and `go test -race ./engine/...`.

## References
- `docs/DESIGN-DOC-TEMPLATE.md`, `docs/audit-checklists/RELEASE_GATE.md`
- `engine/engine.go`, `engine/keyedlocks_test.go`, `provider/`
