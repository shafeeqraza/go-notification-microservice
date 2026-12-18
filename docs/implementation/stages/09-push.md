# 09 · OneSignal push notifications

[All stages](../README.md) · [Previous](08-inbox.md) · [Next](10-email.md)

**Goal** — Submit a push notification to the intended recipient through OneSignal while keeping the inbox as the durable record. Requires stage 07 delivery claims and an agreed mapping from internal user ID to OneSignal identity.

## Contract and dependencies

The client application must associate the authenticated user with the agreed OneSignal external ID, handle sign-out and request device permission. The gateway and service must use the same stable ID namespace. The notification service owns message submission. It never stores a device token supplied by a sending service.

| Application value | OneSignal request |
| --- | --- |
| Recipient ID | One entry in `include_aliases.external_id` with `target_channel` set to `push` |
| Subject and body | Approved language entries in `headings` and `contents` |
| Notification ID | Small data field for opening the inbox item |
| Stored delivery UUID | `idempotency_key` reused across submissions |

Use the [OneSignal push API contract](https://documentation.onesignal.com/reference/push-notification). Never fall back to a broad segment when a user has no subscription. Limit lock-screen text to approved content and omit sensitive metadata. Keep credentials and application IDs separate across environments.

## Files and implementation sequence

1. Define the channel sender contract in `internal/notification/application/`. Add `internal/delivery/onesignal/client.go`, payload mapping, response classification and fixture tests. Supply credentials through `internal/config/`.
2. Require the configured application ID and secret when enabling push. Set a fixed trusted endpoint, authenticated TLS, bounded response reads, reusable HTTP connections and a total deadline below the delivery lease.
3. Before the first call, persist a UUID and first-attempt time in PostgreSQL. Map the stored notification into a deterministic request. Never regenerate the key on timeout, process restart or broker redelivery.
4. Send exactly one HTTP submission per worker attempt. Parse the provider response into an acceptance reference or safe error. Avoid automatic client retries that bypass the attempt ledger.
5. Return a typed outcome to the worker. The worker owns the result transaction, retries and ACK. Record acceptance separately from user receipt or read status.

## Failure policy

| Provider result | Planned decision |
| --- | --- |
| Valid creation response with message ID | Persist `accepted` and provider ID |
| No eligible subscription or invalid target | Record a terminal reason and leave the inbox accessible |
| Invalid credentials or application configuration | Pause affected submissions, alert and preserve work for recovery |
| Rate limit, temporary server error or network uncertainty | Schedule delayed retry with the same key, respecting any provider minimum delay |
| Unclear response after submission | Record uncertainty and retry only within the safe key window |

OneSignal retains notification idempotency keys for [30 days](https://documentation.onesignal.com/reference/idempotent-notification-requests). Stop automatic replay before that window expires and escalate older uncertain sends for review. Bound concurrency per provider across replicas and monitor rate limits, no-target results, accepted requests and latency.

## Acceptance checks

- [ ] A mock server receives the intended alias, approved fields and a stable UUID. No credentials, raw payloads or recipient IDs appear in logs.
- [ ] Simulate acceptance followed by a lost reply. Retrying uses the original key and produces a single logical push in a deduplicating fake.
- [ ] Verify unknown alias, missing subscription, invalid credentials, 429, 5xx, timeout and expiry of the retry window.
- [ ] In a dedicated test application, verify a consenting test device opens the right inbox item and a signed-out user receives no cross-account data.

## Decisions for review

Agree on the external ID namespace, device association owner, permitted preview content, language fallback and production rate budget. Delivery receipts and click tracking are separate future features.

**Next stage** [10 · SMTP email](10-email.md)
