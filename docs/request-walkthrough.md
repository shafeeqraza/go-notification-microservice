# Follow one notification request through Envoy and Go

Start with a single question. **When Postman sends a POST to port 8001, which line of code decides whether it receives a 202?** Open [router.go, line 50](../internal/transport/http/router.go#L50). You can already see the answer for today's development server.

```go
demo("POST", "", application.Send, 202, "Demo: notification accepted")
```

That line runs during startup. It registers a handler. The handler writes the response later, after a request passes every check. We'll follow both parts.

**What you'll observe in Stage 04.** Envoy verifies the token. Go checks permission and writes a static response. No notification is saved or sent. The [offline simulator](../notification-flow.html) continues into planned Stage 05, where Go will commit a PostgreSQL transaction before replying.

**Where to resume.** If both containers are already running, jump to [send one request](#send-one-request). If you're investigating a failure, use [the stopping points](#where-did-the-request-stop).

Keep the two checkouts side by side. Links to notification code are relative to this document. Sidecar links open the matching GitHub revision. Offline, open the displayed paths under `../auth-sidecar` from the notification repository root.

## What starts before you click Send?

### 1. Docker publishes one port and two programs listen

Open [compose.yaml](../compose.yaml#L80) and compare these entries, shown here with the default host port.

```yaml
envoy:
  ports:
    - "127.0.0.1:8001:8001"
  environment:
    UPSTREAM_URL: https://notification-service:8101
```

| Address | Who uses it? | What it means |
| --- | --- | --- |
| `127.0.0.1:8001` | Postman on your computer | Docker forwards traffic arriving at this host address to port 8001 inside the Envoy container. |
| `0.0.0.0:8001` | Envoy inside its container | Envoy listens on all IPv4 interfaces in that container. |
| `notification-service:8101` | Envoy on the shared Docker network | Docker DNS resolves the Go container's service name. The API's [listener settings](../compose.yaml#L62) use `:8101`. Compose leaves this port private. |

Changing `ENVOY_PORT` changes the host port. Envoy still listens on 8001 inside its container. An app in a different container on the same network can call `http://envoy:8001`. Its own `127.0.0.1` points back to itself.

### 2. The sidecar starts in Go and hands control to Envoy

Read these files in the **auth-sidecar** checkout in order.

| Open | Follow this call |
| --- | --- |
| [Dockerfile](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/Dockerfile#L8) | The final image contains Envoy plus our Go executable. Docker starts `/usr/local/bin/pmf serve`. |
| [cmd/render/main.go](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/cmd/render/main.go#L13) | `main()` calls `bootstrap.Serve()` on the normal startup path. |
| [internal/bootstrap/envoy.go](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/internal/bootstrap/envoy.go#L14) | `Serve()` loads settings and passes the template path, validator and launcher to `startEnvoy()`. |
| [internal/bootstrap/settings.go](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/internal/bootstrap/settings.go#L26) | `loadSettings()` parses the HTTPS upstream, issuer, audience, key ID, time limits and mounted files. [checkKey()](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/internal/bootstrap/jwks.go#L10) checks the public key configuration. |
| [internal/bootstrap/routes.go](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/internal/bootstrap/routes.go#L17) | `compileRoutes()` checks each [route policy](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/internal/policy/route.go#L18) and calls `buildRoute()`. Production mode currently keeps only health routes. |
| [internal/bootstrap/envoy.go](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/internal/bootstrap/envoy.go#L24) | `renderBootstrap()` fills the YAML template, writes a temporary config and returns its path. `validateEnvoy()` checks it with `--mode validate`. |
| [internal/bootstrap/exec_linux.go](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/internal/bootstrap/exec_linux.go#L8) | `launch()` replaces the Go process with Envoy using `syscall.Exec`. |

Here's the handoff in our Linux launcher.

```go
return syscall.Exec(binary, append([]string{binary}, args...), os.Environ())
```

On success the Go launcher never returns. The same process ID now runs Envoy. A breakpoint in `bootstrap.Serve()` will fire when the container starts. Sending ten more POSTs won't hit it again.

**Where did the route come from?** Compose mounts [deploy/routes.json](../deploy/routes.json#L6) at `/etc/pmf/routes.json`. Find this entry.

```json
{"method":"POST","path":"/api/v1/notifications"}
```

[buildRoute()](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/internal/bootstrap/routes.go#L55) matches the method and path, adds `pmf.mode = protected` and selects the JWT requirement named `access`. It also selects the upstream cluster `api` and a 20-second route timeout. A cluster is Envoy's name for a set of possible destinations. Here the set contains one service.

Open [config/envoy.yaml.tmpl](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/config/envoy.yaml.tmpl#L29) and find `routes: {{json .Routes}}`. That's where the Go-generated route table goes. The template is rendered once at startup. Envoy uses the resulting configuration for subsequent requests.

### 3. Where does the TCP socket actually open?

In [config/envoy.yaml.tmpl](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/config/envoy.yaml.tmpl#L8) you'll find the line that prompted this walkthrough.

```yaml
socket_address: {address: 0.0.0.0, port_value: 8001}
```

The YAML describes the socket. Envoy's compiled networking code asks the OS to create a socket, bind it to port 8001 and listen. On a new TCP connection a worker accepts a connected socket. The listening socket remains available for more clients. One persistent connection can carry several HTTP requests.

For a Go comparison, imagine calling `net.Listen("tcp", ":8001")` followed by `Accept()` in a loop. Envoy uses worker event callbacks. [Envoy's request lifecycle](https://www.envoyproxy.io/docs/envoy/latest/intro/life_of_a_request) describes what happens between accepting the connection and running HTTP filters.

### 4. Go starts a second listener on 8101

Switch to **notification-service**. Both servers must be ready before our POST can succeed.

1. [main.go](../main.go#L14) calls [config.Load()](../internal/config/config.go#L42), creates a shutdown context and calls `bootstrap.Run()`.
2. [internal/bootstrap/application.go](../internal/bootstrap/application.go#L13) constructs the readiness probes, calls [NewRouterWithChecks()](../internal/transport/http/router.go#L20) and passes that router into `httpapi.Run()`. The notification POST is registered only when `cfg.Development` is true.
3. [internal/transport/http/server.go](../internal/transport/http/server.go#L17) calls `net.Listen("tcp", cfg.HTTP.Addr)`. This is the actual Go listener. [serverTLS()](../internal/transport/http/tls.go#L13) loads the service certificate, key and trusted CA.
4. [serve()](../internal/transport/http/server.go#L37) caps connections, wraps the listener in TLS and starts Go's HTTP server. These are the key lines, with intervening setup omitted.

```go
ln = netutil.LimitListener(ln, h.MaxConnections)
ln = tls.NewListener(ln, tc)
go func() { done <- server.Serve(ln) }()
```

**Why do you see a request every five seconds?** The [Compose health check](../compose.yaml#L100) runs `pmf health` as a separate command. Its [health branch](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/cmd/render/main.go#L14) sends a real `GET /health/live` to the local Envoy listener. That request has its own ID. It doesn't exercise the protected POST.

## Send one request

Use the [local setup](../README.md#run-locally) or [offline restart instructions](verify-offline.md) first. These examples assume development mode, default ports and the allowed sender `okr-service`.

In PowerShell from `notification-service`, generate a short-lived development token and send a request. The example keeps the token in a variable and prints only the status, response body and request ID.

```powershell
$token = docker compose run --rm --no-deps --pull never -T devtoken service okr-service
if ($LASTEXITCODE -ne 0 -or !$token) { throw 'Token generation failed' }
$id = "learning-$([guid]::NewGuid())"
$params = @{
    Method = 'POST'
    Uri = 'http://127.0.0.1:8001/api/v1/notifications'
    Headers = @{ Authorization = "Bearer $token"; 'X-Request-ID' = $id }
    ContentType = 'application/json'
    Body = '{"recipient_id":"user-123","subject":"New objective assigned","body":"Review the objective"}'
}
$response = Invoke-WebRequest @params -UseBasicParsing
$response.StatusCode
$response.Content
$response.Headers['X-Request-ID']
docker compose logs --no-color envoy notification-service | Select-String -SimpleMatch $id
```

Envoy can buffer access logs. If only the Go line appears, wait a few seconds and rerun the last command with the same `$id`.

In Postman use the same URL, POST method, a fresh bearer token, an `X-Request-ID` such as `learning-001` and the same raw JSON body. Keep tokens out of shared logs and screenshots. If you reuse an ID, several requests may match your log search.

## What runs on each POST?

### 5. Envoy turns TCP bytes into an HTTP request

On a fresh connection, Postman and the listener complete the TCP handshake. Postman sends the HTTP method, path, headers and body. The [HTTP connection manager](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/config/envoy.yaml.tmpl#L14) parses the bytes. If you're curious about the C++ side, search for `ConnectionManagerImpl::onData` in [Envoy's HTTP implementation](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/http/conn_manager_impl.cc). The HTTP codec parses the stream and emits events such as receiving headers. Filters can start work before the entire body has arrived.

The [http_filters list](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/config/envoy.yaml.tmpl#L65) gives the execution order. Each filter can continue processing or end the request with a local response.

### 6. Filter one cleans the headers

Open [filters/sanitize.lua](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/filters/sanitize.lua#L11). Envoy calls `envoy_on_request(handle)`. The callback removes caller-supplied `x-pmf-*` identity fields and proxy control headers, checks the request ID and reads the selected route's metadata.

```lua
local meta = handle:route():metadata("pmf")
local mode = meta:get("mode")
```

This is where the `mode` from `buildRoute()` is used. Missing paths get 404. Unsupported methods get 405. Public routes drop the bearer token. Our protected POST must supply exactly one bearer header within the configured size limit with a three-part JWT. A missing or malformed header gets 401 here.

**Try predicting the next step.** A caller sends `Bearer abc.def.ghi`. It has three parts, so it can pass this format check. The next filter still has to verify the token.

### 7. Filter two verifies the JWT

In [config/envoy.yaml.tmpl](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/config/envoy.yaml.tmpl#L71), follow `access` to the provider `pmf`. The provider reads the bearer token, verifies the signature against the public key in `/etc/pmf/jwks.json` and checks issuer, audience and expiration. Our development issuer is `pmf-auth-dev` and the expected audience is `notification-service`.

The verification code ships inside Envoy. See [JWT Filter::decodeHeaders](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/jwt_authn/filter.cc) and search for `verifier->verify`. With the local JWKS configured, the proxy can do this work without a network call to an issuer.

Look at `header_in_metadata` and `payload_in_metadata`. They give the next filter access to the verified JWT header and claims inside this request's stream. A verification failure ends the request in Envoy. The [local reply rules](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/config/envoy.yaml.tmpl#L45) turn local authentication failures into 401 responses. An upstream Go authorization failure keeps its 403.

### 8. Filter three creates the identity headers

Open [filters/identity.lua](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/filters/identity.lua#L31). This second `envoy_on_request()` callback reads the verified metadata and removes Authorization. [identity()](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/filters/identity.lua#L17) checks the RS256 algorithm, JWT type, key ID, subject and scope format. [valid_times()](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/filters/identity.lua#L10) checks issuance, expiry and optional start time with the configured lifetime and clock tolerance.

For the sample request, `sub = service:okr-service` and `scope = notifications:send` become these headers.

```http
X-PMF-Principal-Type: service
X-PMF-Principal-ID: okr-service
X-PMF-Scopes: notifications:send
```

Notice why the order matters. The first filter erased caller-supplied versions of those headers. This filter builds fresh values using the verified token. The next connection authenticates the proxy that sends those values to Go.

### 9. Filter four forwards the request and waits for the response

The [router filter](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/config/envoy.yaml.tmpl#L92) uses the matched route's `api` cluster. [Cluster configuration](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/config/envoy.yaml.tmpl#L96) resolves `notification-service` through Docker DNS. Envoy takes an existing connection from the pool or opens a new one, with a three-second connect timeout. The router's C++ entry point is [Filter::decodeHeaders in router.cc](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/router/router.cc).

For a new connection, check both sides of the TLS handshake.

| Who checks whom? | Code | What must match? |
| --- | --- | --- |
| Envoy checks Go | [Upstream TLS configuration](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/config/envoy.yaml.tmpl#L108) | The configured CA must trust the server certificate and its DNS identity must match the upstream host. |
| Go checks Envoy | [serverTLS() and VerifyConnection](../internal/transport/http/tls.go#L26) | Go requires a verified client certificate with exactly one URI matching `spiffe://pmf.dev/notification-service/envoy`. |

The JWT identifies the original caller. The TLS certificate identifies the proxy connecting to Go. Those checks answer different questions.

Envoy forwards the POST over HTTPS with the verified identity headers and the request body. It keeps the original HTTP exchange open while Go works. Its workers can process other connections during that wait. The local Postman-to-Envoy hop in this example uses plain HTTP on loopback. Mutual TLS protects the Envoy-to-Go hop.

## How Go handles the request

### 10. Find the hidden call to ServeHTTP

Open the installed Go standard library. In PowerShell, locate the relevant lines for your Go version.

```powershell
$server = Join-Path (go env GOROOT) 'src/net/http/server.go'
Select-String -Path $server -SimpleMatch -Pattern 'l.Accept()', 'go c.serve(', 'c.readRequest(', 'serverHandler{c.server}.ServeHTTP', 'w.finishRequest()'
```

For HTTP/1.x, `Server.Serve` accepts a connection and starts `c.serve` in a goroutine. On that connection Go handles TLS, reads the request, prepares a response writer and calls the configured handler. The first handler is the one assigned by [router.go](../internal/transport/http/router.go#L61).

```go
router.Handler = Observe(mux)
```

### 11. Read the middleware from the outside in

Open the [route registration](../internal/transport/http/router.go#L43). The following is the expanded composition for this POST, with the local variable names retained. The server builds it once. Each request runs the returned handlers from the outside in.

```go
Guard(slots, int64(cfg.HTTP.MaxBodyBytes),
    requirePrincipal(cfg.AllowedSenders, application.Send,
        validateBody(
            Deadline(cfg.HTTP.RequestTimeout,
                text(202, "Demo: notification accepted"),
            ),
        ),
    ),
)
```

At each step, look for `next(w, r)` or `next.ServeHTTP(...)`. That's how one layer hands control to the next. A failure followed by `return` skips the inner handlers.

| Order | Where to stop | What to inspect |
| --- | --- | --- |
| 1 | [Observe](../internal/transport/http/middleware.go#L59) | Reads the request ID, stores it in the context and response header, wraps the writer and defers logging. Here `next` is the Go router. |
| 2 | [ServeMux registration](../internal/transport/http/router.go#L26) | The mux matches `POST /api/v1/notifications` to the handler assembled above. Set a request breakpoint in Guard. The registration itself has already run. |
| 3 | [Guard](../internal/transport/http/limits.go#L14) | Acquires an in-flight slot and applies the body limit. Defaults are 64 slots and 65,536 bytes. Full capacity returns 503 and an oversized body returns 413. |
| 4 | [requirePrincipal](../internal/transport/http/auth.go#L23) | Calls [verifiedPrincipal](../internal/transport/http/auth.go#L41) to check verified TLS chains and read the principal headers. A missing or malformed identity gets 401. |
| 5 | [Principal.Allows](../internal/notification/application/authorization.go#L21) | Requires the send scope, a service principal and membership in the configured sender list. A failed permission check gets 403. |
| 6 | [Principal context](../internal/transport/http/auth.go#L36) | Adds the principal to the request context. Handlers can retrieve it using `PrincipalFromContext(r.Context())`. |
| 7 | [validateBody](../internal/transport/http/limits.go#L32) | Reads the bounded body and validates nonempty JSON writes. Rejects identity overrides such as `source_service`. Restores the reader so the handler can read the body again. |
| 8 | [Deadline](../internal/transport/http/deadline.go#L11) | Starts the five-second handler budget. The next handler receives a cancellable context and a writer that rejects late response headers. |
| 9 | [text](../internal/transport/http/handlers.go#L10) | Writes the configured HTTP status and text. This is the last application handler in the current demo. |

**Why can a valid token get 403?** Look at [authorization.go](../internal/notification/application/authorization.go#L21). After checking the required scope, the send policy evaluates this expression.

```go
return p.Kind == "service" && slices.Contains(senders, p.ID)
```

For our example, Go sees a service named `okr-service` with the send scope. The [default sender list](../compose.yaml#L63) includes that ID. A different service with a valid token and the same scope still needs permission from the API.

### 12. Follow the response writer back to Postman

The code in [handlers.go](../internal/transport/http/handlers.go#L12) is short.

```go
w.Header().Set("Content-Type", "text/plain; charset=utf-8")
w.WriteHeader(status)
io.WriteString(w, body)
```

1. [deadlineWriter.WriteHeader](../internal/transport/http/deadline.go#L33) checks the deadline. Here `committed` means that the HTTP status has been chosen. It says nothing about database storage.
2. [response.WriteHeader](../internal/transport/http/middleware.go#L45) records the status for logging and passes it to Go's HTTP writer. The body follows through the writers' `Write` methods.
3. As the handlers return, Go cancels the deadline context, releases the slot and runs the [deferred log](../internal/transport/http/middleware.go#L66). The HTTP server finishes the response and flushes buffered output.
4. Envoy receives the response over the private connection and relays the status, headers and body to the waiting caller. The [access log](https://github.com/shafeeqraza/auth-sidecar/blob/054ccb7c94cd1289f1dd5f8e95228064ee15ad36/config/envoy.yaml.tmpl#L35) includes the request ID, response code, flags and elapsed time.

The expected result is HTTP **202 Accepted** with the body `Demo: notification accepted`. Compare the response's `X-Request-ID` with both logs. A later request can reuse the connections.

## Where did the request stop?

Use a fresh request ID for each experiment. Search by ID so that periodic health checks don't confuse the results.

| Try this in development | Expected result | Where to look |
| --- | --- | --- |
| Remove the Authorization header | 401 | Envoy's sanitizer. Go should have no request log for this ID. |
| Use an expired token beyond the clock tolerance | 401 | Envoy's JWT and identity filters. Go should have no request log for this ID. |
| Use a valid user token on POST | 403 | Both logs. Inspect `Principal.Allows` in Go. |
| Use an authorized token and add `"caller_id":"fake"` to the body | 400 | Both logs. Inspect `validateBody`. |
| Send the original example | 202 | Both logs. Inspect the status passed to `text`. |

See the [offline verification guide](verify-offline.md) for runnable failure cases and [test results](../test.md) for automated checks. To step through Go, use a debug build with symbols. The [default container build](../Dockerfile#L6) strips them.

## What changes when Stage 05 lands?

The [planned acceptance handler](implementation/stages/05-acceptance.md) will replace the static POST handler. Go will derive the sender from the request context and use a stable `Idempotency-Key` to recognize retries. Use a fresh request ID to trace each HTTP attempt, even when retries share an idempotency key.

Go will save the receipt, inbox notification, requested channel records and initial delivery job in one PostgreSQL transaction. For a new request it must confirm the commit before sending 202. A matching retry can return the stored receipt. Envoy will relay the JSON receipt with its `notification_id` to the original caller. Publication and provider delivery proceed independently.

In the simulator, **Planned · Transaction** shows these future writes. In the current server, a breakpoint in `text()` is the end of the POST path.
