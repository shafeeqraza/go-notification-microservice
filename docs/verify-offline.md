# Verify Stage 05 offline

Use PowerShell in the `notification-service` directory with Docker Desktop running Linux containers. Use an isolated development database. A successful POST writes an inbox entry and receipt.

## Prepare while online

Follow [Run locally](../README.md#run-locally) once. Keep the sibling `auth-sidecar` checkout, Docker images, local `.env` and generated `.devkeys` directory on this machine. Run `go test ./...` once if you also want Go tests cached for offline use. Avoid pruning Docker images or clearing module caches before going offline.

```powershell
docker compose --profile tools config --quiet
docker compose --profile tools config --images | Sort-Object -Unique | ForEach-Object {
    docker image inspect $_ --format '{{.Id}}' | Out-Null
    if ($LASTEXITCODE -ne 0) { Write-Warning "Missing image $_" }
}
```

Build any missing local images using the setup guide. Fetch PostgreSQL and RabbitMQ with `docker compose pull postgres rabbitmq` if you need them offline. These checks need the Envoy, API, PostgreSQL and devtoken images, generated keys and a migrated database. Keep the same Compose project name because it determines tool image names.

## Start without downloads

If already running, skip the first command. Use the default `APP_ENV=development`, `NOTIFICATION_ALLOWED_SENDERS=okr-service` and loopback port 8001 for the examples. Compose still requires the local password variables.

```powershell
docker compose up -d --wait --no-build --pull never postgres envoy
docker compose ps
```

The published entry point is Envoy. The API listens privately on port 8101 and accepts its assigned Envoy client certificate. For a full dependency check, start the existing stack by omitting `postgres envoy` from the command above. Broker availability does not affect acceptance.

## Make requests and compare results

Paste this block in one PowerShell session. Change the port in `$base` if you overrode `ENVOY_PORT`. Local tokens last 15 minutes. Rerun the block to refresh them. Keep tokens and signing material out of tickets, commits and external decoders.

```powershell
$base = 'http://127.0.0.1:8001'
$api = "$base/api/v1/notifications"
Invoke-RestMethod "$base/health/live"
Invoke-RestMethod "$base/health/ready"

$sender = docker compose run --rm --no-deps --pull never -T devtoken service okr-service
$other = docker compose run --rm --no-deps --pull never -T devtoken service unknown-service
$userToken = docker compose run --rm --no-deps --pull never -T devtoken user user-123
if (!$sender -or !$other -or !$userToken) { throw 'Check the devtoken container output.' }

function Test-NotificationRequest($method, $url, $token, $expected, $body = '') {
    $id = "review-$([guid]::NewGuid())"
    $headers = @{ 'X-Request-ID' = $id }
    if ($method -eq 'POST') { $headers['Idempotency-Key'] = $key }
    if ($token) { $headers.Authorization = "Bearer $token" }
    $params = @{ Method = $method; Uri = $url; Headers = $headers; TimeoutSec = 10 }
    if ($body) { $params.Body = $body; $params.ContentType = 'application/json' }
    try {
        $status = [int](Invoke-WebRequest @params -UseBasicParsing -ErrorAction Stop).StatusCode
    } catch {
        if (!$_.Exception.Response) { throw }
        $status = [int]$_.Exception.Response.StatusCode
    }
    "$method $url -> $status (expected $expected) $id"
    if ($status -ne $expected) { throw "Unexpected HTTP response for $id" }
}

$key = [guid]::NewGuid().ToString()
Test-NotificationRequest GET $api $null 401
Test-NotificationRequest GET $api $userToken 200
Test-NotificationRequest POST $api $userToken 403
Test-NotificationRequest POST $api $other 403
$payload = '{"recipient_id":"user-123","type":"okr.assigned","subject":"Title","body":"Test","channels":[]}'
Test-NotificationRequest POST $api $sender 202 $payload
Test-NotificationRequest POST $api $sender 202 $payload
Test-NotificationRequest POST $api $sender 409 ($payload.Replace('Title','Changed'))
Test-NotificationRequest POST $api $sender 422 '{}'
Test-NotificationRequest POST $api $sender 400 '{"caller_id":"fake"}'
Test-NotificationRequest PATCH "$api/123/read" $userToken 200
```

Liveness returns `Alive`. Readiness requires PostgreSQL. RabbitMQ may report `down`. Check both fields individually. The unknown service has a signed send scope, so its 403 isolates the sender allowlist check. The 400 verifies rejection of an identity override in the request body.

## Find the failing layer

```powershell
docker compose logs --since 10m envoy notification-service | Select-String 'review-'
```

Replace `review-` with one printed request ID to follow a single request. A rejected missing token should appear only in Envoy. An application permission denial should appear in both logs. Docker also calls `GET /health/live` through Envoy every five seconds. The filter hides those probes.

| Symptom | Check |
| --- | --- |
| Connection refused | Check `docker compose ps`, the published loopback port and Docker Desktop. Inspect `docker compose logs --tail 50 envoy notification-service` for startup failures. |
| 404 on every notification route | Check development mode and [the deployed route list](../deploy/routes.json). Verify the sidecar is at least 1.1.0 with production POST enabled. |
| Unexpected 401 | Mint a fresh token, check the local clock and ensure issuer, audience, key ID and mounted JWKS match the signer. See [the development issuer](../internal/devtools/devtoken/devtoken.go). |
| Unexpected 403 | Check caller type, scope and sender allowlist in [the authorization policy](../internal/notification/application/authorization.go). |
| Unhealthy Envoy or 503 | Check the database, migrations, storage budget, API listener, certificate expiry, shared CA, server DNS name and assigned sidecar URI in [Compose](../compose.yaml) and [the TLS checks](../internal/transport/http/tls.go). Keep certificate verification enabled. |
| Missing key files | Check `PMF_KEY_DIR`. Generate keys only in a fresh directory with the cached devkeys image. Recreate both containers together after switching directories. |

For cached Go tests, run `go test -count=1 ./...` with `$env:GOPROXY = 'off'` in a separate PowerShell session. The full cross-language suite builds additional containers and may require network access. Stop only services you started for this walkthrough with `docker compose stop envoy notification-service`.


For the refactor, compare the [per-case results](../test.md) and [architecture walkthrough](architecture.md) with a local run.
