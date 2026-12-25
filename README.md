# Notification service

See the [13-stage implementation plan](docs/implementation/README.md) for the proposed design, feature breakdown and review checklists.

The Linux containers run the Go API behind the [reusable Envoy sidecar](docs/implementation/stages/04a-envoy-sidecar.md). Envoy verifies access tokens. The API accepts the assigned Envoy client certificate over mutual TLS and authorizes each request. **POST now commits a receipt and inbox item to PostgreSQL.** External channels also create pending delivery rows and a shared outbox event. A background publisher sends event IDs to RabbitMQ. Development workers simulate push and email. The development inbox endpoints still return sample data.

Follow [one POST from port 8001 to the Go handler and back](docs/request-walkthrough.md) to see which files run at startup, which functions run on each request and where to set breakpoints.

## Publishing and delivery

Start RabbitMQ alongside PostgreSQL with `docker compose up -d --wait postgres rabbitmq`. Set a broker URL or credentials even if the broker will start later. The HTTP API can continue accepting work while PostgreSQL has capacity during a broker outage.

**Use isolated development databases and brokers.** With `APP_ENV=development`, four workers consume queued work by default and record simulated acceptance without contacting recipients. This includes existing pending work. Set `FAKE_PROVIDERS=false` to leave messages queued. Production rejects fake providers and runs only the publisher until real adapters are available.

See [.env.example](.env.example) for settings. Restart to change worker count. Each worker owns one connection and channel with prefetch 1. The default 60s delivery lease covers a 10s push or 30s email call plus persistence. Six attempts include the original send. Uncertain email sends retry automatically and can produce duplicates.

The publisher declares durable quorum queues `notification.delivery.v1` and `notification.delivery.v1.dlq`. Compose uses one broker. Native production requests three replicas and requires a suitably sized cluster. Coordinate queue argument changes with the broker operator before restarting, since incompatible declarations fail. Inspect broker logs on repeated reconnects. At roughly 100,000 queued jobs RabbitMQ rejects new publications and PostgreSQL retains the work. Check stale publication warnings, exhausted or held deliveries, quarantine and the dead-letter queue. Automatic dead-letter replay is deferred to Stage 11.

See [test isolation](docs/testing.md) and [Stage 07A](docs/implementation/stages/07a-resilience.md) for disposable test environments. The local development commands below use your configured data.

## Run locally

See [Verify Stage 05 offline](docs/verify-offline.md) for a no-download restart, manual authorization checks and request tracing in PowerShell.

Use Docker Compose with Linux containers. Keep `auth-sidecar` and `notification-service` as sibling directories. Run these commands from `notification-service`. Copy [.env.example](.env.example) to `.env` only on a fresh checkout, set `APP_ENV=development` and supply four distinct random dependency passwords. Existing users can remove legacy `JWT_SECRET` and `JWT_ISSUER=pmf-gateway` entries. Old HS256 tokens no longer work.

```powershell
docker build -t pmf-auth-sidecar:1.1.0 ../auth-sidecar
docker compose --profile tools build
docker compose run --rm devkeys
docker compose up -d --wait postgres
docker compose run --rm bootstrap
docker compose run --rm migrate up
docker compose up -d --wait
```

**Upgrading from Stage 04** - Set `SIDECAR_IMAGE=pmf-auth-sidecar:1.1.0` if pinned in `.env` and rebuild as above. With existing credentials, substitute `docker compose run --rm devkeys --mailbox-only` for the full generation command once. Skip it if `mailbox.json` already exists. Keep the existing database volume and run bootstrap and migrate as above.

Key generation runs **once** and refuses to overwrite existing files. Run it before starting the containers. On native Linux, create a private `.devkeys` directory owned by your user and set `PMF_USER` to your numeric non-root `uid:gid` in `.env` so the tools and runtime can read the bind mounts. Docker Desktop uses the image default `10001:10001`. To rotate development keys, select a fresh `PMF_KEY_DIR`, generate again and recreate both containers. Preserve the original mailbox key ring for stored destinations when changing TLS or JWT keys. Secure the directory locally. Only `devtoken` receives the JWT signing key at issuance time.

Use `docker compose up -d --wait envoy` to check liveness without starting the database or broker. Compose still requires the password variables. Envoy publishes `127.0.0.1:8001` by default. Change `ENVOY_PORT` for another host port. The API's container port 8101 is private. The proxy and API communicate using TLS 1.3. Production mode exposes health paths and the protected POST and refuses development key or token generation.

Generate fresh 15-minute tokens and create a real local inbox entry in PowerShell.

```powershell
$api = 'http://127.0.0.1:8001/api/v1/notifications'
$serviceToken = docker compose run --rm devtoken service okr-service
$userToken = docker compose run --rm devtoken user user-123
$service = @{ Authorization = "Bearer $serviceToken" }
$user = @{ Authorization = "Bearer $userToken" }

$service['Idempotency-Key'] = [guid]::NewGuid().ToString()
$body = '{"recipient_id":"user-123","type":"okr.assigned","subject":"New objective","body":"Review it","channels":[]}'
# Repeat the next command with the same headers and body to recover the same ID.
Invoke-RestMethod -Method Post -Uri $api -Headers $service -ContentType application/json -Body $body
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
| GET | `/health/ready` | Public | 200 when accepting writes, otherwise 503. |
| POST | `/api/v1/notifications` | Service | 202 with committed `notification_id` |
| GET | `/api/v1/notifications` | User | 200, static inbox |
| GET | `/api/v1/notifications/unread-count` | User | 200, 0 |
| PATCH | `/api/v1/notifications/{id}/read` | User | 200, static confirmation |
| PATCH | `/api/v1/notifications/read-all` | User | 200, static confirmation |

### Readiness

`GET /health/ready` checks PostgreSQL schema compatibility, write access, capacity and broker connectivity. PostgreSQL must be writable and within budget. Broker availability is diagnostic. Missing configuration fails startup. A configured database can come online after startup. Liveness stays independent. Draining rejects new work and fails readiness.

### Acceptance configuration

- Set `NOTIFICATION_STORAGE_BYTES` explicitly in production. Development defaults to 1 GiB. The API samples the notification schema's allocated table and index bytes every five seconds on demand. At 90% it declines new requests with 503 and still checks existing receipts. Allow headroom for concurrent writes, other schemas, WAL and growth. Monitor physical free space independently.
- Mount `MAILBOX_KEYS_FILE` read-only (default `/etc/pmf/mailbox.json` in containers). Supply JSON shaped like `{"active":"k2","keys":{"k2":"<base64 of 32 random bytes>"}}`. Use independent secrets for each environment. Add the new key to all readers before activating it for writers, restart replicas to load changes, and retain older keys until existing records and backups no longer require them. Never regenerate a key under the same ID.
- The API stores email destinations with AES-256-GCM. Envelope bytes are version 1, a one-byte key ID length, the ASCII key ID, a random 12-byte nonce and the sealed address including its tag. Associated data combines the versioned header through the key ID with the notification UUID string. Message content and metadata remain readable in PostgreSQL.
- Keep one unambiguous recipient namespace per deployment. Authorized senders own the recipient-to-address mapping. Use production secrets, verified database TLS and encrypted disks and backups before live traffic. The bundled Compose deployment uses local development trust.

### HTTP behavior

Follow the [Stage 05 request contract](docs/implementation/stages/05-acceptance.md#request-and-response-contract). Supply JSON and a stable `Idempotency-Key` per logical message. Matching retries return the same UUID. Valid changed content under the same sender and key returns 409. Retry transient failures with the original identity, key and payload. A 202 confirms durable acceptance. Provider delivery is asynchronous.

The default body limit is 64 KiB. Application errors use JSON with `code`, `message` and `request_id`. Supply a single X-Request-ID containing 1–128 ASCII letters, digits, dots, underscores or hyphens. The service echoes it or generates a new ID. This identifies one request attempt and cannot serve as a receipt or idempotency key.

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

The integration suite requires Docker and starts disposable PostgreSQL 17 and RabbitMQ 4 containers on a random loopback port. It ignores local database URLs. It exercises the migration executable, permissions, concurrent reservations, 100,000-row fixtures and a schema dump restored to a second database. Use verbose output to inspect the query plans.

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
  devkeys/main.go             Development CA, mTLS, JWKS and mailbox keys
  devtoken/main.go            Local RS256 JWT generator
  migrate/main.go             Service-local migration command
  migrate/tests/              Migration command tests and tests.md
migrations/                   SQL pairs and administrator bootstrap
tests/                        Startup and shutdown tests with tests.md
tests/integration/postgres/   Disposable PostgreSQL tests and load fixture
internal/
  notification/application/   Authorization, acceptance and replay policy
  notification/domain/        Notification validation
  mailbox/                    Destination encryption and rotation
  config/config.go            Environment and .env loading
  config/tests/               Configuration tests and tests.md
  migrate/                    Migration arguments and execution
  postgres/                   Bounded pgx pool and transactions
  postgres/tests/             Pool tests and tests.md
  transport/http/
    auth.go                   Verified sidecar identity and permissions
    create.go                 POST headers and receipt responses
    create_json.go            Strict decoding and safe JSON error messages
    middleware.go             Request IDs, logs and recovery
    limits.go, deadline.go     Concurrency, body limits and timeouts
    router.go                 Routes and development inbox handlers
    server.go                 HTTP listener and shutdown
    tests/                    Router and middleware tests with tests.md
deploy/routes.json            Route contract for Envoy
Dockerfile                    Linux API and tool targets
compose.yaml                  Envoy, API, local dependencies and volumes
.env.example                  Configuration template
go.mod, go.sum                Go dependencies and checksums
```


See the [architecture](docs/architecture.md), [contributor rules](AGENTS.md) and [test results](test.md).
