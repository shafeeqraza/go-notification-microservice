# 05 · Notification creation and transactional outbox

[All stages](../README.md) · [Previous](04-jwt-access.md) · [Next](06-publisher.md)

**Goal** — Accept one notification durably even when the gateway loses the response. This stage depends on the stage 02 schema and stage 04 trusted service identities.

## Request and response contract

The gateway sends `POST /api/v1/notifications` with a service bearer token, `Content-Type: application/json` and a stable `Idempotency-Key`. Its outbox owns retries until a valid acceptance arrives. The body below is a proposed example.

```json
{
  "recipient_id": "u-42",
  "type": "okr.assigned",
  "subject": "You have a new objective",
  "body": "Review the quarterly retention objective.",
  "channels": ["push", "email"],
  "email": "recipient@example.com",
  "metadata": {"objective_id": "obj-17"}
}
```

Always create the inbox entry. Require an explicit array of unique external channels. An empty array means inbox only. When email is requested, require one address provided by a trusted caller authorized to use that address. Omit it otherwise. Validate a nonblank recipient, type, subject and body. Reject duplicate JSON keys, unknown fields, unsupported channels, header injection, invalid addresses and unbounded metadata.

Proposed starting limits are a 64 KiB total body, 200 characters for the subject, 8,000 for the body, 16 metadata pairs of bounded strings and a 128-byte key. Check provider-specific constraints before enabling each channel. No templates, recipient lookups, arbitrary sender fields or bulk requests in this version.

A successful first request and a matching replay return HTTP 202 with the same receipt.

```json
{"notification_id":"6c173703-10bf-47ed-87f1-334ecbaf31bd"}
```

## Files and transaction design

1. `internal/transport/http/create.go` authenticates, bounds and decodes the request. Derive `source_service` from the verified principal. Never accept it from JSON.
2. `internal/notification/domain/notification.go` validates channel rules. `internal/notification/application/accept.go` creates a canonical representation and a versioned SHA-256 fingerprint. Sort channels and metadata keys. Preserve meaningful string content and include the recipient, destination and all delivery-affecting fields. Exclude headers, token and trace IDs.
3. `internal/postgres/accept.go` starts a transaction. Generate a notification ID and attempt to reserve the unique caller and key using conflict-safe insertion. On a conflict, read the committed receipt in a fresh statement under Read Committed isolation. Compare using its fingerprint version. If a concurrent transaction rolls back, retry the reservation within the deadline.
4. For a new reservation, insert the notification, one delivery per external channel with stable provider keys, and one initial event covering those deliveries. Inbox-only requests create no external deliveries or event. Roll back the entire transaction on any failure.
5. Commit before responding. For a matching replay return the stored ID without writing more records. For an uncertain commit, let the gateway resolve the result with the same key. The HTTP request path makes no RabbitMQ or provider calls.

## Failure contract

| Event | API outcome | Gateway responsibility |
| --- | --- | --- |
| Bad request, missing key or over limit | 400, 413, 415 or 422 with safe field errors | Correct the request |
| Invalid identity or permissions | 401 or 403 | Refresh credentials or fix access |
| Same caller and key with changed content | 409 `idempotency_conflict` | Investigate key reuse |
| Database unavailable, timeout or uncertain commit | 503 where possible, otherwise no usable receipt | Retain the request and retry with the same key |
| Crash after commit or invalid 202 body | Gateway lacks a valid ID | Retry until the original ID is returned |
| Broker unavailable after commit | 202 with ID | Close the gateway row. The notification publisher owns recovery. |

## Scale and acceptance checks

Keep transactions short and bound pool waits. Defer per-caller rate limits. Refuse new work before storage is exhausted. Preserve successful receipt lookups during overload where possible.

- [ ] Race 100 identical POSTs. All successful replies carry one ID. The example produces one receipt, one inbox entry, two deliveries and one initial event.
- [ ] Reordering channels and metadata keys preserves the ID. Changing the recipient, email or body with the same key returns 409.
- [ ] Inject a crash before commit, immediately after commit and during an ambiguous commit. Retry each case and verify one final notification.
- [ ] Test inbox-only, single-channel, invalid recipients, malformed inputs, broker outage and independent callers using the same key.
- [ ] The gateway marks its row acknowledged only after validating the notification ID and persisting it under its own lease.

## Decisions for review

Confirm the request fields, limits, empty-channel behavior, error codes and the caller’s responsibility for recipient-to-email mapping. Agree how long the gateway may replay a request before receipts can expire.

**Next stage** [06 · RabbitMQ publisher](06-publisher.md)
