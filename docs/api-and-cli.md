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
| `verify` | Runs a health check covering database, HTTP routes and compliance rules. |
| `verify-audit --tenant gck` | Checks that the audit trail has not been tampered with. |
| `serve --addr :8092` | Starts the HTTP API and the small web UI. |

Examples:

```bash
./bin/kenya-notify providers --channel sms
./bin/kenya-notify normalize --phone 0712345678
./bin/kenya-notify verify --db-dialect sqlite --db-dsn notify.db --tenant gck
./bin/kenya-notify serve --addr :8092 --db-dialect sqlite --db-dsn notify.db
```

## 2. Serve the HTTP API from Go

```go
mux := http.NewServeMux()
err := client.Mount(mux, "/api/notify")
log.Fatal(http.ListenAndServe(":8092", mux))
```

Now the base URL is `http://localhost:8092/api/notify`. Without a prefix,
endpoints start at the root. A small web UI is at `<base>/ui/`.

### Send a message with curl

```bash
curl -X POST http://localhost:8092/api/notify/v1/messages \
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

## 3. Webhooks (delivery reports and replies)

A **webhook** is a URL the provider calls when something happens. Configure
these in your provider dashboards:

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
    WebhookSecrets: kenyanotify.WebhookSecrets{GenericSecret: os.Getenv("DLR_SECRET")},
})
```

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

with header `X-Kenya-Notify-Signature: sha256=<HMAC of the raw body>`.

What happens next:

- The message status is updated to `delivered`, `read` or `failed`.
- An inbound `STOP` / `TOKA` reply creates an opt-out automatically.
- Signature failures are rejected, and bodies larger than 1 MiB are refused.

For Meta's GET verification challenge, set the `hub.verify_token` query value to
your configured verify token; the endpoint returns the `hub.challenge` value.

## 4. Batch sending

```bash
curl -X POST http://localhost:8092/api/notify/v1/messages/batch \
  -H 'Content-Type: application/json' \
  -d '{"messages":[{"tenant_id":"gck","recipient":"0712345678","channel":"sms","body":"Hi"},
                   {"tenant_id":"gck","recipient":"0722000000","channel":"sms","body":"Hello"}]}'
```

Returns `succeeded` and `failed` counts.

## 5. Scheduled messages

Promotional messages deferred because of quiet hours can be flushed with:

```bash
curl -X POST http://localhost:8092/api/notify/v1/messages/process-scheduled \
  -H 'Content-Type: application/json' -d '{"tenant_id":"my-tenant"}'
```
