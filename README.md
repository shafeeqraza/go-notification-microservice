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
| GET | `/health/ready` | Public | 200, demo HTTP readiness only |
| POST | `/api/v1/notifications` | Service | 202, static acceptance |
| GET | `/api/v1/notifications` | User | 200, static inbox |
| GET | `/api/v1/notifications/unread-count` | User | 200, 0 |
| PATCH | `/api/v1/notifications/{id}/read` | User | 200, static confirmation |
| PATCH | `/api/v1/notifications/read-all` | User | 200, static confirmation |

### Local dependencies

Use Docker Compose to start an isolated development copy of the shared PostgreSQL database and RabbitMQ. The connection check authenticates to both without creating tables, queues or messages.

```powershell
docker compose up -d --wait
go run ./cmd/checkdeps
```

PostgreSQL uses `127.0.0.1:5433/pmf_master_db`. RabbitMQ uses `127.0.0.1:5673` with the [management UI](http://127.0.0.1:15673/) on port 15673. Both use the account `pmf` and separate passwords from `.env`. Use `docker compose stop` to stop the containers and retain local data.

## Project layout

```text
main.go                       HTTP startup and dependency wiring
cmd/
  checkdeps/main.go           PostgreSQL and RabbitMQ connection check
  devtoken/main.go            Local JWT generator
internal/
  auth/jwt.go                 JWT verification and claims
  config/config.go            Environment and .env loading
  transport/http/
    auth.go                   Bearer authentication and role checks
    router.go                 Routes and static handlers
    router_test.go            Route permissions and token tests
compose.yaml                  Local dependencies and persistent volumes
.env.example                  Configuration template
go.mod, go.sum                Go dependencies and checksums
```

