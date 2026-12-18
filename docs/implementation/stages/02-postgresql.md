# 02 · PostgreSQL schema and migrations

[All stages](../README.md) · [Previous](01-project-structure.md) · [Next](03-http-configuration.md)

**Implemented and tested on PostgreSQL 17.** See [setup and migration commands](../../../README.md#notification-migrations). The schema assumes globally unique IDs for users and sending services. If either ID is tenant-specific, include the verified tenant in ownership, lookup and uniqueness keys before accepting production traffic.

## Database diagram

![A receipt identifies one inbox item. Push and email have independent delivery rows and attempts. Outbox events schedule work, quarantine records bad jobs and replay audit records manual retries.](notification-schema.svg)

[Open the full-size diagram](notification-schema.svg) · [Column dictionary](#column-dictionary) · [Constraints](#relationships-and-constraints) · [Delivery states](#state-and-recovery-contract)

One shared PostgreSQL database contains separate schemas. The gateway owns `gateway.outbox_events` and hands off over HTTP. The seven tables shown here belong to `notification`. Only this service migrates and writes them. There are no joins or foreign keys to gateway or user tables. This lets us move the notification schema to its own database later.

## Follow one notification

Suppose a service sends user `u-42` one message by push and email. Short labels stand in for UUIDs in this example.

| Moment | Rows affected | Why |
| --- | --- | --- |
| The API accepts the request | One receipt for key `K1`, one notification `N1`, deliveries `D1` for push and `D2` for email, and initial event `E1` | Commit all five rows together before returning 202 with `N1`. |
| The gateway loses the reply | No new rows | The same caller, key and content return the stored ID `N1`. |
| The worker sends both channels | Attempt `D1/1` succeeds. Attempt `D2/1` encounters a temporary SMTP error. | Keep a separate history for each channel. |
| The worker schedules email again | Insert event `E2` targeting `D2`. Only `D2.current_event_id` changes to `E2`. | Save the retry, resolve `E1` and then acknowledge the original RabbitMQ job. |
| The email retry succeeds | Attempt `D2/2` succeeds. Both deliveries are now accepted. | The inbox still shows a single item. Push was sent once. |
| The user reads it | Set `N1.read_at` once | Reading the inbox is independent of provider status. |

An **inbox-only** request creates just a receipt and a notification. Quarantine and replay records appear only when something needs investigation or manual recovery.

## Column dictionary

“Nullable” describes whether a column may contain SQL null. All timestamps use `timestamptz`. PK means primary key, FK means foreign key and UQ means unique. Multiple PK entries in one table form a single composite key.

### 1. Receipts

`notification.receipts` answers “Have we already accepted this caller’s request?” A receipt can outlive inbox content so late retries still return the original ID.

| Column | Type | Nullable | Purpose |
| --- | --- | --- | --- |
| `source_service` | text | No | First part of the PK. Stable verified sender ID, such as `okr-service`. |
| `idempotency_key` | text | No | Second part of the PK. The gateway reuses this key for the same logical command. |
| `notification_id` | uuid | No | UQ. Generated once at reservation and returned on every matching replay. |
| `fingerprint_version` | smallint | No | Selects the original payload normalization and hashing rules when checking a replay. |
| `fingerprint` | bytea | No | SHA-256 digest of the canonical request. Changed content under the same key produces a conflict. |
| `accepted_at` | timestamptz | No | Records acceptance time and starts the receipt retention window. |

### 2. Notifications

`notification.notifications` stores the content the user sees. There is one inbox row per accepted request, regardless of the number of channels.

| Column | Type | Nullable | Purpose |
| --- | --- | --- | --- |
| `id` | uuid | No | PK. Uses the receipt’s notification ID. Also identifies the item in inbox URLs. |
| `recipient_id` | text | No | Stable user ID used to filter every inbox read and update. |
| `source_service` | text | No | Verified sender, paired with `id` to reference the correct receipt. |
| `type` | text | No | Business category, such as `okr.assigned`. |
| `subject` | text | No | Ready-to-send title supplied by the caller. |
| `body` | text | No | Ready-to-send message content. |
| `metadata` | jsonb | No | Approved additional fields, such as an objective ID. Defaults to an empty object. |
| `created_at` | timestamptz | No | Determines inbox ordering together with `id`. |
| `read_at` | timestamptz | Yes | Null for unread. The first read stores the time. Further reads preserve it. |

### 3. Deliveries

`notification.deliveries` tracks one push or email independently. The worker reads this row before making an external call.

| Column | Type | Nullable | Purpose |
| --- | --- | --- | --- |
| `id` | uuid | No | PK. Stable identity of this delivery through retries. |
| `notification_id` | uuid | No | FK to the inbox item supplying subject and body. |
| `channel` | text | No | Selects `push` or `email`. Unique together with `notification_id`. |
| `email_ciphertext` | bytea | Yes | Protected destination required only for email. Push uses the notification’s recipient ID. |
| `status` | text | No | Current delivery state, initially `pending`. See the state table below. |
| `current_event_id` | uuid | No | FK to the outbox job authorized to start the next attempt. Rejects superseded jobs. |
| `attempt_count` | integer | No | Lifetime number of started provider attempts, initially zero. Never reset on replay. |
| `next_attempt_at` | timestamptz | Yes | Earliest scheduled retry. Set only while waiting and synchronized with the scoped event. |
| `lease_token` | uuid | Yes | Unique ownership token that prevents an old worker from saving a late result. |
| `lease_until` | timestamptz | Yes | Time after which recovery can investigate the interrupted worker claim. |
| `provider_key` | uuid | No | UQ. Stable key reused for OneSignal deduplication or for deriving the SMTP Message-ID. |
| `provider_id` | text | Yes | Provider’s reference after a successful submission, if available. |
| `last_error_code` | text | Yes | Safe, normalized reason for the last failure, without address or message content. |
| `updated_at` | timestamptz | No | Timestamp of the last transition for troubleshooting stalled work. |

### 4. Outbox events

`notification.outbox_events` tells the publisher which job to send to RabbitMQ and when. Republishing after a lost confirmation reuses the same event ID. A new delivery attempt gets a new scheduled event.

| Column | Type | Nullable | Purpose |
| --- | --- | --- | --- |
| `event_id` | uuid | No | PK and AMQP message ID. Stable across publication retries. |
| `notification_id` | uuid | No | FK to the notification whose delivery work this job covers. |
| `delivery_id` | uuid | Yes | FK to a specific channel. Null for the initial job covering all requested channels. |
| `origin_attempt_no` | integer | Yes | With `delivery_id`, identifies the failed attempt that scheduled an automatic retry. Null for initial and operator-created jobs. |
| `version` | smallint | No | Envelope version used to select the correct decoder. Start with 1. |
| `status` | text | No | Publisher state, initially `pending`. |
| `available_at` | timestamptz | No | Earliest time a publisher can claim the row. Delayed retries use a future time. |
| `attempt_count` | integer | No | Publication attempts for this event only. Starts at zero and never counts provider calls. |
| `lease_token` | uuid | Yes | Publisher ownership token for conditional updates after the broker responds. |
| `lease_until` | timestamptz | Yes | Deadline for recovering a stalled publisher claim. |
| `last_error_code` | text | Yes | Sanitized publication failure, such as an unroutable job or missing confirm. |
| `published_at` | timestamptz | Yes | When the publisher recorded a positive confirm with no routing return. |
| `resolved_at` | timestamptz | Yes | When the worker committed all outcomes or follow-up actions for this event. |

### 5. Delivery attempts

`notification.delivery_attempts` records every started provider call. A worker creates the row before sending and finishes it when saving the outcome.

| Column | Type | Nullable | Purpose |
| --- | --- | --- | --- |
| `delivery_id` | uuid | No | PK part 1 and FK to the channel being sent. |
| `attempt_no` | integer | No | PK part 2. Starts at 1 and increases per channel, including manual replays. |
| `event_id` | uuid | No | FK to the outbox event that authorized this attempt. |
| `started_at` | timestamptz | No | Time the worker claimed the send. The first start also anchors provider deduplication windows. |
| `finished_at` | timestamptz | Yes | Null while in progress. An expired lease with no finish time needs investigation. |
| `outcome` | text | Yes | `accepted`, `temporary_failure`, `rejected` or `uncertain`. Null until the attempt finishes. |
| `provider_id` | text | Yes | External reference returned on this particular attempt. |
| `error_code` | text | Yes | Safe reason for this attempt’s failure, retained even after a later success. |

### 6. Quarantine

`notification.quarantine` records malformed or unsupported messages so they can be investigated without blocking the queue. An invalid envelope may have no usable event ID.

| Column | Type | Nullable | Purpose |
| --- | --- | --- | --- |
| `dedup_key` | text | No | PK. A stable key based on the verified event and failure or a digest of an invalid message. |
| `event_id` | uuid | Yes | FK to a known outbox event, if verified. Leave empty when the reference is invalid. |
| `reason` | text | No | Safe classification, such as an unknown envelope version. |
| `evidence` | jsonb | No | Restricted diagnostic details such as version and payload digest. Exclude tokens and message bodies. |
| `first_seen_at` | timestamptz | No | Time the incident was first stored. |
| `resolved_at` | timestamptz | Yes | Time an operator finished investigating the incident. |
| `resolution` | text | Yes | Disposition, such as corrected and replayed, or discarded with justification. |

### 7. Replay audit

`notification.replay_audit` explains who authorized a manual resubmission, why and which job replaced the old one. Store it in the transaction that schedules the replay.

| Column | Type | Nullable | Purpose |
| --- | --- | --- | --- |
| `action_id` | uuid | No | PK. Repeating the same operator command cannot schedule another replay. |
| `operator_id` | text | No | Verified identity of the person or authorized recovery process. |
| `reason` | text | No | Justification for reopening the delivery. |
| `delivery_id` | uuid | No | FK to the individual channel authorized for replay. |
| `old_event_id` | uuid | No | FK to the previous job, preserving its history. |
| `new_event_id` | uuid | No | Unique FK to the replacement job targeting this channel. |
| `additional_attempts` | integer | No | Positive number of extra provider attempts authorized by this action. |
| `created_at` | timestamptz | No | Time the replay was approved and scheduled. |

## Relationships and constraints

Use [PostgreSQL keys and constraints](https://www.postgresql.org/docs/current/ddl-constraints.html) for row identity and ownership. The acceptance transaction and worker enforce the state transitions.

| Relationship | Rule to enforce |
| --- | --- |
| Receipt → notification | Make `receipts.notification_id` unique. Reference `receipts(source_service, notification_id)` from `notifications(source_service, id)` with a matching unique parent constraint. One request creates exactly one item. After permitted deletion the receipt can remain alone. |
| Notification → deliveries | Require the parent item. Enforce unique `(notification_id, channel)` and restrict channels to push and email. Require a protected address exactly when the channel is email. |
| Notification → events | At most one initial event per item, enforced by a unique index on `notification_id` where `delivery_id IS NULL`. Inbox-only items have no event. |
| Delivery ↔ event | Use paired keys `(notification_id, delivery_id)` and `(notification_id, current_event_id)` referencing their respective parents with matching unique pairs. This prevents cross-notification links. For a scoped event, verify it targets the claimed channel before sending. |
| Delivery and event → attempt | Reference both parents. Use `(delivery_id, attempt_no)` as the PK. A retry event references that key with `(delivery_id, origin_attempt_no)`. Require a delivery for any attempt origin and make the origin pair unique so one failure schedules at most one retry. |
| Event → quarantine | One event may produce several distinct issues. Deduplicate repeated observations of each issue. |
| Delivery and events → replay | Lock the delivery, verify it is eligible, and link the previous event to a distinct new event for that same delivery. A successful channel is never reopened. |

**Insert order.** Create the receipt and notification first. For external sends insert the initial event with a null channel reference, then the deliveries referencing that event. For a retry, insert the scoped event referencing the existing delivery and attempt before updating `current_event_id`. Add circular foreign keys in a later migration step after both tables exist.

**Retention.** Keep receipts until both the inbox and the agreed replay window have expired. Only purge an inbox item after its dependent delivery, event and audit retention requirements are satisfied. Archive or remove related rows in a coordinated transaction with deferred constraint checks where needed. Never cascade deletion into pending work.

## Implementation

The [five SQL pairs](../../../migrations/) create receipts and inbox items, then deliveries and events, then attempts and recovery records. Version 4 validates existing rows, adds circular foreign keys and enforces event scope. Version 5 adds operational indexes and runtime permissions. The administrator bootstrap runs separately so the migration driver can keep its history in `notification.schema_migrations` from first use.

A unique key on `(event_id, delivery_id)` allows one attempt per channel per event. A partial unique index allows one unfinished attempt per delivery. Scope triggers reject a sibling channel’s retry even on the same notification. A manual replacement must target the exact delivery and have no automatic retry origin. Runtime grants protect routing and identity fields. Operator writes to replay audit and quarantine resolution require separate authorization in Stage 11.

The [pgx adapter](../../../internal/postgres/) uses Read Committed transactions with a shared deadline for acquisition, queries and commit. Pass the callback context to each query. Use database time for leases and keep provider, HTTP and AMQP calls outside transactions. Stages 05–11 own the production use cases.

## State and recovery contract

Generate the initial event ID during acceptance. Assign it to every new external delivery in the same transaction. A scheduled retry creates a new event and updates only that delivery’s `current_event_id`. Each scheduled retry event references its originating delivery attempt. Use separate origins for authorized manual replay actions. These identifiers prevent an old queued event from starting a newer attempt.

| Delivery state | What may happen next |
| --- | --- |
| `pending` | The initial event may claim the channel. |
| `in_progress` | Only the lease owner may write the outcome. Recovery investigates an expired lease. |
| `retry_wait` | Only the current event may claim the channel after its due time. |
| `accepted` | Provider accepted the submission. No further send for this delivery. |
| `rejected` | Permanent failure. Corrected content requires a new request. |
| `exhausted` | Automatic attempts stopped. Authorized recovery may schedule a scoped replay. |
| `held` | Uncertain outcome or configuration issue requires review before release. |

Outbox publication moves from `pending` to `claimed` to `published`. An unsuccessful claim can return to pending. Worker resolution is a separate timestamp because the worker may finish before the publisher records its confirm. Exclude resolved events from polling and reclamation even if their publication status is stale.

## Index and capacity plan

| Access pattern | Index or control |
| --- | --- |
| Newest inbox page | `(recipient_id, created_at DESC, id DESC)` |
| Unread count and mark-all | Partial index by recipient and creation order where `read_at IS NULL` |
| Due outbox jobs | Partial index on `(available_at, event_id)` for pending events where `resolved_at IS NULL` |
| Recover stalled work | Separate indexes on lease expiry for claimed rows and publish time for unresolved published events |
| Worker and replay | Delivery uniqueness by notification and channel, indexed event and delivery references |

Set a total pool budget with the database owner. Divide it across peak simultaneous replicas, including rolling replacements, and reserve capacity for migration and other services. Use database time for leases. Keep schema changes backward compatible through rollout. Add, backfill in bounded batches, switch readers, then retire old columns in a later release.

## Failure and acceptance checks

The [integration suite](../../../tests/integration/postgres/) exercises the compiled CLI and SQL in an isolated PostgreSQL 17 container. The local Compose bootstrap also reached version 5 with a clean history in a separate temporary project.

- [x] Fresh installation, concurrent migrations, populated upgrade, rollback, dirty history and preservation of gateway data.
- [x] 100 concurrent reservations under one key produced one receipt, one notification, two deliveries and one initial event. A different sender reused the key.
- [x] Invalid channels, duplicate deliveries, overlapping attempts and unrelated scoped events failed database constraints.
- [x] All eight measured queries used their intended indexes. A one-connection pool respected a 75 ms caller deadline under contention.
- [x] Runtime access to schema changes, migration history and gateway tables was denied. A schema dump restored into a second database with data, permissions, constraints and indexes intact.

One local run loaded and analyzed 100,000 notifications, deliveries and outbox events each in 35.9 seconds. The hot inbox held 30,000 items with 300 unread. PostgreSQL reported 0.13 ms for the first page, 1.02 ms for unread count, 11.06 ms for marking 300 rows read and 0.18 ms for a 25-job claim query. These are single-run execution times with synthetic data. Measure production capacity separately.

## Decisions for review

Confirm identity scope, mailbox key management, retention and the shared connection budget before production writes. Stage 05 must encrypt email addresses before insertion. The schema checks only the presence of nonempty bytes. Automated purging remains disabled. Keep receipt retention longer than gateway automatic retries, outages and authorized replay combined. Record a maximum replay age to make that guarantee testable.

**Next stage** [03 · Configuration and HTTP endpoints](03-http-configuration.md)
