# SDKs: Go, Python and TypeScript

There are two different ways to use this project:

- **Go library** — runs inside your Go program. It owns the database, providers
  and webhooks directly. This is the most complete option and the recommended
  one for Go applications.
- **Python / TypeScript clients** — small HTTP clients. They call a Kenya Notify
  server that you start separately, so they are useful when your app is written
  in another language.

## Go

```bash
go get github.com/kenya-notify/kenya-notify
```

```go
package main

import (
    "context"
    "fmt"

    kenyanotify "github.com/kenya-notify/kenya-notify"
)

func main() {
    p, err := kenyanotify.Normalize("0712345678")
    if err != nil { panic(err) }
    fmt.Println(p.E164, p.Carrier)

    msg, err := kenyanotify.Send(context.Background(), "0712345678", "Hello")
    if err != nil { panic(err) }
    fmt.Println(msg.ID, msg.Status)
}
```

For real messages use `QuickStart` with your keys — see
[getting started](getting-started.md). The alternative import path
`github.com/kenya-notify/kenya-notify/sdk/go` mirrors the same API if your
project already uses it.

Go examples:

```bash
go run ./examples/go/first_message
go run ./examples/go/quickstart_providers
go run ./examples/go/multichannel_fallback
```

## Python

The Python package has no dependencies and can normalise numbers without a
server:

```python
from kenya_notify import normalize_kenyan_phone, redact_kenya_pii

print(normalize_kenyan_phone("0712345678"))  # +254712345678
print(redact_kenya_pii("Call 0712345678"))   # Call [REDACTED_PHONE]
```

To send messages, start the Go server first:

```bash
./bin/kenya-notify serve --addr :8092
```

Then:

```python
from kenya_notify import KenyaNotifyClient

client = KenyaNotifyClient("http://localhost:8092")
print(client.health())

client.send({
    "tenant_id": "gck",
    "recipient": "0712345678",
    "channel": "sms",
    "body": "Habari",
})
```

Run the sample:

```bash
PYTHONPATH=sdk/python python3 examples/python/quickstart.py
# set KN_URL=http://localhost:8092 to exercise live HTTP calls
```

## TypeScript

The TypeScript package uses the browser/Node `fetch` API and has no
dependencies:

```ts
import { KenyaNotifyClient, normalizeKenyanPhone } from './sdk/typescript/index.ts';

console.log(normalizeKenyanPhone('0712345678')); // +254712345678

const client = new KenyaNotifyClient('http://localhost:8092');
console.log(await client.health());

await client.send({
  tenant_id: 'gck',
  recipient: '0712345678',
  channel: 'sms',
  body: 'Habari',
});
```

Run the sample with a TypeScript runner such as `tsx`:

```bash
npx tsx examples/typescript/quickstart.ts
```

## Which one should I use?

| Situation | Use |
| --- | --- |
| Your app is written in Go | The root Go package (`QuickStart` / `New`). |
| Your app is in Python or TypeScript and you want one central notification service | Run the Go HTTP server and use the small client SDK. |
| You just want to normalise numbers or check Kenyan rules | The helper functions in any language; they work offline. |

See [CLI and HTTP API](api-and-cli.md) for all endpoints and webhook setup.
