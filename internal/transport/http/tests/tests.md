# HTTP route and middleware tests

Run `go test -count=1 -v ./internal/transport/http/tests` from the project root. Requests run in memory with synthetic TLS state and identity headers. The separate Envoy integration suite verifies signatures, certificates and cross-service isolation.

## [create_test.go](create_test.go)

`TestCreateErrorResponse` checks the exact status, code, message, request ID and optional field errors. It covers missing or repeated headers, JSON syntax and type errors, unknown names, duplicate keys, request size limits, conflict, content type, multiple field errors and redaction of storage failures. Invalid inputs must never reach storage.

## [router_test.go](router_test.go)

### TestRoutes

Send each request without credentials. The response must echo `X-Request-ID: gateway-1`. Each 405 response must include an `Allow` header. The route table checks for valid JSON except for the successful liveness response.

| Request | Development | Production |
| --- | --- | --- |
| `GET /` | 200 with `{"message":"Hello, world!"}` | 404 |
| `GET /health/live` | 200 with `Alive` | 200 with `Alive` |
| `GET /health/ready` | 503 when PostgreSQL is unavailable | 503 with both `down` |
| `GET /missing` | 404 | 404 |
| `POST /health/live` | 405 | 405 |
| `PUT /api/v1/notifications` | 405 | 405 |
| `POST /api/v1/notifications` | 401 | 401 |
| `GET /api/v1/notifications` | 401 | 405 |
| `GET /api/v1/notifications/unread-count` | 401 | 404 |
| `PATCH /api/v1/notifications/1/read` | 401 | 404 |
| `PATCH /api/v1/notifications/read-all` | 401 | 404 |

After draining begins, a separate readiness request must return 503 in both environments.

### TestReadiness

Run each case in development and production. The endpoint must return `Cache-Control: no-store`. Both modes return 200 when PostgreSQL can accept work and 503 otherwise.

| Database readiness | RabbitMQ connection | Expected `postgresql` | Expected `rabbitmq` |
| --- | --- | --- | --- |
| Succeeds | Succeeds | up | up |
| Succeeds | Fails | up | down |
| Fails | Succeeds | down | up |
| Fails | Fails | down | down |

Both checks receive a deadline within three seconds. Liveness returns 200 without calling either probe. Once draining starts, readiness returns 503 without starting new probes.

### TestReadinessCancellation

Hold both probes open until their context is canceled. Both must start concurrently. Cancel the HTTP request and verify the handler returns within one second.

### TestNotificationAccess

The following cases run in development. Every 401 response must include `WWW-Authenticate: Bearer`. Successful demo inbox responses use `text/plain; charset=utf-8`.

| Case | Request or token condition | Expected result |
| --- | --- | --- |
| missing identity | No principal headers | 401 |
| unverified transport | Caller headers without a verified TLS chain | 401 |
| malformed identity | Unknown type or duplicate identity or scope headers | 401 |
| insufficient permission | Missing scope or sender outside the allowlist | 403 |
| service cannot read | Use a service token to read the inbox. | 403 |
| user cannot send | Use a user token to create a notification. | 403 |
| missing content type | Authorized service sends a POST with no media type. | 415 |
| list | User reads the inbox. | 200 with `Demo: notification inbox` |
| count | User requests `unread-count`. | 200 with `0` |
| read | User sends PATCH to `123/read`. | 200 with `Demo: notification marked as read` |
| read all | User sends PATCH to `read-all`. | 200 with `Demo: all notifications marked as read` |

[TestCreate](create_test.go) checks strict decoding, service identity, validation, draining, storage failure and receipt handling. POST cases below assume JSON and a valid idempotency key. The nonempty payloads have no known content length.

| Body | POST | Both PATCH routes |
| --- | --- | --- |
| Empty | 400 | 200 |
| Caller override using source_service or caller_id | 400 | 400 |
| One object, `{}` | 422 | 200 |
| Incomplete object, `{` | 400 | 400 |
| Two values, `{} {}` | 400 | 400 |
| 65,534 spaces followed by `{}` for exactly 65,536 bytes | 422 | 200 |
| 65,537 bytes | 413 | 413 |

### TestSaturatedDemo

1. Configure one notification slot and pause the first authorized POST while it reads the request body.
2. A second POST must return 503 while `GET /health/live` still returns 200.
3. Release the first POST. Both empty requests must now reach validation and return 400.

## [middleware_test.go](middleware_test.go)

### TestObservation

A handler panics on each POST. The response must be a JSON error with status 500 and code `internal_error`. The request context, response header and error body must share the same safe ID.

| Supplied request ID | Expected result |
| --- | --- |
| No header | Generate a fresh ID. |
| Two headers, `one` and `two` | Generate a fresh ID. |
| `bad id` containing a space | Generate a fresh ID. |
| 129 letters | Generate a fresh ID. |
| `gateway.ok-1` | Retain the ID and include it in the access log. |

The results must be distinct and use only letters, digits, dots, underscores or hyphens, with at most 128 characters. Sensitive test text in the path, query, body, bearer token and panic must stay out of logs and error bodies. The next GET must return 200.

### TestGuard

| Case | Expected result |
| --- | --- |
| Submit a request while the only slot is occupied. | 503 |
| Release the slot and send nine bytes with an eight-byte limit. | 413 |
| Send `{}` after the rejection. | 202 |

### TestDeadline

| Case | Expected result |
| --- | --- |
| Wait for a 20 ms application deadline, then try to send 202 with body `late`. | The client receives 503 without the late body. |
| Cancel the parent before a one-second deadline, then try to send the same response. | The handler observes `context.Canceled`. The client receives 503 without the late body. |
