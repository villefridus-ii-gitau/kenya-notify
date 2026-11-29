# ADR-001: Keyed idempotency and jurisdiction adapters

## Status
Accepted.

## Context
Concurrent retries of the same notification could duplicate delivery;
country-specific telecom constraints were not explicit.

## Decision
- Keep keyed locks plus a durable idempotency lookup for sends; do not add a
  second in-process coalescer (the existing lock already serializes).
- `jurisdiction` adapters own per-country message limits, channels and sender
  ID requirements; unknown countries fail closed.

## Consequences
The lock path is now covered by concurrency and cancellation tests. New
markets are added as adapters rather than conditionals in the engine.
