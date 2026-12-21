# HTTP route and middleware tests

Run `go test -count=1 -v ./internal/transport/http/tests` from the project root. Requests run in memory with local JWT fixtures. To run just the expired token case, use `go test -v ./internal/transport/http/tests -run '^TestNotificationAccess$/^expired$'`.

## [router_test.go](router_test.go)

### TestRoutes

Send each request without credentials. The response must echo `X-Request-ID: gateway-1`. Each 405 response must include an `Allow` header. The route table checks for valid JSON except for the successful liveness response.

| Request | Development | Production |
| --- | --- | --- |
| `GET /` | 200 with `{"message":"Hello, world!"}` | 404 |
| `GET /health/live` | 200 with `Alive` | 200 with `Alive` |
| `GET /health/ready` | 200 with both dependencies `down` when unconfigured | 503 with both `down` |
| `GET /missing` | 404 | 404 |
| `POST /health/live` | 405 | 405 |
| `PUT /api/v1/notifications` | 405 | 404 |
| `POST /api/v1/notifications` | 401 | 404 |
| `GET /api/v1/notifications` | 401 | 404 |
| `GET /api/v1/notifications/unread-count` | 401 | 404 |
| `PATCH /api/v1/notifications/1/read` | 401 | 404 |
| `PATCH /api/v1/notifications/read-all` | 401 | 404 |

After draining begins, a separate readiness request must return 503 in both environments.

### TestReadiness

Run each case in development and production. The endpoint must return `Cache-Control: no-store`. Development returns 200 with `status=ready`. Production returns 503 with `status=not_ready` until durable acceptance exists.

| PostgreSQL ping | RabbitMQ connection | Expected `postgresql` | Expected `rabbitmq` |
| --- | --- | --- | --- |
| Succeeds | Succeeds | up | up |
| Succeeds | Fails | up | down |
| Fails | Succeeds | down | up |
| Fails | Fails | down | down |

Both checks receive a deadline within three seconds. Liveness returns 200 without calling either probe. Once draining starts, readiness returns 503 without starting new probes.

### TestReadinessCancellation

Hold both probes open until their context is canceled. Both must start concurrently. Cancel the HTTP request and verify the handler returns within one second.

### TestNotificationAccess

The following cases run in development. Every 401 response must include `WWW-Authenticate: Bearer`. Every successful response uses `text/plain; charset=utf-8`.

| Case | Request or token condition | Expected result |
| --- | --- | --- |
| missing token | Read the inbox without an Authorization header. | 401 |
| expired | Use a user token that expired one minute ago. | 401 |
| missing expiry | Omit the expiry claim. | 401 |
| wrong audience | Issue the token for another service. | 401 |
| wrong issuer | Use an unrecognized issuer. | 401 |
| invalid signature | Sign with a different key. | 401 |
| wrong algorithm | Sign with HS384 instead of HS256. | 401 |
| missing subject | Omit the subject claim. | 401 |
| service cannot read | Use a service token to read the inbox. | 403 |
| user cannot send | Use a user token to create a notification. | 403 |
| create | Service posts to the notification collection. | 202 with `Demo: notification accepted` and no receipt ID |
| list | User reads the inbox. | 200 with `Demo: notification inbox` |
| count | User requests `unread-count`. | 200 with `0` |
| read | User sends PATCH to `123/read`. | 200 with `Demo: notification marked as read` |
| read all | User sends PATCH to `read-all`. | 200 with `Demo: all notifications marked as read` |

The create, read and read-all cases also check request bodies. The nonempty payloads have no known content length.

| Body | POST | Both PATCH routes |
| --- | --- | --- |
| Empty | 202 | 200 |
| One object, `{}` | 202 | 200 |
| Incomplete object, `{` | 400 | 400 |
| Two values, `{} {}` | 400 | 400 |
| 65,534 spaces followed by `{}` for exactly 65,536 bytes | 202 | 200 |
| 65,537 bytes | 413 | 413 |

### TestSaturatedDemo

1. Configure one notification slot and pause the first authorized POST while it reads the request body.
2. A second POST must return 503 while `GET /health/live` still returns 200.
3. Release the first POST. It and a subsequent POST must both return 202.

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
