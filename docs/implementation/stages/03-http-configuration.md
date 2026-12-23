# 03 · Configuration and HTTP endpoints

[All stages](../README.md) · [Previous](02-postgresql.md) · [Next](04-jwt-access.md)

**Goal** — Give gateway and client developers stable HTTP paths and predictable demo responses. The prerequisite is the module and startup layout from stage 01.

## Feature contract

The local demo serves fixed responses and makes no database changes. The access column defines the policy for stage 04. Keep demo mode isolated from real outbox traffic. A demo 202 cannot satisfy a gateway receipt.

| Method and path | Access | Demo response | Later owner |
| --- | --- | --- | --- |
| `GET /` | Public | 200 JSON greeting in development only | Production has no root route and returns 404 |
| `GET /health/live` | Public | 200 if the process responds | Stage 12 |
| `GET /health/ready` | Public | 200 for demo HTTP readiness, with separate `postgresql` and `rabbitmq` results | Stage 12 |
| `POST /api/v1/notifications` | Service | 202 text acceptance without an ID | Stage 05 |
| `GET /api/v1/notifications` | User | 200 text inbox | Stage 08 |
| `GET /api/v1/notifications/unread-count` | User | 200 text `0` | Stage 08 |
| `PATCH /api/v1/notifications/{id}/read` | User | 200 text confirmation | Stage 08 |
| `PATCH /api/v1/notifications/read-all` | User | 200 text confirmation | Stage 08 |

## Gateway agreement

- **Timeout** — The gateway allows 60 seconds per HTTP attempt. Propose a configurable 5-second application deadline for the short database operation. Include pool waits in that deadline, honor earlier cancellation and leave time to return the response. Delivery happens asynchronously.
- **Request ID** — Accept a single valid `X-Request-ID` from the trusted gateway. Preserve it in the request context, logs and response, including errors. Generate a fresh ID when missing or invalid. The idempotency key identifies the logical command across retries.
- **Rate limiting** — Defer per-caller quotas and request-rate middleware. Keep size checks, timeouts and overload protection independent of any future rate policy.
- **Production** — Register the greeting only in development. Retain both health endpoints.

## Files and configuration

| File | Planned responsibility |
| --- | --- |
| `internal/config/config.go` and tests | Load typed settings once, apply defaults, validate enabled features |
| `internal/transport/http/router.go` and tests | Method-specific routes and exact root match |
| `internal/transport/http/{middleware,limits,deadline}.go` | Request IDs, size limits, deadlines, safe recovery and structured access summaries |
| `main.go` and `.env.example` | Configure the server, document names, start and stop it |

Use process environment values first, then a local `.env`, then documented nonsecret defaults. Keep secrets out of flags and error responses. Group settings by HTTP, JWT, database, broker, worker and providers. Require credentials only for enabled features. A production configuration must reject demo handlers.

## Implementation sequence

1. Implement [the environment settings from stage 01](01-project-structure.md#environment-controlled-ports). Propose a 5-second header timeout, 60-second idle timeout and 64 KiB request body limit. The idle timeout applies between requests.
2. Register routes with explicit methods. Return 404 for unknown resources and 405 for unsupported methods.
3. Run request ID middleware before authentication. Propagate the gateway ID to downstream calls and return it in `X-Request-ID`.
4. Apply limits before decoding. Bound header size, read time, write time and concurrent work. Cancel downstream work when the client disconnects. Never log request bodies, bearer tokens or credentials.
5. Serve UTF-8 text on dummy notification endpoints. Define a future JSON error contract with `code`, safe `message` and `request_id`. Preserve HTTP status semantics when replacing stubs.
6. Propagate startup failures and handle listener shutdown without treating a normal stop as a crash. Keep the demo runnable with both backing services offline.

## Failure and scaling behavior

Reject oversize inputs with 413 and malformed requests with 400. Return 503 for temporary service saturation. Include a retry delay when known. Keep request state local to a handler so any replica can process a retry. Bound connection and handler resources separately.

## Acceptance checks

- [x] Table tests cover all routes, methods, content types and unknown paths.
- [x] Missing required settings, invalid durations and occupied ports fail clearly without leaking values.
- [x] Verify environment precedence, oversize bodies, slow clients, cancellation and recovery from a handler panic.
- [x] Starting demo mode performs no provider calls or writes. Production mode cannot expose a fake acceptance.
- [x] Verify the same `X-Request-ID` on success and error, and a fresh safe ID on missing or invalid input.
- [x] Verify production returns 404 for `GET /`, keeps the health routes and applies no caller rate quota.
- [x] Verify service deadlines complete before the 60-second gateway timeout and earlier cancellations propagate.

## Stage 03 verification

Production is the default. Only `APP_ENV=development` registers the greeting and JWT-protected demo. Production readiness stays at 503 until durable acceptance exists. Readiness checks PostgreSQL and RabbitMQ in parallel under a shared three-second deadline and reports each as `up` or `down`. Dependency failures do not prevent the offline demo from serving. Draining skips new probes and returns 503. Both modes serve liveness without dependency probes. See the [local guide](../../../README.md) for upgrading existing environment files.

The Go unit suite passed twice, including loopback tests for slow requests, client disconnects, occupied ports, connection limits and bounded shutdown. Module verification, static analysis with integration tags, the disposable PostgreSQL suite and Compose validation passed. Overridden host ports resolved to 5445, 5684 and 15684.

Authenticated POST and PATCH tests accepted a 65,536-byte JSON payload and rejected 65,537 bytes with 413. With one notification slot held, the next request received 503, liveness returned 200 and a subsequent request succeeded after release. These checks establish boundaries only. Production traffic measurements remain outstanding. The local Windows toolchain lacked GCC for race detection.

## Decisions for review

Tune the proposed local deadlines and payload-size guard using representative requests. Choose per-caller rate limits in a future iteration.

**Next stage** [04 · JWT authentication and authorization](04-jwt-access.md)
