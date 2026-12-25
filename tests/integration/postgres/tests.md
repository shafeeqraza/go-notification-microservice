# PostgreSQL integration tests

## Background delivery

Run `go test -tags=integration -count=1 -run TestPublisherWorkers ./tests/integration/postgres` from the service root. The test creates dedicated PostgreSQL and RabbitMQ containers with random local ports and credentials. It expects one simulated push acceptance per notification, two uncertain email attempts ending in exhaustion, a resolved event for each initial job and retry, and one quarantine entry for duplicate malformed input. It also checks lease takeover, persistent ID-only messages, dead-letter routing and mandatory returns.

Run `go test -count=1 -v -tags=integration ./tests/integration/postgres/...` from the project root with Docker running. The suite builds the migration command and starts a disposable PostgreSQL 17 container on a random loopback port. It generates its own credentials and removes the container after the run.

## Stage 05 notification acceptance

`TestStage05` starts another disposable PostgreSQL cluster. It exercises the real handler and runtime role with 100 concurrent posts, conflicting payloads, all channel combinations, decryption, separate senders, forced rollback after each write, a blocked reservation, simulated commit acknowledgement loss and replay while over budget. The HTTP test supplies a verified principal. The separate sidecar harness tests the real TLS and JWT exchange.

## [migrations_test.go](migrations_test.go) · TestStage02

| Case | Action | Expected result |
| --- | --- | --- |
| Bootstrap | Create a separate gateway schema, then provision the notification roles twice. | Both runs succeed. The migration version starts as unversioned. |
| Concurrent upgrades | Run two upgrades at once and then run a third. | Both concurrent commands succeed. The third reports no changes. |
| Oversized rollback | Request six rollback steps when only five exist. | The command fails. The database stays at clean version 5. |
| Single rollback | Roll back from version 5 to version 4. | The runtime role loses receipt read access and notification update access. |
| Upgrade with data | Roll back two more steps, insert one receipt and inbox item at version 2, then upgrade. | Version 5 retains the inbox item. |
| Full rollback | Roll back all five steps and upgrade again. | Only the migration history table remains before the new upgrade. Version 5 installs again. |
| Failed migration | Pre-create a conflicting table in a separate database and attempt the upgrade twice. | Both runs report dirty version 1. The receipts table is absent and the gateway sentinel stays unchanged. |
| Gateway isolation | Try to read the gateway outbox and update its migration history as each notification role. | Both roles receive permission errors. The gateway version and outbox IDs remain 42 and 11. |
| Runtime restrictions | Try to create or alter tables, read migration history, delete inbox rows, change outbox delivery IDs or change provider keys. | Each operation fails with insufficient privileges. |
| Backup and restore | Dump the notification schema and restore it into another database after running the three cases below. | At least 100,000 inbox rows, replay records and delivery attempts survive. Runtime access to migration history remains blocked. Upgrading reports no changes. Constraints and indexes remain valid. |

## [constraints_test.go](constraints_test.go) · TestStage02/constraints

The fixture creates two notifications, push and email deliveries, delivery attempts, retry and replay events, and a quarantine record. The catalog check requires all expected constraints to be validated and all expected indexes to be valid and ready.

| Case | Expected database behavior |
| --- | --- |
| Receipt identity and content | Reject duplicate receipts, blank senders and invalid fingerprint lengths. |
| Inbox integrity | Reject missing receipt references, read times before creation, non-object metadata and blank bodies. |
| Delivery channels | Reject a duplicate channel for one notification, unsupported SMS, email without a protected address and push with an email address. |
| Delivery state | Reject unknown status, negative attempts, incomplete leases, in-progress work without a lease and retry waits without a next attempt time. |
| Event ownership | Reject a delivery pointing to a different channel's retry and events linked to another notification's delivery or a nonexistent attempt. |
| Event uniqueness and origin | Reject duplicate initial events, duplicate retries for one attempt and an origin attempt without a delivery. |
| Outbox state | Reject zero version, negative attempt count, unknown status, publication without a timestamp and claims with incomplete leases. Resolved initial events leave the unresolved pending set. |
| Delivery attempts | Reject finished outcomes without a finish time, invalid outcomes, attempt number zero, mismatched notification or channel, a second active attempt and reuse of the same event for one delivery. |
| Quarantine | Reject duplicate records, blank reasons, non-object evidence and incomplete resolution details. |
| Replay audit | Accept a valid email retry-to-replay link. Reject a retry used as a replay target, another channel's event, blank operator, zero additional attempts, identical old and new events, duplicate replay targets and reassignment of a referenced replay. |
| Retention | Block deletion of a notification with dependents. Allow deletion of inbox-only content while preserving its receipt. |

## [transactions_test.go](transactions_test.go) · TestStage02/transactions

| Case | Action | Expected result |
| --- | --- | --- |
| Concurrent reservation | Submit the same sender and key from 100 goroutines through a four-connection pool. | All transactions succeed. One notification, one event and two deliveries remain. |
| Pool wait | Hold the only connection while starting a second transaction with a 75 ms deadline. | The waiting transaction reaches its deadline. |
| Callback error | Insert a quarantine row and return a test error. | The error reaches the caller and the row rolls back. |
| Panic | Panic inside a transaction callback. | The original panic reaches the caller and the connection remains usable. |
| Cancellation | Cancel after inserting another quarantine row. | The caller receives cancellation, neither test row persists and a later transaction succeeds. |

## [plans_test.go](plans_test.go) · TestStage02/plans

After loading and analyzing [the fixture](fixtures/load.sql), the suite runs each query with `EXPLAIN (ANALYZE, BUFFERS)`. The execution plan must contain the corresponding index.

| Query | Expected index |
| --- | --- |
| Fetch the newest 21 inbox entries for one recipient | `idx_notifications_recipient_created` |
| Count unread items for one recipient | `idx_notifications_recipient_unread` |
| Mark unread items through the cutoff as read | `idx_notifications_recipient_unread` |
| Claim up to 25 available pending events | `idx_outbox_pending` |
| Find expired outbox claims | `idx_outbox_expired_leases` |
| Find unresolved published events | `idx_outbox_unresolved_published` |
| Find expired delivery leases | `idx_deliveries_expired_leases` |
| Look up deliveries by current event | `idx_deliveries_current_event` |
