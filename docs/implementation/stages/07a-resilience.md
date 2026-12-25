# 07A · Resilience, load and failover

[Previous](07-worker.md) · [Next](08-inbox.md) · [Results](../../../test.md)

Run from the notification service directory. The test runner builds a Linux AMD64 service, starts disposable containers on a dedicated Docker network, and verifies the database before migration. PostgreSQL, RabbitMQ, mTLS keys, JWTs and fake provider logs belong to one run. Each replica has an Envoy sidecar. Use a local Docker engine, Go, PowerShell and the local `pmf-auth-sidecar:1.1.0` image. See [testing](../../testing.md).

## Profiles

```powershell
./scripts/test-resilience.ps1 -Profile smoke
./scripts/test-resilience.ps1 -Profile outage
./scripts/test-resilience.ps1 -Profile crash
./scripts/test-resilience.ps1 -Profile replicas
./scripts/test-resilience.ps1 -Profile quorum
./scripts/test-resilience.ps1 -Profile load -Workload smoke
./scripts/test-resilience.ps1 -Profile all
```

The all profile includes one selected workload, defaulting to smoke. Use the [load profiles](../../../tests/load/tests.md) for longer runs. Reports are JSON lines in the ignored test-results directory. The same tests run directly with `go test '-tags=integration,resilience' -count=1 -timeout 35m -run '^TestCrashBoundaries$' ./tests/integration/postgres`.

| Scenario | Evidence |
|---|---|
| Smoke | Ten two-channel receipts through Envoy, PostgreSQL, RabbitMQ and fakes |
| Outage | Stop the broker for 60 seconds and 5 seconds during requests. Verify pending work, same-key retry on a transient 503, automatic recovery and provider calls. Separate tests check queue overflow and storage rejection. |
| Publisher crash | Kill after claim, before send, after send, after confirmation, after database marking, mid-batch and during a storage outage. |
| Consumer crash | Kill on receipt, after claiming, before provider submission, after acceptance, between channels, after retry commit, before ACK, during quarantine and during a storage outage. |
| Replicas | Race twelve requests sharing one key across three Envoy listeners. Remove two instances, verify survivor progress, restart and roll all three. |
| Quorum | Check three online queue members. Lose a follower, recover it, lose the leader, lose majority and restore it. Verify durable work and successful delivery. |

The Go fixture shares the existing migration and restore test harness. It creates containers by ID directly so destructive actions can require the test label and exact ID. Quorum nodes share a Docker DNS alias. The replica test distributes requests across sidecars from the test client. No external load balancer is required.

The resilience build pauses at an armed checkpoint using a per-replica temporary directory. Only the coordinator kills the verified test process. Default builds have inert checkpoints. The fake records provider keys outside the process. A lost reply can cause duplicate submission, while completed channels must stay completed. No real push or SMTP credentials are used.

Stage 13 still requires production-sized capacity, real provider verification and release review. PostgreSQL recovery here tests restart of the same disposable instance, not database high availability.
