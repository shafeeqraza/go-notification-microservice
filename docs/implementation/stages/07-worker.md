# 07 · Delivery worker and acknowledgements

[All stages](../README.md) · [Previous](06-publisher.md) · [Next](08-inbox.md)

**Goal** — Process one queued job per worker at a time, persist each channel outcome and acknowledge only recoverable work. Stage 06 supplies the envelope. Use deterministic fake providers until stages 09 and 10.

## Files and boundaries

| Component | Responsibility |
| --- | --- |
| `internal/rabbitmq/consumer.go` | Consume with manual acknowledgements, bounded prefetch and reconnection |
| `internal/worker/consumer.go` | Manage worker count, deadlines and draining |
| `internal/notification/application/deliver.go` | Validate job references, claim eligible channels and coordinate persistence |
| `internal/notification/domain/delivery.go` | Define legal state transitions and provider outcome categories |
| `internal/postgres/deliveries.go` | Claim rows, fence late writes, record attempts and schedule retries atomically |

The delivery use case accepts a job identity and calls a channel sender. A sender returns acceptance, retryable failure, permanent rejection or an uncertain outcome with a safe reason and optional retry time. The application owns the retry policy. Provider adapters never acknowledge RabbitMQ messages.

## Processing sequence

1. Start four consumers with prefetch 1 and automatic ACK disabled. Validate version, IDs and relationships against the stored event. Jobs with invalid content require durable quarantine.
2. Load the initial channels or one scoped delivery. Skip terminal records. Require the job ID to match the delivery’s `current_event_id` before claiming a due attempt. A superseded event cannot trigger the new attempt.
3. Atomically move an eligible delivery from `pending` or `retry_wait` to `in_progress`. Assign a lease token and expiry, increment the attempt number, and insert an attempt record. Commit before calling a provider.
4. Send outside the transaction with a deadline shorter than the lease. Include the original provider key. Set the lease long enough for the call and result commit. A lost lease blocks stale result writes, but cannot undo a provider call.
5. In a new transaction match the owner token, record the attempt outcome and update the delivery. For a retry, insert its scoped outbox event in the same transaction. Finish one channel before moving to the next.
6. After every channel covered by the event has a terminal result or durable follow-up, mark the event resolved. ACK on the original AMQP channel only after the database commit. A duplicate of a resolved event can be acknowledged immediately.

## Outcome rules

| Observation | Database decision | Consumer action |
| --- | --- | --- |
| Provider accepted | `accepted` with provider reference when available | Continue remaining channels |
| Permanent destination or payload failure | `rejected` with reason | Continue other channels |
| Transient failure or retryable uncertainty | `retry_wait` plus one due retry event, or `exhausted` at the limit | Continue other channels |
| Manual intervention required | `held` with a durable reason and operator alert | Continue other channels |
| Another worker holds a live lease | Leave owner untouched. Keep the event unresolved for the owner or the expired-lease scan. | ACK a duplicate only after verifying a durable recovery path |
| Database unavailable before saving a result | No trustworthy outcome | Pause consumption and close the channel with unacknowledged work for redelivery |
| Malformed job | Commit deduplicated quarantine evidence | ACK after commit and alert |

Follow [RabbitMQ consumer acknowledgement rules](https://www.rabbitmq.com/docs/confirms#consumer-acks). A process crash can interrupt any step. Reconcile expired attempts as uncertain and apply the channel-specific retry policy before claiming again.

## Scaling and acceptance checks

Start with four in-process workers. Add competing consumers to the same queue during a rolling deployment or grow a bounded pool. Drain workers when reducing concurrency. Cap total in-flight jobs across replicas against provider quotas and database capacity. Avoid assuming FIFO completion.

- [x] A push success followed by an email timeout creates one email retry. Redelivery does not submit push again.
- [ ] Crash after claim, after provider acceptance, between channels, and after result commit before ACK. Check attempt history and recovery in each case.
- [ ] Two consumers racing one job produce a single live lease. A stale owner cannot overwrite a later result.
- [ ] Test malformed payloads, unavailable storage, lost ACKs and broker reconnection. No job disappears without a durable outcome or recovery obligation.

## Agreed behavior

Change worker count at startup or scale replicas. Use development fakes only. Push has a 10-second deadline and email has 30 seconds under a 60-second lease. Retry uncertain email submissions despite possible duplicates. Allow six attempts with 5, 10, 20, 40 and 60 second delays, up to 20% jitter capped at 60 seconds, and respect longer provider minimums. See [configuration](../../../README.md#publishing-and-delivery).

**Next stage** [08 · Persistent inbox and read state](08-inbox.md)
