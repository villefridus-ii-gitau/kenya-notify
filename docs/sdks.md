# SDKs (Go, Python, TypeScript)

- **Go (module root, `github.com/kenya-notify/kenya-notify`)**: The recommended
  import-and-use facade — package-level helpers (`Normalize`, `Send`,
  `SMSSegments`, `IsStop`, `InQuietHours`) and `New(...)` with functional options.
  See [`docs/package.md`](package.md). `sdk/go` re-exports the same facade for
  callers on the older SDK path (`sdk.NewHub`, `sdk.NewClient`, `sdk.Mount`).
- **Python (`sdk/python`)**: Zero-dependency `KenyaNotifyClient`, `normalize_kenyan_phone`, `redact_kenya_pii`.
- **TypeScript (`sdk/typescript`)**: Zero-dependency `KenyaNotifyClient` and `normalizeKenyanPhone` using native `fetch`.
