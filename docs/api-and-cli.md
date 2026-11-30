# Command line tool and HTTP API

You can use Kenya Notify as a Go library, as a command-line tool, or as an HTTP
server that other languages can call.

## 1. Build the command line tool

```bash
go build -o bin/kenya-notify ./cli
```

Then run `./bin/kenya-notify <command>`.

### Useful commands

| Command | What it does |
| --- | --- |
| `providers` | Lists every provider, its channel, credentials and notes. Add `--channel sms` or `--channel email` to filter. |
| `routes` | Lists the HTTP endpoints. Add `--category webhooks` to see just webhooks. |
| `normalize --phone 0712345678` | Shows the international format and the network. |
| `send --to 0712345678 --channel sms --body "Hello"` | Sends using the sandbox (no real delivery). |
| `migrate --db-dialect sqlite --db-dsn notify.db` | Creates the database tables. |
| `verify` | Runs an isolated sandbox workflow. With `--base-url` it runs stateless HTTP checks. |
| `verify-audit --tenant gck` | Reads the tenant's audit chain and checks the hashes. |
| `serve` | Starts the sandbox HTTP API and Studio at `127.0.0.1:8092`. |

Examples:

```bash
./bin/kenya-notify providers --channel sms
./bin/kenya-notify normalize --phone 0712345678
./bin/kenya-notify verify
./bin/kenya-notify serve --db-dialect sqlite --db-dsn sandbox.db
```

## 2. Serve the HTTP API from Go

For a live provider, configure `WithHTTPBearerToken(token)` when constructing
the client. A host that authenticates callers and enforces tenant access can
instead use `WithTrustedHTTPMiddleware()` and wrap the handler. The bundled
CLI takes its token from `KENYA_NOTIFY_API_TOKEN` and requires one if you bind
to a network address outside loopback. See [production deployment](production.md).

```go
mux := http.NewServeMux()
if err := client.Mount(mux, "/api/notify"); err != nil {
    log.Fatal(err)
}
server := &http.Server{
    Addr:              "127.0.0.1:8092",
    Handler:           mux,
    ReadHeaderTimeout: 5 * time.Second,
    ReadTimeout:       10 * time.Second,
    WriteTimeout:      75 * time.Second,
    IdleTimeout:       time.Minute,
    MaxHeaderBytes:    32 << 10,
}
log.Fatal(server.ListenAndServe())
```

The base URL for the examples is `http://localhost:8092/api/notify`. Use
`http://localhost:8092` with the CLI. Studio is at `<base>/ui/`. Enter the
API token in Studio when the service requires one.

### Send a message with curl

```bash
curl -X POST http://localhost:8092/api/notify/v1/messages \
  -H "Authorization: Bearer $KENYA_NOTIFY_API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{
    "tenant_id": "my-tenant",
    "recipient": "0712345678",
    "channel": "sms",
    "category": "transactional",
    "body": "Your code is 123456"
  }'
```

The response is the saved message, including `id`, `status` and `provider`.
Use the same bearer header for the following administrative requests on a
token-protected service.

Supply `idempotency_key` to replay the same send within one tenant. A
different normalized request with a key already in use returns HTTP 409.

Other common calls:

```bash
# Check a phone number
curl -X POST http://localhost:8092/api/notify/v1/phone/normalize \
  -H 'Content-Type: application/json' -d '{"phone":"0712345678"}'

# List messages
curl 'http://localhost:8092/api/notify/v1/messages?tenant_id=my-tenant'

# Check whether someone opted out
curl 'http://localhost:8092/api/notify/v1/optouts/check?tenant_id=my-tenant&recipient=0712345678'

# Preview a template
curl -X POST http://localhost:8092/api/notify/v1/templates/render \
  -H 'Content-Type: application/json' \
  -d '{"tenant_id":"my-tenant","code":"otp_verify","locale":"en","vars":{"code":"123456"}}'

# Health check
curl http://localhost:8092/api/notify/health
```

A full list is returned by `GET /v1/routes`. Unknown URLs return a suggestion
for the closest real route, which is handy when you mistype an endpoint.
`GET /v1/messages` and `GET /v1/audit` accept `limit` (1–500, default 100)
and `offset`. Use `next_offset` from the response for the next page. The
health endpoint reports process liveness. `POST /v1/verify/run` uses an
isolated in-memory sandbox.

## 3. Webhooks (delivery reports and replies)

A **webhook** is a URL the provider calls when something happens. Enable each
callback by setting its secret. Callbacks with no configured secret return 401.

| Provider | Webhook path |
| --- | --- |
| Meta WhatsApp | `POST /v1/webhooks/whatsapp` |
| Africa's Talking | `POST /v1/webhooks/africastalking` |
| Most others | `POST /v1/webhooks/generic` |

Set the secrets when constructing the client:

```go
client, err := kenyanotify.NewSetup(kenyanotify.SetupConfig{
    WhatsApp: &kenyanotify.WhatsAppSetup{
        AccessToken: token, PhoneNumberID: id,
        AppSecret:   os.Getenv("META_APP_SECRET"),   // verifies X-Hub-Signature-256
        VerifyToken: os.Getenv("META_VERIFY_TOKEN"), // Meta's GET challenge
    },
    WebhookSecrets: kenyanotify.WebhookSecrets{
        TenantID:             "my-tenant",
        AfricasTalkingSecret: os.Getenv("AT_WEBHOOK_SECRET"),
        GenericSecret:        os.Getenv("DLR_SECRET"),
    },
})
```

The tenant binding applies to Meta and Africa's Talking. Omit the
`tenant_id` query parameter or use the configured tenant. An Africa's
Talking or generic callback adapter must include
`X-Kenya-Notify-Signature: sha256=<hex HMAC-SHA256 of the raw body>`.
If a provider does not generate this header, authenticate the provider at a
trusted adapter before signing and forwarding its callback. Meta sends
`X-Hub-Signature-256` itself.

For the generic webhook, send a JSON body like:

```json
{
  "tenant_id": "my-tenant",
  "provider": "mobilesasa",
  "provider_message_id": "mbs-123",
  "status": "delivered",
  "recipient": "254712345678"
}
```

Receipts match the tenant, the provider name stored on the message and the
provider's message ID. Acknowledgements contain an accepted count. Inbound
`STOP` or `TOKA` replies record an opt-out. Request bodies larger than 1 MiB
return HTTP 413 by default.

A delivery receipt can arrive before its provider ID is saved. If a receipt
has no matching send, the endpoint returns HTTP 503 so the provider or
callback adapter can retry it.

Meta's GET challenge passes `hub.mode=subscribe`, `hub.verify_token` and
`hub.challenge`. On a valid token the endpoint returns the challenge as text.

## 4. Batch sending

```bash
curl -X POST http://localhost:8092/api/notify/v1/messages/batch \
  -H 'Content-Type: application/json' \
  -d '{"messages":[{"tenant_id":"gck","recipient":"0712345678","channel":"sms","body":"Hi"},
                   {"tenant_id":"gck","recipient":"0722000000","channel":"sms","body":"Hello"}]}'
```

Provide 1–100 messages. The response returns `succeeded` and `failed` counts.

## 5. Scheduled messages

Run up to 100 due scheduled messages per call.

```bash
curl -X POST http://localhost:8092/api/notify/v1/messages/process-scheduled \
  -H 'Content-Type: application/json' -d '{"tenant_id":"my-tenant"}'
```

The worker checks opt-outs and quiet hours again before dispatching. Run this
endpoint periodically to deliver scheduled messages.
