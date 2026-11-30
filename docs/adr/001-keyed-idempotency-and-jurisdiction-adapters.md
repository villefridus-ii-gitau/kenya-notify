# ADR-001: Keyed idempotency and jurisdiction adapters

## Status
Accepted.

## Context
Concurrent retries of the same notification could duplicate delivery;
country-specific telecom constraints were not explicit.

## Decision
- Use keyed locks, a durable idempotency lookup and atomic SQL reservations
  for sends. Record the normalized request's fingerprint with the reservation
  so a different request with the same key fails.
- Host applications can use `jurisdiction` adapters to validate message
  limits, channels and sender ID requirements. The registry rejects unknown
  country codes. The delivery engine applies Kenyan phone and policy rules.

## Consequences
The lock path is now covered by concurrency and cancellation tests. New
markets are added as adapters rather than conditionals in the engine.
