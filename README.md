# Notification service

See the [13-stage implementation plan](docs/implementation/README.md) for the proposed design, feature breakdown and review checklists.

The local prototype provides a Go HTTP server, JWT access checks and static responses. It works without PostgreSQL or RabbitMQ. **The demo POST returns a static 202 without storing or sending anything.** Keep real gateway traffic disconnected until the durable receipt contract and delivery pipeline have been tested.

## Run locally

Use Go 1.27.4 and PowerShell from the project root. For an existing checkout, add `APP_ENV=development` to your private `.env` or set `$env:APP_ENV = 'development'` in both terminals. On a fresh checkout, copy [.env.example](.env.example) to `.env`. Set a random 64-character hex JWT_SECRET for the demo. The four separate passwords are only needed for local dependencies. Keep secrets private.

Process variables take precedence over `.env`, followed by nonsecret defaults. With APP_ENV unset or set to production, the service exposes only health routes. Liveness returns 200 and readiness returns 503 until durable acceptance is available. The greeting and all notification routes return 404. The development token command also requires development mode.

```powershell
go mod download
go test ./...
go run .
```

In another development terminal, generate 15-minute development tokens and try both roles.

```powershell
$api = 'http://127.0.0.1:8001/api/v1/notifications'
$serviceToken = go run ./cmd/devtoken service
$userToken = go run ./cmd/devtoken user
$service = @{ Authorization = "Bearer $serviceToken" }
$user = @{ Authorization = "Bearer $userToken" }

Invoke-RestMethod -Method Post -Uri $api -Headers $service
Invoke-RestMethod -Uri $api -Headers $user
Invoke-RestMethod -Uri "$api/unread-count" -Headers $user
Invoke-RestMethod -Method Patch -Uri "$api/123/read" -Headers $user
Invoke-RestMethod -Method Patch -Uri "$api/read-all" -Headers $user
```

The local JWT contract uses HS256 with `JWT_SECRET`, issuer `pmf-gateway`, audience `notification-service`, an expiry, a nonempty subject and a `token_use` of `service` or `user`. The demo subjects are `okr-service` and `user-123`. A missing or invalid bearer token returns 401. A valid token for the wrong role returns 403. Agree on signing keys and claims with the gateway team before integration. Keep `devtoken` local.

| Method | Path | Access | Response |
| --- | --- | --- | --- |
| GET | `/` | Public | 200, original JSON greeting |
| GET | `/health/live` | Public | 200, Alive |
| GET | `/health/ready` | Public | 200 in development with separate PostgreSQL and RabbitMQ results. Production and draining return 503. |
| POST | `/api/v1/notifications` | Service | 202, static acceptance |
| GET | `/api/v1/notifications` | User | 200, static inbox |
| GET | `/api/v1/notifications/unread-count` | User | 200, 0 |
| PATCH | `/api/v1/notifications/{id}/read` | User | 200, static confirmation |
| PATCH | `/api/v1/notifications/read-all` | User | 200, static confirmation |

### Readiness

`GET /health/ready` runs an authenticated PostgreSQL ping and RabbitMQ connection check concurrently with a shared three-second deadline. Each uses its own runtime URL or local credentials. An unavailable, unconfigured or timed-out dependency reports `down`. The API starts without either dependency.

```json
{"status":"ready","postgresql":"up","rabbitmq":"down"}
```

The example shows a working demo with an unavailable broker. The demo serves static responses even when both checks fail. Production reports `not_ready` until durable acceptance is available. During shutdown the server skips new probes and returns 503 with `{"status":"not_ready"}`. Liveness never contacts either service.

### HTTP behavior

The table above describes development mode. POST and PATCH accept empty bodies or one valid JSON value. The demo checks syntax only. The default body limit is 64 KiB. Application errors use JSON with `code`, `message` and `request_id`. Supply a single X-Request-ID containing 1–128 ASCII letters, digits, dots, underscores or hyphens. The service echoes it or generates a new ID. This identifies one request attempt and cannot serve as a receipt or idempotency key.

See [.env.example](.env.example) for the complete HTTP settings. The initial limits are 256 accepted connections and 64 concurrent notification handlers. Saturation of the handler limit returns 503. No per-caller quota applies. Header reads allow 5s, total reads 10s, application work 5s and writes 20s. Keep the combined header and write budget below the gateway's 60s timeout. Idle keep-alive connections expire after 60s. Ctrl+C allows 10s for shutdown.

### Local dependencies

Use Docker Compose to start an isolated development copy of PostgreSQL 17 and RabbitMQ. Use distinct random passwords for POSTGRES_PASSWORD, MIGRATION_PASSWORD, DB_PASSWORD and RABBITMQ_PASSWORD. Set POSTGRES_PORT, RABBITMQ_PORT and RABBITMQ_MANAGEMENT_PORT to change loopback bindings. Local clients derive URLs from these ports and credentials. Remove the old fixed URL templates from existing local files to follow port changes. Explicit DATABASE_URL, MIGRATION_DATABASE_URL and RABBITMQ_URL values override local construction. The migration command uses only migration credentials.

```powershell
docker compose up -d --wait
docker compose run --rm bootstrap
go run ./cmd/migrate up
go run ./cmd/migrate version
go run ./cmd/checkdeps
```

PostgreSQL uses `127.0.0.1:5433/pmf_master_db`. RabbitMQ uses `127.0.0.1:5673` with the [management UI](http://127.0.0.1:15673/) on port 15673. The connection check authenticates to both without writing data. Use `docker compose stop` to retain local data.

### Notification migrations

The bootstrap service uses the local PostgreSQL administrator `pmf` to run [roles.sql](migrations/bootstrap/roles.sql) on new or existing volumes. This creates the schema and two login roles. Rerunning bootstrap checks existing ownership and leaves existing passwords unchanged. For managed databases, provision equivalent roles with the database administrator.

| Command | Effect |
| --- | --- |
| `go run ./cmd/migrate up` | Apply pending embedded migrations under `notification_migrator`. Safe to repeat. |
| `go run ./cmd/migrate version` | Read the version and dirty flag. First use initializes `notification.schema_migrations`. |
| `go run ./cmd/migrate down` | Reverse one migration. |
| `go run ./cmd/migrate down 2` | Reverse two migrations, newest first. |

Run migrations once per deployment before starting replicas. Only the migration command needs owner credentials. Use `notification_runtime` for `DATABASE_URL`. The local pool defaults to 0–4 connections with a five-second operation deadline including acquisition.

**Rollback can delete accepted data.** Test down migrations on disposable databases. Prefer a forward fix on populated deployments. If a migration leaves dirty history, stop deployment, inspect the failed SQL and actual schema with the database owner, and reconcile or restore the last consistent version before retrying. The command never clears a dirty flag automatically.

### Verification

Each component keeps its unit tests in a local `tests/` folder. Open the corresponding `tests.md` for the inputs and expected results, or run all unit tests from the project root with `go test -count=1 -v ./...`.

| Test guide | What it covers |
| --- | --- |
| [Service startup and shutdown](tests/tests.md) | Occupied ports, slow clients, connection limits, draining and disconnects |
| [Configuration](internal/config/tests/tests.md) | Environment precedence, timeouts, ports and database settings |
| [HTTP routes and middleware](internal/transport/http/tests/tests.md) | Endpoints, JWT access, payload limits, request IDs, recovery and overload |
| [PostgreSQL pool](internal/postgres/tests/tests.md) | Invalid connection settings and safe errors |
| [Migration command](cmd/migrate/tests/tests.md) | Arguments, rollback counts and credential errors |
| [PostgreSQL integration](tests/integration/postgres/tests.md) | Schema migrations, permissions, constraints, concurrent transactions, query plans and restore |

The integration suite requires Docker and starts its own ephemeral `postgres:17-alpine` container on a random loopback port. It ignores local database URLs. It exercises the migration executable, permissions, concurrent reservations, 100,000-row fixtures and a schema dump restored to a second database. Use verbose output to inspect the query plans.

```powershell
go mod verify
go test ./...
go vet -tags=integration ./...
go test -count=1 -v -tags=integration ./tests/integration/postgres/...
```

## Project layout

```text
main.go                       HTTP startup and dependency wiring
cmd/
  checkdeps/main.go           PostgreSQL and RabbitMQ connection check
  devtoken/main.go            Local JWT generator
  migrate/main.go             Service-local migration command
  migrate/tests/              Migration command tests and tests.md
migrations/                   SQL pairs and administrator bootstrap
tests/                        Startup and shutdown tests with tests.md
tests/integration/postgres/   Disposable PostgreSQL tests and load fixture
internal/
  auth/jwt.go                 JWT verification and claims
  config/config.go            Environment and .env loading
  config/tests/               Configuration tests and tests.md
  migrate/                    Migration arguments and execution
  postgres/                   Bounded pgx pool and transactions
  postgres/tests/             Pool tests and tests.md
  transport/http/
    auth.go                   Bearer authentication and role checks
    middleware.go             Request IDs, logs, recovery and resource limits
    router.go                 Routes and static handlers
    server.go                 HTTP listener and shutdown
    tests/                    Router and middleware tests with tests.md
compose.yaml                  Local dependencies and persistent volumes
.env.example                  Configuration template
go.mod, go.sum                Go dependencies and checksums
```
