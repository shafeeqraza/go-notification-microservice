# 05 · Notification creation and transactional outbox

[All stages](../README.md) · [Previous](04-jwt-access.md) · [Next](06-publisher.md)

**Status** — Implemented in development and production modes. The POST returns a durable JSON receipt. A caller that loses the response can retry and recover the same notification ID.

**Scope** — Commit the inbox item and any work needed for external delivery in PostgreSQL. HTTP 202 means the service has accepted responsibility for that work. Publishing starts in [Stage 06](06-publisher.md), delivery in [Stage 07](07-worker.md) and inbox reads in [Stage 08](08-inbox.md).

## Decisions and assumptions

| Decision | Stage 05 plan |
| --- | --- |
| Recipient identity · agreed | Keep `recipient_id` as the sole, opaque string identifier. No organization or employee fields, lookup or ID conversion. |
| Email ownership · agreed | Each authorized sending service supplies the correct address for the recipient. The API checks syntax. It cannot verify ownership. |
| Identity scope · deployment constraint | User IDs are not globally unique today. Only serve one unambiguous recipient namespace per deployment. Before sharing an inbox or push target across overlapping IDs, establish a unique identity mapping and migrate existing records. |
| Email storage | Keep the encrypted destination column. See [mailbox key setup](../../../README.md#acceptance-configuration). |
| Replay age · planning default | Allow gateway replay for up to 30 days from first submission, including outages and manual recovery. Confirm with the gateway owner. Keep automated deletion disabled. |

The limits and error mappings below apply to the Go API. A future gateway must preserve the original verified sender across retries.

## Request and response contract

An authorized service can call Envoy directly. When the gateway is connected, its outbox owns retries until it persists a valid receipt. Generate the key once per intended notification and reuse it with the same payload, including after token refresh.

```http
POST /api/v1/notifications HTTP/1.1
Authorization: Bearer <service-token>
Content-Type: application/json
Idempotency-Key: 550e8400-e29b-41d4-a716-446655440000
```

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

| Input | Validation |
| --- | --- |
| Body | One UTF-8 JSON object within `HTTP_MAX_BODY_BYTES` (default 64 KiB). Reject trailing data, unknown or incorrectly cased fields, duplicate keys at any depth and embedded NUL characters. |
| `Idempotency-Key` | Exactly one nonblank value, up to 128 bytes. Use visible ASCII. Reject spaces, controls and commas, including combined duplicate headers. |
| `recipient_id` | Required, nonblank, up to 128 characters. Preserve leading zeros and case. |
| `type` | Required, nonblank, up to 100 characters. Allow caller-defined names such as `okr.assigned`. |
| `subject`, `body` | Required nonblank plain text. Up to 200 and 8,000 characters respectively. Reject CR/LF in the subject. Allow multiline bodies. |
| `channels` | Required array of distinct values from `push` and `email`. Reject missing, null or unknown channels. |
| `email` | Require one bare mailbox of at most 254 bytes exactly when email is requested. Reject lists, display names and CR/LF. Otherwise omit the field. |
| `metadata` | Optional object, default `{}`. Up to 16 string pairs. Nonblank keys up to 64 characters and values up to 512 characters. Treat metadata as recipient-visible. |

Count characters in Unicode code points. Reject explicit nulls. Check provider-specific limits before enabling live delivery. Templates, arbitrary senders and bulk requests are outside this stage.

A successful first request and a matching replay return HTTP 202 with the same receipt.

```json
{"notification_id":"6c173703-10bf-47ed-87f1-334ecbaf31bd"}
```

## Implementation sequence

### 05A · Validate the request

Add a strict decoder in `internal/transport/http/create.go`. Reuse the size guard, deadline and [service authorization](04-jwt-access.md). Read `source_service` only from `PrincipalFromContext` after the sender allowlist and `notifications:send` checks. Reject client-supplied identity fields. Detect duplicate keys before decoding into maps. Put channel and content rules in `internal/notification/domain/notification.go`.

### 05B · Define acceptance and replay

In `internal/notification/application/accept.go`, define a narrow repository operation that returns a committed receipt or a typed error. Keep HTTP and database driver types outside the use case.

In `fingerprint.go`, hash a deterministic, versioned representation with SHA-256. Include recipient, type, subject, body, sorted channels, destination and sorted metadata. Treat omitted metadata and `{}` identically. Preserve meaningful string content. Exclude credentials, headers, generated IDs and timestamps. Store the version alongside the digest and use the stored version on replay. An unsupported version must fail safely without creating another notification.

### 05C · Protect email destinations

Keep schema version 5. Encrypt one address with AES-256-GCM when inserting a new email delivery. The random nonce, version and key ID travel with the ciphertext. Authenticate the header and notification ID. Compute the request fingerprint before encryption so key rotation and fresh nonces cannot affect replay. See [configuration and key rotation](../../../README.md#acceptance-configuration). Keep email addresses, raw keys and content out of logs, errors and broker messages.

### 05D · Commit one notification

Implement `internal/postgres/accept.go` with the existing [Pool.WithTx](../../../internal/postgres/transactions.go) Read Committed transaction. Bound pool acquisition, queries and commit under the request and database deadlines.

1. Generate a candidate notification UUID. Reserve `(source_service, idempotency_key)` with `INSERT ... ON CONFLICT (source_service, idempotency_key) DO NOTHING RETURNING notification_id`.
2. If another request won, read its receipt in a fresh statement. A matching fingerprint returns the stored ID without further writes. Changed content returns 409. If no committed receipt is visible, retry reservation within the deadline. Never retry an uncertain commit internally.
3. For a new reservation, insert the inbox row in `notifications`. For inbox-only requests, proceed to commit.
4. Insert **one initial outbox event before the deliveries** with `delivery_id` and `origin_attempt_no` null. The [immediate foreign key and scope trigger](../../../migrations/000004_relationships.up.sql) must find this event when each delivery is written.
5. Insert one pending delivery per channel, each with its own UUID and stable provider key. Set both deliveries’ `current_event_id` to the shared event for a two-channel request.
6. Roll back on failure. Return 202 only after successful commit or a confirmed matching receipt. If the commit outcome is unknown, the caller resolves it by replaying the same request. Never call RabbitMQ or a provider from the POST path.

| Channels | Receipts | Inbox rows | Initial events | Deliveries |
| --- | ---: | ---: | ---: | ---: |
| `[]` | 1 | 1 | 0 | 0 |
| `["push"]` | 1 | 1 | 1 | 1 |
| `["email"]` | 1 | 1 | 1 | 1 |
| `["push","email"]` | 1 | 1 | 1 | 2 |

### 05E · Wire the API and readiness

In `internal/bootstrap/application.go`, load runtime database settings, open one bounded pool, inject the repository and use case, then close the pool after HTTP shutdown. In `internal/transport/http/router.go`, replace the demo POST in both modes. Keep the greeting and demo inbox routes development-only.

Update `handlers.go` and the readiness service. Require a writable, compatible database and capacity for new work. Report RabbitMQ health separately. An unavailable broker alone must allow 202 while backlog capacity remains. Keep liveness independent of dependencies.

Set `NOTIFICATION_STORAGE_BYTES` below usable database capacity. Development defaults to 1 GiB. Cache schema allocation measurements for five seconds with a 90% threshold. Monitor disk headroom separately. At the threshold, reject new work with 503 and use a bounded read-only receipt lookup for replays where possible. Fail readiness while draining or unable to accept new writes. Defer per-caller rate limiting. See [Stage 12](12-operations.md).

## Failure contract

Use `code` and the HTTP status for program logic. Show `message` to the caller and keep `request_id` for support. Envoy may reject authentication before Go sees the request.

A missing header returns HTTP 400.

```json
{"code":"invalid_request","message":"The Idempotency-Key header is required.","request_id":"example-1"}
```

A valid JSON object with missing business fields returns HTTP 422. For example, sending only `{"channels":["email"]}` returns all five missing fields together.

```json
{
  "code": "validation_failed",
  "message": "Please correct the following fields.",
  "request_id": "example-2",
  "fields": {
    "recipient_id": "Recipient ID is required.",
    "type": "Type is required.",
    "subject": "Subject is required.",
    "body": "Body is required.",
    "email": "Email is required when the email channel is selected."
  }
}
```

| Event | API outcome | Caller action |
| --- | --- | --- |
| Malformed JSON, duplicate or unknown fields, invalid key header | 400 `invalid_request` | Correct the request |
| Body exceeds the configured limit | 413 `request_too_large` | Reduce payload size |
| Missing or unsupported content type | 415 `unsupported_media_type` | Send JSON |
| Invalid field values, missing required fields or channel mismatch | 422 `validation_failed` | Correct the indicated fields |
| Invalid identity or permissions | 401 or 403 | Refresh credentials or fix access |
| Same caller and key with changed content | 409 `idempotency_conflict` | Investigate key reuse |
| Database unavailable, timeout or uncertain commit | 503 where possible, otherwise no usable receipt | Retain the request and retry with the same key |
| Crash after commit or invalid 202 body | Gateway lacks a valid ID | Retry until the original ID is returned |
| Broker unavailable after commit | 202 with ID | Close the gateway row. The notification publisher owns recovery. |

## 05F · Acceptance checks

See [observed results](../../../test.md). The fault tests inject database errors and lost acknowledgements. The sidecar suite also restarts the API between acceptance and replay.

- [x] **HTTP and domain** — Test all four channel combinations, missing and null fields, duplicate JSON keys, invalid addresses, injection, malformed input, Unicode and byte limits at and above the boundary. Verify authorization and error redaction. Rejected requests leave no rows.
- [x] **Replay** — Reorder channels and metadata, refresh the token and change the request ID. Expect the same UUID. Change each delivery-affecting field independently with an otherwise valid request and expect 409. Two authorized senders using the same key get independent receipts.
- [x] **PostgreSQL** — Verify the row counts above, event references, distinct stable provider keys and chosen destination representation. Force failure after each insert and verify rollback. Test a competing reservation that rolls back.
- [x] **Concurrency** — Race 100 identical two-channel POSTs against real PostgreSQL. Require at least one success, record every status and retry transient failures with the original key. All callers converge on one UUID and five rows. Race changed payloads under one key and verify the losing payload gets 409.
- [x] **Recovery** — Simulate a crash before commit, loss of the response after commit and an ambiguous commit. Retry each case and verify one final notification. Simulate an invalid 202 body and retain the original key.
- [x] **Operations** — Verify POST through Envoy in both modes, database outage, pool timeout, broker outage, backlog rejection, replay during overload and draining. Ensure no outbound delivery occurs in the handler.
- [x] **Documentation** — Update the [walkthrough](../../request-walkthrough.md), [offline checks](../../verify-offline.md), [service README](../../../README.md) and demo expectations. Run the [unit, race and integration checks](../../testing.md) and record observed results in [test.md](../../../test.md).

### Gateway integration follow-up

Use a simulated caller for Stage 05. When the gateway exists, verify it acknowledges its row only after validating the 202 UUID and persisting it under its own lease. Test lost replies and lease loss before [release](13-release.md). Confirm the maximum replay age with the gateway owner before enabling cleanup. Retain receipts beyond that age with a safety margin and until dependent inbox data has expired, following [Stage 02](02-postgresql.md).

**Next stage** [06 · RabbitMQ publisher](06-publisher.md)
