# 04 · JWT authentication and authorization

[All stages](../README.md) · [Previous](03-http-configuration.md) · [Sidecar specification](04a-envoy-sidecar.md) · [Next](05-acceptance.md)

**Status — implemented for local development.** Envoy authenticates JWTs. Go authorizes the verified principal. The [setup guide](../../../README.md) runs both containers and the development tools. Notification routes return static responses.

**Goal** — Run the Notification Service as the first consumer of a reusable Envoy image. [Stage 04A](04a-envoy-sidecar.md) also verifies the same image with a Python consumer. No live Auth Service, API Gateway or second business service is needed.

```text
Development token tool → client → Envoy :8001 → mutual TLS → notification-service :8101
                                  verifies JWT                authorizes the operation
```

## 1. Build the shared image and development tools

- Build the independently versioned `pmf-auth-sidecar` image using the [04A contract](04a-envoy-sidecar.md). Compose uses the local tag by default. Set `SIDECAR_IMAGE` to a digest-pinned reference after registry publication.
- Add a multi-stage Dockerfile with a minimal non-root Linux API target and a separate tools target for `devkeys`, `devtoken`, dependency checks and migrations. Exclude `.env`, generated keys and certificates from Git and Docker build contexts.
- In development only, `devkeys` generates an RSA-3072 signing pair, a public JWKS file and a separate local CA with distinct Envoy client and API server certificates. Use a separate certificate pair for each consumer. Restrict file permissions, refuse overwrites and keep the CA key exclusively in the tooling environment.
- `devtoken` signs RS256 access tokens with `kid=pmf-auth-dev-01` and the [agreed claims](04a-envoy-sidecar.md#token-contract). Accept `service [id]` and `user [id]` with defaults `okr-service` and `user-123`. Give service fixtures `notifications:send` and user fixtures `notifications:read notifications:update`. Allow the test harness to select audiences. Emit only the token on standard output. Provide no issuance endpoint.

## 2. Connect the containers

| Component | Local configuration | Credentials |
| --- | --- | --- |
| Envoy | Publish `127.0.0.1:8001` to container port `8001`. Set audience `notification-service` and upstream `https://notification-service:8101`. | Public JWKS, CA certificate and its own client certificate and key |
| Go API | Bind `HTTP_ADDR=:8101` inside the container. Leave this port unpublished. Set `NOTIFICATION_ALLOWED_SENDERS=okr-service`. | CA certificate, API server certificate and key, application dependency credentials |
| PostgreSQL and RabbitMQ | Keep existing local ports, persistent volumes and explicit database bootstrap and migration workflow. Use Compose service names and container ports from the API. | Existing separate credentials |

Use a dedicated Envoy-to-API network and a separate backend network. Only the API joins both. Mount each runtime credential read-only and pass only that container's settings. Keep signing keys out of both runtime containers. Keep native Go unit tests independent of Docker.

Require mutual TLS on the private listener, including health checks. Verify the client certificate chain, client-auth usage and the exact expected sidecar identity. Envoy must verify the server certificate chain and DNS name. Reject plaintext, an untrusted certificate and another service's sidecar even when the same CA issued its certificate.

Preserve the [Stage 03](03-http-configuration.md) public paths and responses. Allow anonymous GET and HEAD on the two health paths and the development greeting only. Production exposes only health paths with readiness 503 until durable acceptance is ready. Keep the existing 404 and 405 behavior for unknown paths and unsupported methods. Forward readiness over mTLS and fail it while draining or when the upstream is unavailable. Keep liveness independent of the database and broker.

## 3. Authorize requests in Go

Replace `requireToken` and the in-process JWT verifier with a middleware that consumes the [trusted headers](04a-envoy-sidecar.md#identity-contract) after mTLS verification. Remove `JWT_SECRET` and legacy `token_use` handling. Keep JWT dependencies confined to tooling and tests.

Construct `Principal{Kind, ID, Scopes}`, attach it using a private context key and pass it explicitly into business operations. Keep reusable permission checks in the application layer so future transports enforce the same rules. Match complete scope names and sender IDs. An empty sender allowlist permits no sends.

| Route under `/api/v1/notifications` | Caller | Required scope | Additional rule |
| --- | --- | --- | --- |
| POST collection | Service | `notifications:send` | Verified ID appears in `NOTIFICATION_ALLOWED_SENDERS` |
| GET collection and `/unread-count` | User | `notifications:read` | Own inbox |
| PATCH `/{id}/read` and `/read-all` | User | `notifications:update` | Own inbox |

Reject body fields that override the caller, including `source_service` and `caller_id`. Ignore identity overrides in query parameters and other headers. Keep `recipient_id` valid as the intended recipient on creation.

- [Stage 05](05-acceptance.md) stores the verified service ID as `source_service`. Retries with refreshed tokens keep the same sender and `Idempotency-Key`.
- [Stage 08](08-inbox.md) filters every read and update by verified user ID. Another user's item and a missing item both return 404.
- [Stage 02](02-postgresql.md) assumes globally unique IDs. If IDs are tenant-local, extend the signed identity, trusted headers and storage keys with a verified tenant before production.

## 4. Migrate and verify

Update `.env.example`, the root README and component test guides in the implementation change. Replace the legacy secret and gateway issuer settings. Reject all HS256 tokens at cutover and generate fresh fixtures. The demo still returns static responses and performs no notification writes.

After configuring the local dependency passwords and making the sidecar image available, run the following commands in PowerShell. Generate keys only on the first run.

```powershell
docker compose --profile tools build
docker compose run --rm devkeys
docker compose up -d --wait
$api = 'http://127.0.0.1:8001/api/v1/notifications'
$sender = docker compose run --rm devtoken service okr-service
$user = docker compose run --rm devtoken user user-123
Invoke-RestMethod -Method Post -Uri $api -Headers @{ Authorization = "Bearer $sender" }
Invoke-RestMethod -Uri $api -Headers @{ Authorization = "Bearer $user" }
```

### Acceptance checks

- [x] Run `go mod verify`, `go test -count=1 ./...`, `go vet ./...` and `go build ./...`. Exercise authorization directly with no JWT, network or database dependencies.
- [x] Validate Compose and the rendered Envoy config. Run the [two-consumer integration suite](04a-envoy-sidecar.md#prove-reuse-before-release) against the real image with disposable credentials.
- [x] Test both caller types on every route. Verify 202 for authorized creation, 200 for authorized inbox calls, 401 for invalid authentication, 403 for insufficient scope or sender permission and 400 for body identity overrides.
- [x] Preserve request IDs, response formats, size limits, overload handling, timeouts, readiness, graceful shutdown and production route isolation. Verify the API starts without JWT material.
- [x] Record the tested image digest, test results and outstanding production work. Keep real traffic disconnected until trusted issuance, managed certificates and durable acceptance are verified.

### Verification record

On 2026-12-22 both consumers ran `pmf-auth-sidecar:1.0.0` from a single locally built Linux image. Run `python ../auth-sidecar/tests/run.py` to verify the exact image ID on each deployment. The [sidecar checks](04a-envoy-sidecar.md#prove-reuse-before-release) record the tested local ID. The isolated Compose stack also reached migration version 5 with a clean state and reported both PostgreSQL and RabbitMQ up. Remote JWKS, a registry release and managed certificate rotation remain future work.

**Next stage** [05 · Notification creation and transactional outbox](05-acceptance.md)
