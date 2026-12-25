# Load profiles

Use `./scripts/test-resilience.ps1 -Profile load -Workload normal -Seconds 8` for a short burst. Omitting Seconds runs the full selected profile. Never supply a target URL. The runner launches k6 on a private test network and generates the service identity and signing keys. Do not run workload.js standalone.

| Workload | Target requests per second | Seconds |
|---|---:|---:|
| smoke | 5 | 30 |
| baseline | 10 | 120 |
| normal | 50 | 300 |
| high | 200 | 600 |
| stress | 10 to 1,000 | 300 |
| soak | 80% of -SustainableRate | 1,800 |

Set SustainableRate from a measured rate at which backlog stays stable. The test mixes 50% both channels, 25% push, 15% email and 10% inbox only. Every 50th successful iteration repeats its key. Replay checks retry 503 responses after 5 s and 10 s. Initial overload responses remain counted separately. Tokens rotate every ten minutes.

Inspect accepted, duplicate, overload, unexpected and dropped counts separately. The runner samples database connections, ready queue depth, CPU and memory for the service, broker and database, records outstanding and published event counts, and compares receipt and notification counts with successful requests plus a warmup. It checks all deliveries and fake provider calls after drain. Delivery percentiles are in seconds and HTTP percentiles in milliseconds.

Use a dedicated Docker host for large profiles. The default publisher can claim at most ten events per poll, so a ten-minute burst can take hours to drain. The recovery deadline allows a minute plus a quarter second per outstanding event. A passed correctness check alone does not certify the requested throughput.
