# Providers, Multi-Channel Fallback & Bilingual Templates

- Register multiple providers across `whatsapp`, `sms`, `email`, and `push` in priority order.
- Set `FallbackChannels: []store.Channel{store.ChannelSMS}` on `SendRequest`: if WhatsApp times out or rejects, `engine.Engine` records the failed `DeliveryAttempt` and transparently cascades to Africa's Talking / Safaricom SMS.
- Use `templates.Registry` (`en` & `sw`) with automatic `sw -> en` fallback and GSM-7 (160/153 chars) vs UCS-2 (70/67 chars) segment estimation.
