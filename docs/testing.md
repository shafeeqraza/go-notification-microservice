# Running the checks

## Database safety

Automated tests must never target existing infrastructure. Unit tests use fakes and temporary configuration. Database integration tests start new local Docker containers with random loopback ports, per-run networks and generated credentials. The shared [fixture](../internal/testkit/isolation.go) filters inherited environment settings, verifies resource ownership, checks database identity and removes only its own resources. If Docker is unavailable, the integration run fails. Never substitute a developer URL.

Use `go test -count=1 -tags=integration -run TestDatabaseIsolation ./tests/integration/postgres` to verify the decoy, foreign-resource rejection and migration isolation. This works independently of the test runner. The sibling sidecar integration uses `python tests/run.py` in its own checkout and requires a matching temporary project marker.

[Stage 07A](implementation/stages/07a-resilience.md) adds optional failure and workload tests. Use a dedicated Docker host for high load. Test isolation protects database contents, but concurrent suites can compete for host resources. A hard kill of the coordinator can leave resources behind. Check the exact pmf.test.run label and full Docker IDs before removing leftovers. Do not use global cleanup commands.

Manual development walkthroughs, including POST examples, can write to the configured development database. They are separate from these automated tests.

## Commands

From this checkout, run the following in PowerShell. The package parallelism limit also works on memory-constrained hosts.

```powershell
go mod verify
go test -p 1 -count=1 -json -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
go tool cover -html=coverage.out -o coverage.html
go vet ./...
go build ./...
go test -p 1 -race -count=1 ./...
```

Race checks require a supported Go and C toolchain. Each row in [test.md](../test.md) identifies an executable test or subtest and its source. Run a single unit case with the package and test name in the row.

Run the database suite with Docker available using `go test -count=1 -tags=integration ./tests/integration/postgres/...`. See the [database case descriptions](../tests/integration/postgres/tests.md) and [manual HTTP checks](../docs/verify-offline.md).

Run `node tests/notification-flow.mjs` with Node 22+ and Chrome or Edge to verify the offline walkthrough simulator. Set `CHROME_BIN` if the executable is outside the default locations. The [browser results](../test.md#interactive-flow-simulator) include simulated Stage 05 behavior. For the running Stage 05 code, follow the [request walkthrough](request-walkthrough.md).
