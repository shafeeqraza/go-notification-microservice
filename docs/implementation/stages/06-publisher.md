# 06 · RabbitMQ publisher

[All stages](../README.md) · [Previous](05-acceptance.md) · [Next](07-worker.md)

**Goal** — Publish every due notification event to a single durable RabbitMQ queue. The prerequisite is stage 05 committing outbox rows. Keep publishing in the Go process, outside the HTTP request path.

## Broker contract

Use a durable queue named `notification.delivery.v1` and publish through the default exchange with that exact routing key. Prefer a quorum queue for replicated production deployments. Record the queue type, replication policy, overflow behavior and delivery limit as deployment configuration. A single local broker cannot survive the loss of its host.

Set persistent delivery mode, mandatory routing, publisher confirms, JSON content type and AMQP message ID equal to `event_id`. Keep the envelope small. An example initial event follows.

```json
{
  "version": 1,
  "event_id": "d4011040-46a7-4905-8cc7-1f539c56acb3",
  "notification_id": "6c173703-10bf-47ed-87f1-334ecbaf31bd",
  "delivery_id": null
}
```

A null delivery ID covers the notification’s initial external channels. A retry identifies one delivery. Redelivering the same event preserves its ID. Scheduling a later attempt creates a new event ID. Workers load the protected content from PostgreSQL.

## Files and publishing sequence

1. `internal/worker/publisher.go` runs a cancellable poll loop. Start with one poll per second, a bounded batch and a small randomized startup offset.
2. `internal/postgres/outbox.go` selects due pending rows or expired claims in due-time order using `FOR UPDATE SKIP LOCKED`. Assign a unique lease token and expiry, increment publication attempts and commit. Use [PostgreSQL locking clauses](https://www.postgresql.org/docs/current/sql-select.html#SQL-FOR-UPDATE-SHARE) only for competing work claims.
3. `internal/notification/application/publish.go` hands each claimed event to a publisher interface with a deadline shorter than the remaining lease. Release any unstarted claims safely on shutdown.
4. `internal/rabbitmq/publisher.go` opens a confirm-enabled channel. Register return, confirm and close handlers before sending. Begin with one outstanding publication per channel. Correlate returns by message ID and confirms by channel sequence number.
5. A positive confirm can accompany an unroutable mandatory message. Process the corresponding return before deciding success, including buffered returns in the Go client. Follow [RabbitMQ publisher confirm semantics](https://www.rabbitmq.com/docs/confirms#when-publishes-are-confirmed).
6. Mark `published_at` only for a routed positive confirm under the current lease. Preserve any earlier worker resolution. Release failed claims with a future `available_at` and a safe reason. A stale publisher may never overwrite a newer owner.

## Failure behavior

| Failure | Recovery |
| --- | --- |
| Broker offline or channel closes | Pause, reconnect with backoff, restore topology and confirm handlers |
| Mandatory return | Keep the event pending and alert on topology mismatch |
| NACK or confirm timeout | Record an uncertain publication and reschedule with the same event ID |
| Process dies after publish and before marking | Lease expires and the event can appear twice. Stage 07 checks channel state. |
| Database down during confirmation | Leave the committed claim recoverable. Recheck the row before retrying. |
| Confirmed event remains unresolved too long | Stage 11 reconciles outstanding delivery state and republishes missing work under a lease |

## Scale and acceptance checks

Keep publisher connections separate from consumers. Increase bounded in-flight publications only after measuring confirms and validating correlation under concurrency. Size leases for the entire batch or claim smaller batches. Monitor oldest due age, return rate, expired leases and confirmation latency. Review [quorum queue delivery limits](https://www.rabbitmq.com/docs/quorum-queues#poison-message-handling) so repeated connection failures cannot silently strand database work.

- [ ] Two publishers claiming concurrently do not own the same unexpired row.
- [x] A missing route with a positive broker confirm never sets `published_at`.
- [ ] Kill the publisher before send, after send and after confirmation. Each event eventually reaches the worker, with duplicate events handled safely.
- [ ] Verify reconnection, delayed jobs, storage failure and bounded memory under a broker outage. Inspect a sample message for sensitive data.

## Deployment defaults

The publisher uses a one-second interval, batches of ten, five-second confirms, a 60-second lease and a five-minute stale threshold. The quorum queue uses reject-publish overflow, a 100,000 message target, delivery limit 20 and at-least-once dead-lettering through `notification.delivery.v1.dlx` to `notification.delivery.v1.dlq`. See [configuration](../../../README.md#publishing-and-delivery). Validate capacity and timing in staging.

**Next stage** [07 · Delivery worker and acknowledgements](07-worker.md)
