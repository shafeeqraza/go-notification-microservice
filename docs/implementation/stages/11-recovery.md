# 11 · Retries, backoff and recovery

[All stages](../README.md) · [Previous](10-email.md) · [Next](12-operations.md)

**Goal** — Recover from transient outages, crashes and duplicate deliveries without unbounded retry loops. This stage brings together the gateway receipt, PostgreSQL outbox, provider policies and worker state from stages 05–10. Earlier stages must already save recovery obligations before acknowledging work.

## Who retries what

| Owner | Retry unit | Stable identity | Completion |
| --- | --- | --- | --- |
| Gateway publisher, outside this repository | POST after timeout, 429, 5xx or unusable response | Original caller, key and payload | Persisted HTTP 202 with valid notification ID |
| Notification publisher | Publication after a return, lost confirm, timeout or broker outage | Same event ID | Routed broker confirm saved |
| Delivery worker | One retryable channel | Delivery ID and provider key, new event ID per scheduled retry | Accepted, rejected, exhausted or held for review |
| Recovery scan | Expired leases or missing progress | Stored event, delivery and attempt number | Outstanding work has a durable next action |

Track gateway attempts, publication attempts and provider attempts separately. An outage before a provider call must never consume a provider retry simply because the queue redelivered a job. If an attempt started and its outcome is unknown, count the attempt conservatively.

## Retry schedule

Use the animation’s proposed starting policy of **six total attempts**, including the first call, for gateway and retryable provider requests. After failure number `n`, compute `base = min(60s, 5s × 2^(n-1))`. Add random jitter up to 20% of the base and cap the local wait at 60 seconds. Apply a valid `Retry-After` as a minimum even when longer than 60 seconds. Provider-specific minimum delays take precedence.

| Failed attempt | Local delay before next attempt |
| --- | --- |
| 1 | 5–6 seconds |
| 2 | 10–12 seconds |
| 3 | 20–24 seconds |
| 4 | 40–48 seconds |
| 5 | 60 seconds |
| 6 | Stop automatic delivery attempts and alert |

Persist the chosen due time once. Avoid sleeping in a consumer or an immediate NACK loop. For broker-wide outages, reconnect with capped jitter and retain unpublished rows until service resumes. Escalate repeated routing failures for investigation. Permanent content failures require correction. Broken credentials pause the affected adapter.

## Implementation sequence and files

1. `internal/notification/application/retry.go` classifies outcomes using injectable time and randomness. Check maximum age, provider key validity and attempt budget before scheduling.
2. `internal/postgres/retry.go` atomically records the failed attempt, changes delivery state to `retry_wait` and inserts one scoped outbox event. Enforce a unique retry origin. Commit before consumer ACK.
3. `internal/worker/recovery.go` runs bounded periodic scans in the existing publisher loop. Claim expired publication leases, identify interrupted sends and find confirmed jobs with no resolution beyond the expected backlog window.
4. For abandoned sends, check live ownership and stored attempts. Treat unknown provider results according to stages 09 and 10. For missing progress, lock and recheck the event, avoid active leases, completed work and existing follow-ups, then reschedule once with a cooldown. Rate-limit reconciliation during a real queue backlog.
5. Store malformed or unsupported jobs in PostgreSQL quarantine with a safe reason, timestamp and unique event ID or digest. Restrict raw evidence and retention. ACK only after committing the record. If storage is unavailable, pause intake and recover through broker redelivery.
6. Plan an operator-only replay command with a read-only preview. Require an authorized operator, reason and unique action ID. Verify the fault is fixed, content is still valid and the channel is eligible. Write the audit record and new scoped event in one transaction. Preserve prior attempts and grant an explicit new budget. Never silently reset successful channels.

## Replay eligibility

For `held` or `exhausted` work, require a locked recheck of both state and identity. After approval, move the delivery to `retry_wait`, set its due time and update `current_event_id` to the new scoped event in the same transaction. Keep lifetime attempt numbers increasing. Store the granted additional attempts in the audit record. For `rejected` content, require a corrected request with a fresh caller key. An `accepted` delivery is never eligible for replay.

An expired lease on `in_progress` work does not prove that submission failed. Recover it as an interrupted attempt. If a safe retry cannot be established, move it to `held` with the evidence an operator needs. Resolving a quarantined envelope requires validating its schema and references again before returning it to the queue.

## Incident examples and acceptance checks

- [ ] Shared database failure before the first gateway write leaves retry responsibility with the original caller. A gateway row already committed survives the same outage.
- [ ] A lost response after API commit produces the same notification ID on replay. Changed content conflicts and stops automatic retries.
- [ ] Test deterministic delay boundaries, a 120-second provider minimum, exhaustion, restart before due time and concurrent recovery scans.
- [ ] Simulate a missing confirmed job, repeated poison messages and expired claims. Every accepted channel is terminal, actively owned or recoverable from durable state.
- [ ] Fail the retry transaction and quarantine write. Verify no premature ACK. Repeat one replay action twice and verify one new job.
- [ ] Verify expired OneSignal keys require review and uncertain SMTP attempts preserve the operator’s duplicate-risk decision.

## Decisions for review

Agree on retry budgets per channel, maximum replay age, approval rights, quarantine retention and how long a confirmed job may be idle. Align the gateway policy with its owning team. Measure retry bursts during a staged outage before setting production values.

**Next stage** [12 · Observability and graceful shutdown](12-operations.md)
