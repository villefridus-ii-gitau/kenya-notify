# kenya-notify — Kenya Multi-Channel Notifications SDK

A modular, database-agnostic **Kenya Multi-Channel Notification Engine (SMS, WhatsApp, Email, Push)** aligned with Kenyan telecom carriers, **Kenya DPA 2019 §37 opt-out rules**, and **Communications Authority (CA) promotional quiet hours (21:00–07:00 EAT)**.

## Core Capabilities

- **Kenyan MSISDN Normalizer & Carrier Detection** ([`phone/phone.go`](phone/phone.go)): Normalizes `07..`/`01..`/`7..`/`+254..` into `+254XXXXXXXXX` / `254XXXXXXXXX`, identifies Safaricom, Airtel, Telkom, Equitel, and Faiba, and masks logs.
- **Pluggable Providers & Multi-Channel Fallback** ([`provider/`](provider/provider.go)): Africa's Talking Bulk SMS (`POST /version1/messaging` + DLR/inbound webhooks), Safaricom Bulk SMS, Meta WhatsApp Business Cloud API (`X-Hub-Signature-256`), SMTP/HTTP Email, FCM HTTP v1 Push, and Sandbox Mock.
- **Kenya DPA §37 & CA Compliance Guard** ([`compliance/compliance.go`](compliance/compliance.go)): Blocks marketing during 21:00–07:00 EAT (or auto-defers to 07:00 EAT), honors English (`STOP`/`UNSUBSCRIBE`) and Swahili (`TOKA`/`SIMAMA`/`ACHA`) opt-out keywords, while letting `emergency` & critical alerts through.
- **Bilingual (`en`/`sw`) Templates & GSM-7/UCS-2 Costing** ([`templates/templates.go`](templates/templates.go)).
- **Database-Agnostic Persistence** ([`store/`](store/store.go)): Shared Host SQL DB (`kn_` table prefix), Dedicated Notify DB, Split Audit DB (`store.SplitStore`), or NoSQL / In-Memory.
- **Immutable SHA-256 Audit Chain & Kenya PII Redactor** ([`audit/`](audit/audit.go), [`redaction/`](redaction/redaction.go)).
- **Predefined Routes, Smart 404 Suggestions, Embedded Studio UI (`/ui/`), CLI, Go/Python/TS SDKs**.

## Quick Start

```bash
go vet ./...
go test -race -cover ./...
go build -o bin/kenya-notify ./cli

./bin/kenya-notify verify --db-dialect sqlite --db-dsn ./notify.db --tenant gck
./bin/kenya-notify serve --addr :8092 --db-dialect sqlite --db-dsn ./notify.db
```

### Examples

- `go run ./examples/go/shared_db_app`
- `go run ./examples/go/separate_notify_db`
- `go run ./examples/go/multichannel_fallback`
- `go run ./examples/go/kenya_compliance_optout`
- `PYTHONPATH=sdk/python python3 examples/python/quickstart.py`
- `node examples/typescript/quickstart.ts`
