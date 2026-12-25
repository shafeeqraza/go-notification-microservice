# 13 · Integration testing and deployment

[All stages](../README.md) · [Previous](12-operations.md) · [Release review](../README.md#review-process)

**Goal** — Establish that the release survives failures, protects user data and meets an agreed workload. This review requires the contracts, provider tests, recovery behavior and operational controls from stages 01–12.

## Release artifacts and test environments

| Planned location | Deliverable |
| --- | --- |
| `internal/.../*_test.go` | Domain, authorization, retry, provider mapping and adapter contract tests |
| `tests/integration/` | Disposable PostgreSQL and RabbitMQ setup, migrations, concurrency and recovery fixtures |
| `tests/e2e/` | Gateway simulator, signed test principals, OneSignal fake and SMTP sink |
| `tests/load/` | Repeatable traffic profiles, measured limits and comparison reports |
| `Dockerfile` and deployment configuration | Minimal non-root image, runtime configuration, secret references, checks and resource limits |
| CI configuration and release checklist | Reproducible builds, test reports, migration approval, rollout and rollback instructions |

Keep local and CI fixtures isolated from the shared production database. Use synthetic addresses and fake providers by default. Require dedicated test credentials and consenting test recipients for provider smoke checks.

## Verification sequence

1. Build from a clean checkout. Check formatting, dependencies, static analysis, unit tests and the Go race detector on a supported runner. Run data-race tests against concurrent publishing, draining and delivery claims.
2. Upgrade a populated database snapshot with anonymized fixtures. Test backward compatibility with the previous application. Check restricted runtime grants and restore a backup in isolation.
3. Send a gateway request for both channels. Confirm a single receipt, one user-visible item, two delivery outcomes and an acknowledged gateway row. Verify mark-read and count queries as the correct user and another user.
4. Run failure tests at each transaction and network boundary using controlled disconnections and process termination. Inspect durable rows and provider call history after restart.
5. Run steady traffic, a burst, a hot recipient, a provider slowdown, a queue backlog and a rolling deployment. Compare one worker with multiple competing consumers using the same queue.
6. Record acceptance and delivery percentiles separately. Review operational dashboards, alerts, recovery evidence and outstanding risks before allowing live sends.

## Required failure matrix

| Injected fault | Evidence required |
| --- | --- |
| Gateway cannot persist its first request | Original caller retains retry responsibility. No phantom notification appears. |
| Go API unavailable, killed before commit or loses the commit result | Same-key retry eventually produces one receipt and one inbox item |
| Commit succeeds but HTTP reply disappears | Replay returns the original notification ID |
| Broker offline, unroutable publish or missing confirm | Durable outbox survives and republishing is safe |
| Duplicate job or worker crash after one successful channel | Completed channels stay complete. Unfinished work resumes. |
| Provider accepts before result persistence | Push reuses its key. SMTP follows the documented uncertainty policy. |
| Failed retry write, poison job or expired lease | No premature ACK. Recovery or quarantine is durable and observable. |
| One replica drains during peak traffic | Replacement serves requests and unfinished work remains recoverable |

## Capacity review

Agree on peak creates per second, inbox reads per second, channel mix, provider quotas, maximum acceptable backlog age, recovery time and acceptable data loss before the run. Separate target values from measured results.

Estimate planned sends per second as creates per second multiplied by average external channels per request and average attempts per channel. For example, 50 creates per second with 1.5 channels and 1.1 attempts imply 82.5 provider calls per second. This is an illustrative workload. Measure real worker throughput with the same provider mix.

Estimate `drain time in seconds = remaining sends / (sustainable sends per second − incoming sends per second)`. If capacity is at or below incoming load, the backlog cannot drain. Repeat with one slow provider and check both channels. Verify peak replica count times each pool limit fits the shared database allocation, including upgrade overlap.

## TODO before release — Stage 07B publisher throughput

- [ ] Reproduce the [Stage 07A baseline](../../../test.md#test-isolation-and-stage-07a--2026-12-25) on a dedicated host. At 10 requests per second for two minutes, 402 events were unresolved at 118 seconds and the backlog took another 68.5 seconds to drain after traffic stopped.
- [ ] Skip the polling delay after a full successful batch. Keep idle polling and failure backoff. Benchmark configurable publisher concurrency and larger batches separately against lease duration and database pool capacity.
- [ ] If needed, evaluate batched result writes and bounded asynchronous confirms. Preserve per-event lease checks, mandatory returns, confirm correlation and safe retries after disconnects.
- [ ] Rerun the [load profiles](../../../tests/load/tests.md), crash and failover tests after each change. Record sustainable throughput, delivery percentiles, overloads, dropped iterations and drain time. Require stable backlog at the agreed sustained rate and reconcile every accepted notification.

## Deployment and rollback

1. Deploy additive migrations once. Validate compatibility, credentials, queue declarations and backlog limits. Back up before risky data changes.
2. Deploy a small release cohort with providers initially restricted to test recipients. Keep old consumers compatible with new event versions. Enable real gateway traffic only after validating the committed receipt contract.
3. Expand gradually while watching acceptance errors, oldest pending work, delivery latency and provider rejection rates. Add replicas before removing old ones. Maintain bounded prefetch and provider quotas.
4. On regression, stop the rollout, pause unsafe senders, drain and restore the last compatible binary. Preserve receipts, outbox rows, attempts and queued jobs. Use a forward migration for data fixes when rollback would destroy accepted work.
5. Reconcile unresolved events after recovery. Verify restored service against agreed objectives and document any uncertain external submissions.

## Acceptance checks

- [ ] Complete the [Stage 07B publisher throughput TODO](#todo-before-release--stage-07b-publisher-throughput) and link the results.
- [ ] CI, migration rehearsal, integration tests and the failure matrix pass with linked evidence.
- [ ] Review the [service-to-service mTLS checklist](04a-envoy-sidecar.md#service-to-service-mtls) for each deployed connection. Link identity checks, certificate rotation tests and rollback evidence.
- [ ] Load reports show agreed percentile latency, error budget, provider quota compliance, drain time and shared database headroom.
- [ ] Demonstrate backup restoration, rolling replacement and rollback without losing committed notifications or repeating completed channels.
- [ ] Owners approve the operational runbook, duplicate risks, release thresholds and remaining limitations.

## Decisions for review

Select the deployment platform, availability targets, peak workload, rollback triggers and production redundancy. A single Go process, one broker node or one database host each leaves an availability risk. Document which failures the deployment actually tolerates.

[Return to the roadmap](../README.md)
