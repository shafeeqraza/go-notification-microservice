# Running the checks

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
