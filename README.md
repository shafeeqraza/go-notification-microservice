# Notification service

See the [13-stage implementation plan](docs/implementation/README.md) for the proposed design, feature breakdown and review checklists.

The local prototype provides a Go HTTP server, JWT access checks and static responses. It works without PostgreSQL or RabbitMQ. **The demo POST returns a static 202 without storing or sending anything.** Keep real gateway traffic disconnected until the durable receipt contract and delivery pipeline have been tested.

## Run locally

Use Go 1.27.4 and PowerShell from the project root. This workspace already has a local `.env`. On a fresh checkout, copy `.env.example` to `.env` and fill each blank with a separate random 64-character hex string. Keep the file private.

```powershell
go mod download
go test ./...
go run .
```

In another terminal, generate 15-minute development tokens and try both roles.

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
| GET | `/health/ready` | Public | JSON with `status`, `postgresql` and `rabbitmq`. Returns 200 when both authenticated checks succeed, or 503 when either is down or unconfigured. Both checks share a three-second deadline. |
| POST | `/api/v1/notifications` | Service | 202, static acceptance |
| GET | `/api/v1/notifications` | User | 200, static inbox |
| GET | `/api/v1/notifications/unread-count` | User | 200, 0 |
| PATCH | `/api/v1/notifications/{id}/read` | User | 200, static confirmation |
| PATCH | `/api/v1/notifications/read-all` | User | 200, static confirmation |

### Local dependencies

Use Docker Compose to start an isolated development copy of PostgreSQL 17 and RabbitMQ. If your `.env` predates Stage 02, keep the existing secrets, add separate random `MIGRATION_PASSWORD` and `DB_PASSWORD` values, and copy the two database URL **templates** and pool settings from [.env.example](.env.example). Set the passwords before the URLs in the file. The migration command reads `MIGRATION_DATABASE_URL` independently of JWT and RabbitMQ.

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
migrations/                   SQL pairs and administrator bootstrap
tests/integration/postgres/   Disposable PostgreSQL tests and load fixture
internal/
  auth/jwt.go                 JWT verification and claims
  config/config.go            Environment and .env loading
  postgres/                   Bounded pgx pool and transactions
  transport/http/
    auth.go                   Bearer authentication and role checks
    router.go                 Routes and static handlers
    router_test.go            Route permissions and token tests
compose.yaml                  Local dependencies and persistent volumes
.env.example                  Configuration template
go.mod, go.sum                Go dependencies and checksums
```

