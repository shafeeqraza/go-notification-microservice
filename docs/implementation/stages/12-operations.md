# 12 · Observability and graceful shutdown

[All stages](../README.md) · [Previous](11-recovery.md) · [Next](13-release.md)

**Goal** — Let operators trace a notification, detect stalled work and roll a process without abandoning a delivery. Instrument each earlier feature as it is built. This stage completes the shared monitoring, health and lifecycle behavior.

## Signals and ownership

| Signal | What to collect | First investigation |
| --- | --- | --- |
| HTTP | Request rate, latency distribution, 4xx, 5xx, idempotent replays and conflicts | Gateway retries, deadlines and database waits |
| Storage | Pool utilization, acquisition delay, timeouts, deadlocks, slow queries and free space | Shared pool budget, missing indexes and blocked migrations |
| Outbox | Oldest due age, pending rows, lease expiry, confirms, returns and unresolved events | Publisher heartbeat, routing and broker connections |
| Queue | Ready and unacknowledged jobs, redelivery rate and active consumers | Worker health, prefetch and provider latency |
| Delivery | Acceptance latency, outcomes, attempts, throttles and uncertainty by channel | Provider status, credentials and affected destinations |
| Recovery | Exhausted deliveries, quarantine count, stuck leases and manual replay activity | Incident history and authorized recovery options |

Connect gateway request ID, notification ID, event ID, delivery ID and attempt number in restricted structured logs or traces. Propagate sanitized correlation across async boundaries. Keep metric labels low-cardinality, using route templates, channel and outcome. Never log bearer tokens, raw keys, email addresses, message content, credentials or full provider errors.

## Files and implementation sequence

1. `internal/observability/` defines small logging and metric adapters. Use standard structured Go logging and an agreed metrics exporter. Keep the application independent of the telemetry vendor.
2. `internal/transport/http/middleware.go` records a request summary including status, duration and trace correlation. Instrument transaction boundaries, lease claims, provider timings and ACK outcomes.
3. `internal/transport/http/health.go` separates liveness from acceptance readiness. Bound checks with timeouts and cache very short-lived status to avoid hammering the shared database. Keep diagnostics and metrics on an operator-only surface.
4. `main.go` coordinates cancellation, startup failures and shutdown. Give the HTTP server, publisher, consumer and dependency pools explicit owners. Bound each shutdown phase by the remaining deployment grace period.
5. Prepare a dashboard showing acceptance latency separately from background delivery latency. Alert on sustained error rate, oldest due age, missing worker progress, rising pool waits, failed routing, quarantine and exhausted attempts. Set thresholds from stage 13 tests and name the on-call owner.

## Health behavior

| Condition | Liveness | HTTP readiness and action |
| --- | --- | --- |
| Healthy API and writable database | 200 | 200 |
| Database unavailable or schema incompatible | 200 while responsive | 503 until writes can be accepted safely |
| Broker or provider unavailable | 200 | 200 while durable backlog capacity remains, with degraded delivery alert |
| Backlog threatens available storage | 200 | Throttle or reject new creates with 503. Preserve safe inbox reads where possible. |
| Draining process | 200 until exit | 503 so new traffic moves to other instances |

Do not restart a healthy API repeatedly because a downstream system is unavailable. Check worker and publisher progress independently so a live HTTP listener cannot hide a dead consumer.

## Shutdown and scaling procedure

1. Signal draining and fail readiness. Stop accepting new claims and cancel new consumer deliveries.
2. Allow in-flight HTTP transactions, broker confirmations and provider calls to finish within a bounded deadline. Retain database and broker connections while final writes and ACKs complete.
3. Finish committed jobs. On timeout, close the consumer channel with unfinished jobs unacknowledged. Leave unresolved leases for recovery and log interrupted provider submissions.
4. Close broker and database resources, flush telemetry within the remaining time and exit. During a rolling update, start and verify replacement capacity first.

## Acceptance checks

- [ ] Trace one logical request through a replay and an email retry without exposing content. Inspect logs, metrics and error responses for secret leakage.
- [ ] Inject database, broker, provider and telemetry outages. Health routes and alerts identify the affected component without restart loops.
- [ ] Send a shutdown signal during HTTP commit, publish confirmation and provider submission. Verify bounded exit, recovery and no premature ACK.
- [ ] Demonstrate that a second healthy replica can continue serving during a drain. A single instance alone cannot provide uninterrupted replacement.

## Decisions for review

Choose the telemetry backend, log retention and access policy, service-level targets, alert ownership and termination grace period. Decide whether the deployment platform can expose separate worker health and write readiness.

**Next stage** [13 · Integration testing and deployment](13-release.md)
