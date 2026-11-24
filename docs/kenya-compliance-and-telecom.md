# Kenyan Telecom Normalization, DPA §37 & CA Quiet Hours

- **Kenyan Prefixes (`phone.Normalize`)**: Accepts `07xx`, `01xx`, `7xx`, `1xx`, `254...`, `+254...` and classifies Safaricom, Airtel, Telkom, Equitel, and Faiba prefixes.
- **Communications Authority Quiet Hours**: Promotional `marketing` notifications are blocked (`422`) or automatically scheduled for `07:00 EAT` (`defer_on_quiet_hours: true`) when initiated between `21:00` and `07:00` East Africa Time (`UTC+3`).
- **Kenya DPA 2019 §37 Opt-Out**: Inbound webhooks matching `STOP`, `UNSUBSCRIBE`, `CANCEL`, `TOKA`, `SIMAMA`, `ACHA`, or `JIONDOE` immediately persist a channel/all `OptOutRecord` and append a PII-redacted SHA-256 audit entry.
