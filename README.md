# Notification service

See the [13-stage implementation plan](docs/implementation/README.md) for the proposed design, feature breakdown and review checklists.

The Linux containers run the Go API behind the [reusable Envoy sidecar](docs/implementation/stages/04a-envoy-sidecar.md). Envoy verifies access tokens. The API accepts the assigned Envoy client certificate over mutual TLS and authorizes each request. **The demo POST returns a static 202 without storing or sending anything.** Keep real traffic disconnected until durable acceptance and production trust are ready.

Follow [one POST from port 8001 to the Go handler and back](docs/request-walkthrough.md) to see which files run at startup, which functions run on each request and where to set breakpoints.

## Run locally

See [Verify Stage 04 offline](docs/verify-offline.md) for a no-download restart, manual authorization checks and request tracing in PowerShell.

Use Docker Compose with Linux containers. Keep `auth-sidecar` and `notification-service` as sibling directories. Run these commands from `notification-service`. Copy [.env.example](.env.example) to `.env` only on a fresh checkout, set `APP_ENV=development` and supply four distinct random dependency passwords. Existing users can remove legacy `JWT_SECRET` and `JWT_ISSUER=pmf-gateway` entries. Old HS256 tokens no longer work.

```powershell
docker build -t pmf-auth-sidecar:1.0.0 ../auth-sidecar
docker compose --profile tools build
docker compose run --rm devkeys
docker compose up -d --wait
```

Key generation runs **once** and refuses to overwrite existing files. Run it before starting the containers. On native Linux, create a private `.devkeys` directory owned by your user and set `PMF_USER` to your numeric non-root `uid:gid` in `.env` so the tools and runtime can read the bind mounts. Docker Desktop uses the image default `10001:10001`. To rotate development keys, select a fresh `PMF_KEY_DIR`, generate again and recreate both containers. Secure the directory locally. Only `devtoken` receives the JWT signing key at issuance time.

Use `docker compose up -d --wait envoy` for the HTTP demo without starting the database or broker. Compose still requires the password variables. Envoy publishes `127.0.0.1:8001` by default. Change `ENVOY_PORT` for another host port. The API's container port 8101 is private. The proxy and API communicate using TLS 1.3. Production mode exposes only health paths and refuses development key or token generation.

Generate fresh 15-minute tokens and try the demo in PowerShell.

```powershell
$api = 'http://127.0.0.1:8001/api/v1/notifications'
$serviceToken = docker compose run --rm devtoken service okr-service
$userToken = docker compose run --rm devtoken user user-123
$service = @{ Authorization = "Bearer $serviceToken" }
$user = @{ Authorization = "Bearer $userToken" }

Invoke-RestMethod -Method Post -Uri $api -Headers $service
Invoke-RestMethod -Uri $api -Headers $user
Invoke-RestMethod -Uri "$api/unread-count" -Headers $user
Invoke-RestMethod -Method Patch -Uri "$api/123/read" -Headers $user
Invoke-RestMethod -Method Patch -Uri "$api/read-all" -Headers $user
```

The issuer is `pmf-auth-dev`. Envoy requires the `notification-service` audience, RS256, the configured key ID and a namespaced subject. Invalid credentials receive 401. A service needs the `notifications:send` scope and an ID in `NOTIFICATION_ALLOWED_SENDERS`. Set that variable explicitly empty to block all senders. Inbox reads require `notifications:read` and mutations require `notifications:update`. Insufficient permissions return 403. See the [Stage 04 contract](docs/implementation/stages/04-jwt-access.md).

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

The table above describes development mode. POST and PATCH accept empty bodies or one valid JSON value. The demo checks syntax and rejects attempts to supply caller identity in the body. The default body limit is 64 KiB. Application errors use JSON with `code`, `message` and `request_id`. Supply a single X-Request-ID containing 1–128 ASCII letters, digits, dots, underscores or hyphens. The service echoes it or generates a new ID. This identifies one request attempt and cannot serve as a receipt or idempotency key.

See [.env.example](.env.example) for the complete HTTP settings. The initial limits are 256 accepted connections and 64 concurrent notification handlers. Saturation of the handler limit returns 503. No per-caller quota applies. Header reads allow 5s, total reads 10s, application work 5s and writes 20s. Keep the combined header and write budget below the gateway's 60s timeout. Idle keep-alive connections expire after 60s. Ctrl+C allows 10s for shutdown.

### Local dependencies

Use Docker Compose to start an isolated development copy of PostgreSQL 17 and RabbitMQ. Use distinct random passwords for POSTGRES_PASSWORD, MIGRATION_PASSWORD, DB_PASSWORD and RABBITMQ_PASSWORD. Set POSTGRES_PORT, RABBITMQ_PORT and RABBITMQ_MANAGEMENT_PORT to change loopback bindings. Local clients derive URLs from these ports and credentials. Remove the old fixed URL templates from existing local files to follow port changes. Native Go tools honor explicit DATABASE_URL, MIGRATION_DATABASE_URL and RABBITMQ_URL values. The bundled Compose stack connects to its own service names and container ports. The migration command uses only migration credentials.

```powershell
docker compose up -d --wait
docker compose run --rm bootstrap
docker compose run --rm migrate up
docker compose run --rm migrate version
docker compose run --rm checkdeps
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

With Python 3.10+ and Docker running, use `python ../auth-sidecar/tests/run.py` after building the sidecar image. It runs an isolated Docker test with a Go API and Python API, a temporary CA and synthetic identities. It checks identical image IDs, permissions, cross-audience rejection, mTLS, proxy failures and production isolation. No real user credentials or database required.

For native tests, use Go 1.27.4. Most components keep their tests in a local `tests/` folder. Open the corresponding `tests.md` for the inputs and expected results, or run all unit tests from the project root with `go test -count=1 -v ./...`.

| Test guide | What it covers |
| --- | --- |
| [Service startup and shutdown](tests/tests.md) | Occupied ports, slow clients, connection limits, draining and disconnects |
| [Configuration](internal/config/tests/tests.md) | Environment precedence, timeouts, ports and database settings |
| [HTTP routes and middleware](internal/transport/http/tests/tests.md) | Endpoints, verified principals, payload limits, request IDs, recovery and overload |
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
  devkeys/main.go             Development CA, mTLS and JWKS generator
  devtoken/main.go            Local RS256 JWT generator
  migrate/main.go             Service-local migration command
  migrate/tests/              Migration command tests and tests.md
migrations/                   SQL pairs and administrator bootstrap
tests/                        Startup and shutdown tests with tests.md
tests/integration/postgres/   Disposable PostgreSQL tests and load fixture
internal/
  notification/application/   Principal and permission policies
  config/config.go            Environment and .env loading
  config/tests/               Configuration tests and tests.md
  migrate/                    Migration arguments and execution
  postgres/                   Bounded pgx pool and transactions
  postgres/tests/             Pool tests and tests.md
  transport/http/
    auth.go                   Verified sidecar identity and permissions
    middleware.go             Request IDs, logs and recovery
    limits.go, deadline.go     Concurrency, body limits and timeouts
    router.go                 Routes and static handlers
    server.go                 HTTP listener and shutdown
    tests/                    Router and middleware tests with tests.md
deploy/routes.json            Route contract for Envoy
Dockerfile                    Linux API and tool targets
compose.yaml                  Envoy, API, local dependencies and volumes
.env.example                  Configuration template
go.mod, go.sum                Go dependencies and checksums
```


See the [architecture](docs/architecture.md), [contributor rules](AGENTS.md) and [test results](test.md).
