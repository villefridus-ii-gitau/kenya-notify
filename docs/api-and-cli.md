# CLI & HTTP REST API Reference (`kenya-notify`)

## CLI
- `kenya-notify routes [--category ...]`
- `kenya-notify normalize --phone 0712345678`
- `kenya-notify migrate --db-dialect sqlite --db-dsn notify.db --table-prefix kn_`
- `kenya-notify send --to 0712345678 --channel sms --body "..."`
- `kenya-notify verify [--db-dialect sqlite --db-dsn notify.db]`
- `kenya-notify verify-audit --db-dialect sqlite --db-dsn notify.db --tenant gck`
- `kenya-notify serve --addr :8092 [--db-dialect sqlite --db-dsn notify.db]`

## HTTP Mount & Predefined Routes
Mount onto any host Go server via `api.Mount(mux, hub, api.MountOptions{Prefix: "/api/notify"})`. Studio UI is served at `<prefix>/ui/`, and unknown endpoints return smart typo suggestions alongside `/v1/routes`.
