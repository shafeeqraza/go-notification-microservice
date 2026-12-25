# Notification service implementation plan

Start with [Stage 01](stages/01-project-structure.md). Each guide covers one reviewable change. The [local demo](../../README.md) runs the Go API behind the shared Envoy image. Stage 02 has a tested PostgreSQL schema and migration command. Stage 04 verifies callers and enforces permissions. Stage 05 persists notifications and returns replayable receipts. Stages 06 and 07 publish durable jobs and run development workers with simulated providers.

## Roadmap

| Stage | What the team should be able to demonstrate |
| --- | --- |
| [01 · Project structure and dependencies](stages/01-project-structure.md) | Keep business rules independent of drivers and transports. |
| [02 · PostgreSQL schema and migrations](stages/02-postgresql.md) | Install and roll back the [notification schema](stages/notification-schema.svg), verify constraints and demonstrate isolation from the gateway. |
| [03 · Configuration and HTTP endpoints](stages/03-http-configuration.md) | Define demo routes, environment settings and gateway timeouts. |
| [04 · JWT authentication and authorization](stages/04-jwt-access.md) | Run the Notification Service behind Envoy and enforce sender and inbox permissions in Go. |
| ↳ [04A · Reusable Envoy sidecar](stages/04a-envoy-sidecar.md) | Deliver one versioned image as part of Stage 04. Prove two services in different languages can use the same image with separate settings. |
| [05 · Notification creation and transactional outbox](stages/05-acceptance.md) | Make a retried POST return one durable receipt. |
| [06 · RabbitMQ publisher](stages/06-publisher.md) | Transfer committed work to one queue and verify routing. |
| [07 · Delivery worker and acknowledgements](stages/07-worker.md) | Recover interrupted work and skip completed channels. |
| [07A · Resilience, load and failover](stages/07a-resilience.md) | Verify test isolation, crash recovery, broker outages and competing replicas. |
| [07B · Publisher throughput](stages/13-release.md#todo-before-release--stage-07b-publisher-throughput) | TODO before release. Deferred while Stage 08 proceeds. |
| [08 · Persistent inbox and read state](stages/08-inbox.md) | Provide an owner-scoped, paginated inbox. |
| [09 · OneSignal push notifications](stages/09-push.md) | Target one recipient and reuse the provider key. |
| [10 · SMTP email](stages/10-email.md) | Submit one message and handle an uncertain reply. |
| [11 · Retries, backoff and recovery](stages/11-recovery.md) | Bound retries and replay failed work safely. |
| [12 · Observability and graceful shutdown](stages/12-operations.md) | Detect bottlenecks and drain in-flight work. |
| [13 · Integration testing and deployment](stages/13-release.md) | Prove recovery and scale before rollout. |

**Revisit when the first service or gateway connects** — [Service-to-service mTLS checklist](stages/04a-envoy-sidecar.md#service-to-service-mtls). Today only the connection from Envoy to the Notification API uses mutual TLS.

## Agreed project settings

- Use `notification-service` as the Go module name and follow the latest stable Go release.
- Keep HTTP 8001, PostgreSQL 5433, RabbitMQ 5673 and management 15673 as environment-configurable local defaults.
- The gateway times out after 60 seconds and supplies `X-Request-ID`. Omit the greeting in production. Defer API rate limiting.
- Stage 04 uses a local development issuer until the Auth Service issues tokens. Each API replica gets an Envoy instance that verifies its audience. A future gateway forwards an appropriate access token.

## What happens to one request

A trusted service wants to notify user `u-42` by push and email. The service supplies a finished subject and body, the recipient ID and the email address. The user gets one persistent inbox entry, even if a provider is unavailable.

1. The gateway saves the original caller, request and idempotency key in its own PostgreSQL outbox. Its publisher calls the notification sidecar over REST with an access token for that caller and audience.
2. Envoy verifies the JWT. The Go API authenticates Envoy over mutual TLS, authorizes the caller and commits a receipt, inbox entry, two delivery records and one initial outbox event together. A matching replay returns the original ID.
3. The Go publisher polls committed events, publishes a reference to **one durable RabbitMQ queue** and records the broker confirmation.
4. **One of four workers** processes the channel records independently. If push succeeds and SMTP needs another attempt, only email gets a new scheduled job. The worker acknowledges the original job after saving both decisions.
5. Users retrieve their own inbox through the gateway. Read status is independent of provider acceptance. OneSignal handles device push. The initial scope has no SSE manager.

See the [interactive failure scenarios](../../notification-flow.html) and [Eraser diagram source](../../notification-service-eraser.txt). Open the HTML locally to play the animation.

## Who owns recovery

| Boundary | Evidence of success | If evidence is missing |
| --- | --- | --- |
| Original caller to gateway | Gateway commits its request and returns a tracking ID | Original caller retries with the same key. This lives outside the notification service. |
| Gateway to Go API | HTTP 202 with a valid notification ID after commit | Gateway retries transient failures with the same identity, key and payload. A conflict needs correction. |
| Go publisher to RabbitMQ | Positive confirm for a routed message | Reclaim the outbox event and republish the same event ID. |
| Worker to provider | Provider accepts the request | Record the outcome per channel. Reuse the push key. An uncertain SMTP submission can duplicate email. |
| Worker to RabbitMQ | Outcomes or retry obligations committed in PostgreSQL before consumer ACK | Recover the job and skip durably completed channels. |

The service can receive a job more than once. The database enforces one accepted notification per caller and key within the receipt retention window. No component promises exactly-once external delivery.

## Clean architecture

Keep **one Go application**. The startup code wires the components. Dependencies in Go point toward the application and domain.

| Layer | Owns | Constraint |
| --- | --- | --- |
| Domain | Notification, channel, read state and valid delivery transitions | Pure Go rules with no transport, SQL or provider dependencies |
| Application | Accept, list, mark read, publish due jobs, process deliveries and recover work | Defines small interfaces for storage, queue and provider operations |
| Adapters | HTTP, authenticated identity headers, PostgreSQL, AMQP, OneSignal and SMTP | Translate external formats and errors at the boundary |
| Startup | Configuration, connections, process lifecycle and concurrency limits | Chooses concrete adapters and wires use cases |

A future gRPC adapter can invoke the same application operations. The gateway and notification service share one PostgreSQL instance and own separate schemas and transactions. A later database split should only change connection wiring and migration operations.

## How to grow

| Symptom | First action | Evidence to check before adding capacity |
| --- | --- | --- |
| High HTTP latency | Trace validation, database waits and query plans. Add stateless API replicas if CPU-bound. | Total connection pools fit the shared database budget, including rollout overlap. |
| Old unpublished events | Check broker availability, returns and confirm latency. Tune batch size or run another publisher with independent leases. | Pending age falls and duplicate publication stays bounded. |
| Old queued jobs | Increase bounded consumer concurrency gradually, using the same queue. | Provider limits, database waits and API latency stay within agreed budgets. |
| One slow provider affects both channels | Apply provider deadlines and schedule delayed retries. Measure channel-specific queue age. | Consider separate queues only if measured contention prevents meeting the delivery target. |
| Inbox reads slow down | Inspect indexed queries against realistic recipient sizes and clean up expired data in batches. | Page and count latency improve without starving writes. |

Each API replica pairs one Go application process with one Envoy sidecar. Surviving host failures needs redundant deployments and tested database and broker recovery. [Stage 13](stages/13-release.md) defines how to measure that capability.

## Review process

1. Read the current stage, agree on its open decisions and review any prototype files that overlap with it.
2. When implementation is requested, deliver just that stage with its tests. Capture the test outputs, performance observations and unresolved risks in the change review.
3. Mark a stage complete only when its acceptance checks pass. Update the affected contracts and tests whenever a later stage changes an earlier decision.

**Decisions still open** include production JWT keys and identity mapping, retention windows, expected peak traffic, provider credentials, SMTP duplicate tolerance and recovery targets. Each guide identifies when those decisions matter. Numeric limits in these guides are proposals for testing unless already agreed.


Stage reviews follow the [development rules](../../AGENTS.md) and include updated [test results](../../test.md).
