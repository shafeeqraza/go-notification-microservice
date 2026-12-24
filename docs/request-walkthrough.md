# Stage 05 · Follow a durable POST

Start with the [local setup](../README.md#run-locally). Use the same JWT and idempotency key for a replay. A refreshed token for the same service also works.

```http
POST /api/v1/notifications HTTP/1.1
Host: 127.0.0.1:8001
Authorization: Bearer <service-token>
Content-Type: application/json
Idempotency-Key: walkthrough-001
X-Request-ID: first-attempt

{"recipient_id":"user-123","type":"okr.assigned","subject":"New objective","body":"Review your quarterly objective","channels":["push","email"],"email":"recipient@example.org"}
```

## Breakpoints

1. [Startup](../internal/bootstrap/application.go) loads the mailbox key ring and creates a bounded PostgreSQL pool. The listener can serve liveness before PostgreSQL comes online. The [Envoy routes](../deploy/routes.json) enable the protected POST in both modes with sidecar 1.1.0.
2. [Routing](../internal/transport/http/router.go) applies resource limits, [principal verification](../internal/transport/http/auth.go) and a deadline. Only an allowed service with `notifications:send` can enter the handler. The [handler](../internal/transport/http/create.go) checks the media type and key header. The [decoder](../internal/transport/http/create_json.go) checks the JSON shape. See the [error examples](implementation/stages/05-acceptance.md#failure-contract).
3. [Accept](../internal/notification/application/accept.go) validates the [business rules](../internal/notification/domain/notification.go) and computes the v1 fingerprint. Inspect the sender and channel count. Keep the token, body, destination and raw key out of logs.
4. [ReserveOrLoad](../internal/postgres/accept.go) checks storage capacity. With space available it opens a Read Committed transaction. A new key reserves the UUID, inserts the inbox row and one event, then inserts two deliveries referencing that event. The [key ring](../internal/mailbox/keys.go) seals the email destination with the parent UUID.
5. [WithTx](../internal/postgres/transactions.go) commits before the API returns HTTP 202 and `{"notification_id":"<uuid>"}`. No broker or provider call occurs. For inbox-only acceptance use a new key, omit `email` and send `"channels":[]`. Only the receipt and inbox row are written.

Repeat the request with `X-Request-ID: second-attempt`. The stored receipt supplies the original UUID. Change the body using the same key to see 409. If PostgreSQL becomes unavailable, retry a 503 with the original payload and key. See [offline checks](verify-offline.md) for a PowerShell exercise.

---

# Historical Stage 04 walkthrough

The following annotated trace preserves the earlier static demo for comparison. Its sample payload, image version, line numbers, readiness and hardcoded response describe Stage 04. Use the Stage 05 steps above for the current checkout.

Let's walk through this as if we're sitting together, debugging the application in VS Code, following a single request from Postman until we receive the response.

I'll use **our actual source code**, with clickable file links, and explain what happens behind the scenes whenever a library or framework takes over.

We'll follow this request.

```http
POST http://127.0.0.1:8001/api/v1/notifications

Authorization: Bearer eyJhbGciOiJSUzI1NiIs...
Content-Type: application/json
X-Request-ID: learning-001

{
    "recipient_id": "user-123",
    "subject": "New objective assigned",
    "body": "Review your quarterly objective"
}
```

Assume the JWT is valid and belongs to `okr-service`.

# 1. First, understand our architecture

We currently have two applications involved in this request.

| Application | Technology | Port | Responsibility |
|---|---|---|---|
| auth-sidecar | Go + Envoy (C++) + Lua | 8001 | Authentication and forwarding |
| notification-service | Go | 8101 | Authorization and business logic |

There are two separate execution phases.

- **Startup phase** — Happens when we start our containers.
- **Request phase** — Happens every time someone sends an HTTP request.

Understanding this distinction is essential because some of our files execute only once during startup.

---

# PART 1 — Application startup

## Step 1. Docker starts our containers

📄 [notification-service/compose.yaml](compose.yaml#L80)

```yaml
envoy:
  user: "${PMF_USER:-10001:10001}"
  image: ${SIDECAR_IMAGE:-pmf-auth-sidecar:1.0.0}
  networks: [proxy]
  depends_on: [notification-service]
  ports:
    - "127.0.0.1:${ENVOY_PORT:-8001}:8001"
  environment:
    <<: *jwt
    UPSTREAM_URL: https://notification-service:8101
```

Let's understand this line first.

```yaml
- "127.0.0.1:8001:8001"
```

It has three parts.

| Value | Meaning |
|---|---|
| `127.0.0.1` | Your computer's loopback address |
| First `8001` | Port on your computer |
| Second `8001` | Port inside the Envoy container |

Docker publishes the container port on your computer.

```text
Your computer
127.0.0.1:8001
       │
       │ Docker port mapping
       ▼
Envoy container
0.0.0.0:8001
```

**Publishing a port and listening on a port are two different operations.**

Docker makes the container port reachable. An application inside the container must actually listen for connections.

In our case, that application is Envoy.

Also remember this environment variable.

```yaml
UPSTREAM_URL: https://notification-service:8101
```

It tells our sidecar where to forward authenticated requests.

We'll come back to it shortly.

---

## Step 2. What application starts inside auth-sidecar?

📄 [auth-sidecar/Dockerfile](../auth-sidecar/Dockerfile#L8)

```dockerfile
FROM envoyproxy/envoy:v1.40.2@sha256:...

COPY --from=build /render /usr/local/bin/pmf
COPY config/ /opt/pmf/config/
COPY filters/ /opt/pmf/filters/

USER 10001:10001

ENTRYPOINT ["/usr/local/bin/pmf"]
CMD ["serve"]
```

Look carefully at the `FROM` instruction.

We're using an existing Docker image that already contains the Envoy executable.

Inside our container, we have two important executables.

```text
/usr/local/bin/pmf      ← Our Go application
/usr/local/bin/envoy    ← Envoy's C++ application
```

When Docker starts the container, it executes the equivalent of:

```bash
/usr/local/bin/pmf serve
```

This takes us to our first Go file.

---

## Step 3. The auth-sidecar entry point

📄 [auth-sidecar/cmd/render/main.go — line 13](../auth-sidecar/cmd/render/main.go#L13)

```go
func main() {
    if len(os.Args) == 2 && os.Args[1] == "health" {
        // Health check implementation
        return
    }

    if err := bootstrap.Serve(); err != nil {
        log.Fatal(fmt.Errorf("sidecar startup: %w", err))
    }
}
```

Since Docker passed `serve`, the health-check condition is false.

Execution reaches:

```go
bootstrap.Serve()
```

Let's follow that function.

---

## Step 4. Load the configuration

📄 [auth-sidecar/internal/bootstrap/envoy.go — line 14](../auth-sidecar/internal/bootstrap/envoy.go#L14)

```go
func Serve() error {
    c, err := settings()
    if err != nil {
        return err
    }

    return startEnvoy(
        c,
        "/opt/pmf/config/envoy.yaml.tmpl",
        "/tmp",
        validateEnvoy,
        launch,
    )
}
```

The first function called is:

```go
settings()
```

📄 [auth-sidecar/internal/bootstrap/settings.go — line 22](../auth-sidecar/internal/bootstrap/settings.go#L22)

```go
func settings() (options, error) {
    return loadSettings(os.Getenv, os.ReadFile)
}
```

Inside `loadSettings()`, we read our environment variables.

```go
u, err := url.Parse(getenv("UPSTREAM_URL"))
```

Remember our Compose configuration?

```yaml
UPSTREAM_URL: https://notification-service:8101
```

Go parses that URL.

```go
c.Host = u.Hostname()
c.Port, _ = strconv.Atoi(u.Port())
```

Our configuration now contains values equivalent to:

```go
options{
    Host:     "notification-service",
    Port:     8101,
    Issuer:   "pmf-auth-dev",
    Audience: "notification-service",
    Kid:      "pmf-auth-dev-01",
    Age:      900,
    Skew:     30,
}
```

Next, we load our JWT public key.

```go
keys, err := readFile("/etc/pmf/jwks.json")
```

And validate its configuration.

```go
if err = checkKey(keys, c.Kid); err != nil {
    return c, err
}
```

📄 [auth-sidecar/internal/bootstrap/jwks.go](../auth-sidecar/internal/bootstrap/jwks.go)

This verifies that the configured public key has the expected format, algorithm and key ID.

At this point, no incoming JWT has been verified. We're preparing the application to receive requests.

---

## Step 5. Load the notification service routes

Still inside [settings.go — line 56](../auth-sidecar/internal/bootstrap/settings.go#L56).

```go
routes, err := readFile("/etc/pmf/routes.json")
```

Where does this file come from?

📄 [notification-service/compose.yaml](compose.yaml#L94)

```yaml
volumes:
  - ./deploy/routes.json:/etc/pmf/routes.json:ro
```

Docker mounts our notification service's route configuration inside the Envoy container.

📄 [notification-service/deploy/routes.json](deploy/routes.json)

```json
[
  {
    "method": "GET",
    "path": "/",
    "public": true
  },
  {
    "method": "GET",
    "path": "/health/live",
    "public": true
  },
  {
    "method": "GET",
    "path": "/api/v1/notifications"
  },
  {
    "method": "POST",
    "path": "/api/v1/notifications"
  }
]
```

Notice our POST endpoint doesn't have:

```json
"public": true
```

Therefore, authentication is required.

Next, Go executes:

```go
c.Routes, err = compileRoutes(
    list,
    env == "development",
)
```

---

## Step 6. Convert routes into Envoy configuration

📄 [auth-sidecar/internal/bootstrap/routes.go — line 17](../auth-sidecar/internal/bootstrap/routes.go#L17)

Inside `compileRoutes()`:

```go
mode := "protected"

if r.Public {
    mode = "public"
}
```

By default, every route is protected.

Then:

```go
routes = append(
    routes,
    buildRoute(r.Path, method, mode, ""),
)
```

Let's enter `buildRoute()`.

📄 [routes.go — line 55](../auth-sidecar/internal/bootstrap/routes.go#L55)

```go
match := object{"path": path}
```

We configure the expected path.

```go
if method != "" {
    match["headers"] = []object{
        {
            "name": ":method",
            "string_match": object{
                "exact": method,
            },
        },
    }
}
```

We configure the expected HTTP method.

Then comes an important part.

```go
item := object{
    "match": match,
    "route": object{
        "cluster": "api",
        "timeout": "20s",
    },
    // Route metadata
}
```

We're telling Envoy:

> When a request matches this method and path, forward it to the cluster named `api`, with a 20-second route timeout.

Next:

```go
if mode == "protected" {
    item["typed_per_filter_config"] = object{
        jwtFilter: object{
            "@type": "...",
            "requirement_name": "access",
        },
    }
}
```

This tells Envoy that the route requires JWT authentication using the requirement named `access`.

The resulting configuration is equivalent to the following simplified YAML.

```yaml
match:
  path: /api/v1/notifications
  headers:
    - name: ":method"
      string_match:
        exact: POST

route:
  cluster: api
  timeout: 20s

typed_per_filter_config:
  envoy.filters.http.jwt_authn:
    requirement_name: access
```

This is also how we make the sidecar reusable.

A future service can supply its own `routes.json`, audience, certificates and upstream URL while using the same sidecar implementation.

**One important detail:** Our notification routes are currently enabled in development mode. Production mode currently enables only the health routes.

---

## Step 7. Generate Envoy's final configuration

Execution returns to:

📄 [auth-sidecar/internal/bootstrap/envoy.go — line 24](../auth-sidecar/internal/bootstrap/envoy.go#L24)

```go
func startEnvoy(
    c options,
    templatePath,
    tempDir string,
    validate,
    start processCommand,
) error {
    path, err := renderBootstrap(c, templatePath, tempDir)
```

The `renderBootstrap()` function reads:

📄 [auth-sidecar/config/envoy.yaml.tmpl](../auth-sidecar/config/envoy.yaml.tmpl)

This is a Go template.

For example:

```yaml
issuer: {{json .Issuer}}
audiences: [{{json .Audience}}]
```

Go replaces those placeholders.

```yaml
issuer: "pmf-auth-dev"
audiences: ["notification-service"]
```

Similarly:

```yaml
socket_address:
  address: {{json .Host}}
  port_value: {{.Port}}
```

Becomes:

```yaml
socket_address:
  address: notification-service
  port_value: 8101
```

The generated configuration is saved in a temporary file.

```go
f, err := os.CreateTemp(tempDir, "bootstrap-*.yaml")
```

For example:

```text
/tmp/bootstrap-123456.yaml
```

Envoy will use this generated file.

---

## Step 8. Start the actual Envoy application

📄 [envoy.go — line 31](../auth-sidecar/internal/bootstrap/envoy.go#L31)

```go
const envoy = "/usr/local/bin/envoy"

args := []string{
    "-c", path,
    "--concurrency", "2",
    "--log-level", "warning",
}
```

First, we validate the configuration.

```go
if err := validate(envoy, args); err != nil {
    return err
}
```

This runs Envoy with `--mode validate`.

If everything is correct:

```go
return start(envoy, args)
```

Remember that `start` was passed as `launch`.

📄 [auth-sidecar/internal/bootstrap/exec_linux.go — line 8](../auth-sidecar/internal/bootstrap/exec_linux.go#L8)

```go
func launch(binary string, args []string) error {
    return syscall.Exec(
        binary,
        append([]string{binary}, args...),
        os.Environ(),
    )
}
```

### This is the most important part of the sidecar startup.

`syscall.Exec()` replaces the currently running Go process with the Envoy executable.

It's equivalent to launching:

```bash
/usr/local/bin/envoy \
  -c /tmp/bootstrap-123456.yaml \
  --concurrency 2 \
  --log-level warning
```

After a successful `syscall.Exec()`, our original Go program is gone.

Envoy is now running.

```text
Before syscall.Exec()

PID 1 → Our Go bootstrap application

After syscall.Exec()

PID 1 → Envoy C++ application
```

This explains why you couldn't find `net.Listen()` inside our auth-sidecar Go code.

**Our Go code prepares Envoy. Envoy handles the incoming traffic.**

---

# PART 2 — How Envoy listens on port 8001

## Step 9. Envoy opens a TCP listener

📄 [auth-sidecar/config/envoy.yaml.tmpl — line 7](../auth-sidecar/config/envoy.yaml.tmpl#L7)

```yaml
static_resources:
  listeners:
  - name: pmf
    address:
      socket_address:
        address: 0.0.0.0
        port_value: 8001
```

This is the exact configuration you asked about.

When Envoy reads this configuration, its networking implementation asks the operating system to create a listening socket.

Conceptually, if we were implementing this ourselves in Go, it would look like:

```go
listener, err := net.Listen("tcp", "0.0.0.0:8001")
if err != nil {
    log.Fatal(err)
}

for {
    conn, err := listener.Accept()
    if err != nil {
        continue
    }

    go handleConnection(conn)
}
```

This is illustrative Go code. Envoy implements its networking internally in C++ using an event-driven architecture.

At the operating system level, the important operations are:

| Operation | Purpose |
|---|---|
| `socket()` | Create a TCP socket |
| `bind()` | Associate it with port 8001 |
| `listen()` | Start accepting incoming connection attempts |
| `accept()` | Obtain a connection to a particular client |

Envoy uses worker threads and event callbacks to handle incoming connections efficiently. Our bootstrap requests two worker threads.

You can read Envoy's explanation of these internals in its [Life of a Request documentation](https://www.envoyproxy.io/docs/envoy/latest/intro/life_of_a_request).

### What does `0.0.0.0` mean?

It means listen on all available IPv4 network interfaces inside the container.

Docker separately restricts the published host port to `127.0.0.1`.

At this point, Envoy is ready to receive requests.

---

# PART 3 — Postman sends a request

## Step 10. A TCP connection is established

You click **Send** in Postman.

```http
POST http://127.0.0.1:8001/api/v1/notifications
```

For a new connection, TCP performs a handshake.

```text
Postman                         Envoy
   │                              │
   │──────── SYN ────────────────►│
   │◄─────── SYN-ACK ─────────────│
   │──────── ACK ────────────────►│
   │                              │
   │     Connection established   │
```

Postman can now send HTTP data over that connection.

For an HTTP/1.1 request, the data resembles:

```http
POST /api/v1/notifications HTTP/1.1
Host: 127.0.0.1:8001
Authorization: Bearer eyJhbGci...
Content-Type: application/json
X-Request-ID: learning-001
Content-Length: ...

{"recipient_id":"user-123"}
```

TCP delivers bytes.

Something must understand that those bytes represent an HTTP request with a method, path, headers and body.

That brings us to the next configuration.

---

## Step 11. Envoy parses the HTTP request

📄 [envoy.yaml.tmpl — line 12](../auth-sidecar/config/envoy.yaml.tmpl#L12)

```yaml
filter_chains:
- filters:
  - name: envoy.filters.network.http_connection_manager
```

This loads Envoy's **HTTP Connection Manager**, commonly called HCM.

Its responsibilities include:

- Parsing HTTP requests.
- Managing HTTP connections.
- Processing request headers.
- Matching routes.
- Executing HTTP filters.
- Managing request and response processing.

If you want to see the actual C++ implementation behind this configuration, open Envoy's [conn_manager_impl.cc](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/http/conn_manager_impl.cc) and search for:

```cpp
ConnectionManagerImpl::onData
```

One of the important operations there is:

```cpp
codec_->dispatch(data);
```

The codec processes incoming HTTP data and produces HTTP-level events.

Conceptually, after parsing, Envoy understands our request as something like:

```go
Request{
    Method: "POST",
    Path:   "/api/v1/notifications",
    Headers: map[string]string{
        "Authorization": "Bearer eyJhbGci...",
        "Content-Type":  "application/json",
        "X-Request-ID":  "learning-001",
    },
}
```

The body can arrive in subsequent chunks while the headers are already being processed.

### What happens next?

📄 [envoy.yaml.tmpl — line 29](../auth-sidecar/config/envoy.yaml.tmpl#L29)

```yaml
route_config:
  name: api
  virtual_hosts:
  - name: api
    domains: ["*"]
    routes: {{json .Routes}}
```

Remember the routes that our Go bootstrap generated?

Envoy now has that routing table available.

Our request matches:

```text
Method       POST
Path         /api/v1/notifications
Mode         protected
Requirement  access
Cluster      api
Timeout      20s
```

Envoy can now process the configured HTTP filters.

---

# PART 4 — Authentication inside auth-sidecar

## Step 12. Understand the filter execution order

📄 [envoy.yaml.tmpl — line 65](../auth-sidecar/config/envoy.yaml.tmpl#L65)

We have four HTTP filters configured in this order.

```yaml
http_filters:
- name: pmf.sanitize

- name: envoy.filters.http.jwt_authn

- name: pmf.identity

- name: envoy.filters.http.router
```

Think of these as middleware in Go.

```text
Incoming HTTP request
        │
        ▼
1. sanitize.lua
        │
        ▼
2. JWT Authentication
        │
        ▼
3. identity.lua
        │
        ▼
4. Envoy Router
        │
        ▼
Notification Service
```

Each filter can continue processing or stop the request and return an error.

Let's enter each one.

---

## Step 13. First filter — Sanitize the request

📄 [envoy.yaml.tmpl — line 66](../auth-sidecar/config/envoy.yaml.tmpl#L66)

```yaml
- name: pmf.sanitize
  typed_config:
    "@type": type.googleapis.com/envoy.extensions.filters.http.lua.v3.Lua
    clear_route_cache: false
    default_source_code:
      filename: /opt/pmf/filters/sanitize.lua
```

This tells Envoy to execute our Lua script.

📄 [auth-sidecar/filters/sanitize.lua — line 11](../auth-sidecar/filters/sanitize.lua#L11)

```lua
function envoy_on_request(handle)
    local headers = handle:headers()
```

You might wonder who calls `envoy_on_request()`.

Envoy automatically invokes this callback when the request reaches the Lua filter.

It's similar to how Go's HTTP server invokes an HTTP handler.

### 13.1 Remove untrusted identity headers

```lua
for k,_ in pairs(headers) do
    if k:match("^x%-pmf%-")
        or k:match("^x%-envoy%-")
        or k=="x-user-id"
        or k=="x-caller-id"
        or k=="x-service-name" then

        remove[#remove+1] = k
    end
end

for _,k in ipairs(remove) do
    headers:remove(k)
end
```

Suppose someone sends these headers from Postman.

```http
X-PMF-Principal-Type: service
X-PMF-Principal-ID: okr-service
X-PMF-Scopes: notifications:send
```

Our filter removes them.

Why?

Because the caller must prove its identity using the signed JWT. We cannot trust an identity that the caller simply writes into HTTP headers.

### 13.2 Validate the request ID

```lua
local id = headers:get("x-request-id")
```

The script checks its length, format and uniqueness.

If needed, it replaces an invalid request ID.

Our request has:

```http
X-Request-ID: learning-001
```

This is useful later when debugging both services.

### 13.3 Check the route

📄 [sanitize.lua — line 25](../auth-sidecar/filters/sanitize.lua#L25)

```lua
local meta = handle:route():metadata("pmf")
local mode = meta:get("mode")
```

Remember the `mode` we generated in `buildRoute()`?

This is where we consume it.

```lua
if mode=="missing" then
    return reject(handle,404,"not_found","Not Found")
end

if mode=="method" then
    return reject(
        handle,
        405,
        "method_not_allowed",
        "Method Not Allowed",
        meta:get("allow")
    )
end
```

If the route is public:

```lua
if mode=="public" then
    headers:remove("authorization")
    return
end
```

That explains why `/health/live` works without a JWT.

Our endpoint is protected, so execution continues.

### 13.4 Check the Authorization header

📄 [sanitize.lua — line 33](../auth-sidecar/filters/sanitize.lua#L33)

```lua
local auth = headers:get("authorization")

if not auth
    or #auth > limit
    or headers:getNumValues("authorization") ~= 1
    or not auth:match(
        "^[Bb][Ee][Aa][Rr][Ee][Rr] [%w_%-]+%.[%w_%-]+%.[%w_%-]+$"
    ) then

    return reject(
        handle,
        401,
        "unauthorized",
        "Unauthorized"
    )
end
```

This checks the basic format.

| Incoming header | Result |
|---|---|
| Missing Authorization | 401 |
| Empty Authorization | 401 |
| `Bearer ` | 401 |
| `Basic abc` | 401 |
| Duplicate Authorization headers | 401 |
| `Bearer abc.def.ghi` | Continue to JWT verification |

The signature hasn't been verified yet.

If everything looks correct, the Lua function finishes and Envoy continues to the second filter.

---

## Step 14. Second filter — Verify the JWT

📄 [envoy.yaml.tmpl — line 71](../auth-sidecar/config/envoy.yaml.tmpl#L71)

```yaml
- name: envoy.filters.http.jwt_authn
  typed_config:
    "@type": type.googleapis.com/envoy.extensions.filters.http.jwt_authn.v3.JwtAuthentication

    providers:
      pmf:
        issuer: {{json .Issuer}}
        audiences: [{{json .Audience}}]

        from_headers:
          - name: Authorization
            value_prefix: "Bearer "

        local_jwks:
          filename: /etc/pmf/jwks.json

        forward: false
        require_expiration: true
        clock_skew_seconds: {{.Skew}}

        header_in_metadata: header
        payload_in_metadata: payload

    requirement_map:
      access:
        provider_name: pmf
```

This is where the actual cryptographic verification happens.

We use Envoy's built-in JWT authentication implementation.

### Where is the actual verification code?

It's part of Envoy's C++ source code.

📄 [Envoy jwt_authn/filter.cc](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/jwt_authn/filter.cc)

Search for:

```cpp
Filter::decodeHeaders
```

Inside that implementation, Envoy selects the configured verifier and invokes:

```cpp
verifier->verify(context_);
```

Our YAML configures that verifier. Envoy supplies the implementation.

### What does it verify?

Assume our JWT contains this header.

```json
{
    "alg": "RS256",
    "typ": "JWT",
    "kid": "pmf-auth-dev-01"
}
```

And this payload, with illustrative timestamps.

```json
{
    "iss": "pmf-auth-dev",
    "aud": "notification-service",
    "sub": "service:okr-service",
    "scope": "notifications:send",
    "iat": 1800000000,
    "exp": 1800000900
}
```

Envoy performs the configured checks.

| Check | Expected |
|---|---|
| Signature | Valid against the configured public key |
| Issuer | `pmf-auth-dev` |
| Audience | `notification-service` |
| Expiration | Present and valid within clock tolerance |
| Signing key | Compatible with the configured JWKS |

The public key comes from:

```yaml
local_jwks:
  filename: /etc/pmf/jwks.json
```

Docker mounts that file from our local `.devkeys` directory.

Envoy can perform this verification locally without calling an Auth Service.

If verification fails, Envoy returns `401 Unauthorized`. Our Notification Service never receives that request.

### Where does the verified information go?

These two settings are important.

```yaml
header_in_metadata: header
payload_in_metadata: payload
```

Envoy stores the verified JWT information in internal request metadata.

Conceptually:

```json
{
    "envoy.filters.http.jwt_authn": {
        "header": {
            "alg": "RS256",
            "typ": "JWT",
            "kid": "pmf-auth-dev-01"
        },
        "payload": {
            "sub": "service:okr-service",
            "scope": "notifications:send"
        }
    }
}
```

Our next Lua filter reads that metadata.

You can also review the [official Envoy JWT authentication documentation](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/jwt_authn_filter).

---

## Step 15. Third filter — Extract the verified identity

📄 [auth-sidecar/filters/identity.lua — line 31](../auth-sidecar/filters/identity.lua#L31)

```lua
function envoy_on_request(handle)
    local headers = handle:headers()

    headers:remove("authorization")
```

We remove the original bearer token.

Our Notification Service doesn't need to receive it because Envoy has already performed JWT verification.

Next:

```lua
local jwt = handle:streamInfo()
    :dynamicMetadata()
    :get("envoy.filters.http.jwt_authn")
```

This retrieves the verified JWT data from Envoy's internal metadata.

Then:

```lua
local kind,id,scopes = identity(
    jwt,
    math.floor(handle:timestamp()/1000)
)
```

Let's enter `identity()`.

📄 [identity.lua — line 17](../auth-sidecar/filters/identity.lua#L17)

```lua
local function identity(jwt,now)
    if not jwt or not jwt.header or not jwt.payload then
        return
    end

    local h,p = jwt.header,jwt.payload
```

Additional checks happen here.

```lua
if h.alg~="RS256"
    or h.typ~="JWT"
    or h.kid~=kid then
    return
end
```

We enforce our expected algorithm, token type and key ID.

```lua
if not valid_times(p, now) then
    return
end
```

📄 [identity.lua — line 10](../auth-sidecar/filters/identity.lua#L10)

`valid_times()` checks our additional lifetime requirements, including:

- Maximum token lifetime of 15 minutes.
- Issued-at timestamp.
- Expiration timestamp.
- Clock tolerance of 30 seconds.
- Optional `nbf` timestamp.

Next, we extract the caller's identity.

```lua
local kind,id = p.sub:match(
    "^(%a+):([%w._@%-]+)$"
)
```

Our JWT contains:

```json
"sub": "service:okr-service"
```

The result is:

```lua
kind = "service"
id = "okr-service"
```

Then:

```lua
local scopes = p.scope
```

Result:

```lua
scopes = "notifications:send"
```

Once all checks succeed, execution returns to `envoy_on_request()`.

📄 [identity.lua — line 43](../auth-sidecar/filters/identity.lua#L43)

```lua
headers:replace("x-pmf-principal-type",kind)
headers:replace("x-pmf-principal-id",id)

if scopes~="" then
    headers:replace("x-pmf-scopes",scopes)
end
```

### Look at how our HTTP request has changed

**Before entering Envoy**

```http
POST /api/v1/notifications

Authorization: Bearer eyJhbGci...
Content-Type: application/json
X-Request-ID: learning-001
```

**After authentication**

```http
POST /api/v1/notifications

X-PMF-Principal-Type: service
X-PMF-Principal-ID: okr-service
X-PMF-Scopes: notifications:send
Content-Type: application/json
X-Request-ID: learning-001
```

The request body remains available for forwarding.

Authentication is now complete.

We know which identity the trusted token issuer authenticated and which permissions it granted.

The Notification Service will decide whether that identity is allowed to perform this particular operation.

---

# PART 5 — Forwarding to the Notification Service

## Step 16. Fourth filter — Envoy Router

📄 [envoy.yaml.tmpl — line 92](../auth-sidecar/config/envoy.yaml.tmpl#L92)

```yaml
- name: envoy.filters.http.router
  typed_config:
    "@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router
    suppress_envoy_headers: true
```

This is the component responsible for forwarding the request.

Remember the route configuration generated earlier?

```go
"route": object{
    "cluster": "api",
    "timeout": "20s",
}
```

Envoy now looks up the cluster named `api`.

📄 [envoy.yaml.tmpl — line 96](../auth-sidecar/config/envoy.yaml.tmpl#L96)

```yaml
clusters:
- name: api
  type: STRICT_DNS
  dns_lookup_family: V4_ONLY
  connect_timeout: 3s

  load_assignment:
    cluster_name: api
    endpoints:
    - lb_endpoints:
      - endpoint:
          address:
            socket_address:
              address: {{json .Host}}
              port_value: {{.Port}}
```

After Go renders the template:

```yaml
socket_address:
  address: notification-service
  port_value: 8101
```

How does Envoy know the IP address of `notification-service`?

Docker provides DNS resolution between containers on their shared network.

Both containers belong to the `proxy` network.

```yaml
notification-service:
  networks: [proxy, default]

envoy:
  networks: [proxy]
```

Envoy resolves `notification-service` to the container's internal IP address.

For example:

```text
notification-service → 172.20.0.3
```

That IP is illustrative and can change when containers are recreated.

Envoy obtains an upstream connection to:

```text
https://notification-service:8101
```

It can reuse an existing connection or establish a new one.

### Where is the actual forwarding code?

📄 [Envoy source/common/router/router.cc](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/router/router.cc)

Search for:

```cpp
Filter::decodeHeaders
```

Envoy's router selects the upstream cluster and uses its HTTP connection pool to forward the request.

If we implemented similar basic forwarding in Go, the concept would resemble:

```go
req, err := http.NewRequestWithContext(
    ctx,
    "POST",
    "https://notification-service:8101/api/v1/notifications",
    body,
)

req.Header.Set("X-PMF-Principal-Type", "service")
req.Header.Set("X-PMF-Principal-ID", "okr-service")
req.Header.Set("X-PMF-Scopes", "notifications:send")

resp, err := client.Do(req)
```

This is illustrative code. Envoy handles connection pooling, HTTP forwarding, timeouts and response streaming internally.

---

## Step 17. Establish mutual TLS

Before sending HTTP data over a new upstream connection, Envoy and Go establish mutual TLS.

📄 [envoy.yaml.tmpl — line 108](../auth-sidecar/config/envoy.yaml.tmpl#L108)

```yaml
transport_socket:
  name: envoy.transport_sockets.tls
```

Further down:

```yaml
tls_certificates:
- certificate_chain:
    filename: /etc/pmf/client.crt
  private_key:
    filename: /etc/pmf/client.key
```

Envoy presents its client certificate.

```yaml
validation_context:
  trusted_ca:
    filename: /etc/pmf/ca.crt
```

Envoy also verifies the Notification Service's server certificate, including its expected DNS identity.

On the Go side, we have corresponding verification.

📄 [notification-service/internal/transport/http/tls.go — line 26](internal/transport/http/tls.go#L26)

```go
return &tls.Config{
    MinVersion:   tls.VersionTLS13,
    Certificates: []tls.Certificate{pair},
    ClientAuth:   tls.RequireAndVerifyClientCert,
    ClientCAs:    roots,
```

This requires the client connecting to our Go server to present a trusted certificate.

Then:

```go
VerifyConnection: func(cs tls.ConnectionState) error {
    ids := cs.PeerCertificates[0].URIs

    if len(ids) != 1 || ids[0].String() != c.ClientURI {
        return errors.New("unexpected sidecar identity")
    }

    return nil
},
```

Our expected sidecar identity is configured in Compose.

```yaml
EXPECTED_SIDECAR_URI: spiffe://pmf.dev/notification-service/envoy
```

This is why Go can trust the identity headers received from its authenticated sidecar.

There are two different identities being verified.

| Mechanism | Question answered |
|---|---|
| JWT | Which user or service initiated the request? |
| mTLS | Is the application connecting to Go our assigned Envoy sidecar? |

Once the TLS handshake succeeds, Envoy sends the HTTP request over that encrypted connection.

---

# PART 6 — Inside notification-service

Now let's open our Go application.

## Step 18. Where is Go listening on port 8101?

The Go server has already started while Envoy was starting.

Let's briefly rewind to its startup sequence.

📄 [notification-service/main.go — line 14](main.go#L14)

```go
func main() {
    cfg, err := config.Load()
    if err != nil {
        log.Fatal(err)
    }

    ctx, stop := signal.NotifyContext(
        context.Background(),
        os.Interrupt,
        syscall.SIGTERM,
    )
    defer stop()

    if err := bootstrap.Run(ctx, cfg); err != nil {
        log.Fatal(err)
    }
}
```

### 18.1 Load configuration

📄 [internal/config/config.go — line 42](internal/config/config.go#L42)

```go
func Load() (Config, error)
```

This reads our application configuration, including the settings provided through Compose.

```yaml
HTTP_ADDR: ":8101"

NOTIFICATION_ALLOWED_SENDERS: okr-service

HTTP_REQUEST_TIMEOUT: 5s
HTTP_MAX_BODY_BYTES: 65536
HTTP_MAX_IN_FLIGHT: 64
```

### 18.2 Construct the application

📄 [internal/bootstrap/application.go — line 13](internal/bootstrap/application.go#L13)

```go
func Run(ctx context.Context, cfg config.Config) error {
    checks := health.Checks{
        // PostgreSQL and RabbitMQ health checks
    }

    return httpapi.Run(
        ctx,
        cfg,
        httpapi.NewRouterWithChecks(cfg, checks),
    )
}
```

Two important things happen here.

1. `NewRouterWithChecks()` constructs all HTTP handlers.
2. `httpapi.Run()` starts the HTTP server.

### 18.3 Open the TCP listener

📄 [internal/transport/http/server.go — line 17](internal/transport/http/server.go#L17)

```go
func Run(
    ctx context.Context,
    cfg config.Config,
    router *Router,
) error {
    ln, err := net.Listen("tcp", cfg.HTTP.Addr)
```

**Here is the actual `net.Listen()` you were looking for.**

With our configuration, this becomes:

```go
ln, err := net.Listen("tcp", ":8101")
```

Next:

```go
tc, err := serverTLS(cfg.TLS)
```

This loads the TLS configuration we discussed earlier.

Then:

```go
return serve(
    ctx,
    ln,
    cfg.HTTP,
    router,
    router.Drain,
    tc,
)
```

Enter `serve()`.

📄 [server.go — line 37](internal/transport/http/server.go#L37)

```go
ln = netutil.LimitListener(ln, h.MaxConnections)
```

This limits simultaneous connections.

```go
if tc != nil {
    ln = tls.NewListener(ln, tc)
}
```

This adds TLS handling to the TCP listener.

Next:

```go
server := &http.Server{
    Handler:           handler,
    ReadHeaderTimeout: h.ReadHeaderTimeout,
    ReadTimeout:       h.ReadTimeout,
    WriteTimeout:      h.WriteTimeout,
    IdleTimeout:       h.IdleTimeout,
    MaxHeaderBytes:    h.MaxHeaderBytes,
}
```

Finally:

```go
go func() {
    done <- server.Serve(ln)
}()
```

**This is where Go begins accepting incoming connections.**

---

## Step 19. What happens inside `server.Serve()`?

This is Go's standard library implementation.

You can actually open it on your computer.

📄 [Go standard library — server.go, line 3533](<C:/Program Files/Go/src/net/http/server.go#L3533>)

Inside `Serve()`, you'll find the connection acceptance loop.

Simplified:

```go
for {
    rw, err := l.Accept()

    // Handle connection errors

    c := s.newConn(rw)

    go c.serve(connCtx)
}
```

The important lines on your installed Go version are:

- [Line 3578 — Accept the connection](<C:/Program Files/Go/src/net/http/server.go#L3578>)
- [Line 3608 — Start handling the connection](<C:/Program Files/Go/src/net/http/server.go#L3608>)

For the HTTP/1.x path, Go starts a goroutine to handle the connection.

Inside `c.serve()`:

📄 [Go server.go — line 1953](<C:/Program Files/Go/src/net/http/server.go#L1953>)

Go performs the TLS handshake, reads the HTTP request and constructs the familiar:

```go
*http.Request
```

and:

```go
http.ResponseWriter
```

Eventually, execution reaches:

📄 [Go server.go — line 2161](<C:/Program Files/Go/src/net/http/server.go#L2161>)

```go
serverHandler{c.server}.ServeHTTP(w, w.req)
```

Which ultimately invokes:

```go
handler.ServeHTTP(rw, req)
```

Now we're back inside our application's registered HTTP handlers.

This is how an incoming network request becomes the `r *http.Request` that you normally work with in Go.

---

# PART 7 — Routing and middleware

## Step 20. How did we register the endpoint?

📄 [internal/transport/http/router.go — line 20](internal/transport/http/router.go#L20)

```go
func NewRouterWithChecks(
    cfg config.Config,
    checks health.Checks,
) *Router {
    router := &Router{}

    mux := http.NewServeMux()
```

`http.NewServeMux()` creates Go's HTTP request router.

Later:

```go
const inbox = "/api/v1/notifications"
```

Then we define a function called `demo`.

```go
demo := func(
    method,
    path,
    permission string,
    status int,
    body string,
) {
    handler := validateBody(
        Deadline(
            cfg.HTTP.RequestTimeout,
            text(status, body),
        ),
    )

    register(
        method,
        inbox+path,
        Guard(
            slots,
            int64(cfg.HTTP.MaxBodyBytes),
            requirePrincipal(
                cfg.AllowedSenders,
                permission,
                handler,
            ),
        ),
    )
}
```

And register our POST endpoint.

📄 [router.go — line 50](internal/transport/http/router.go#L50)

```go
demo(
    "POST",
    "",
    application.Send,
    202,
    "Demo: notification accepted",
)
```

Let's expand everything so you can see what this registration actually creates.

```go
mux.HandleFunc(
    "POST /api/v1/notifications",

    Guard(
        slots,
        65536,

        requirePrincipal(
            []string{"okr-service"},
            "notifications:send",

            validateBody(

                Deadline(
                    5*time.Second,

                    text(
                        202,
                        "Demo: notification accepted",
                    ),
                ),
            ),
        ),
    ),
)
```

Finally:

```go
router.Handler = Observe(mux)
```

### Understanding the execution order

Although we construct the handlers from the inside outward, an incoming request executes them from the outside inward.

```text
Observe()
    ↓
ServeMux
    ↓
Guard()
    ↓
requirePrincipal()
    ↓
validateBody()
    ↓
Deadline()
    ↓
text()
```

This is the middleware pattern.

Each middleware receives the next handler as an argument and decides whether to call it.

---

## Step 21. First middleware — Observe

📄 [internal/transport/http/middleware.go — line 59](internal/transport/http/middleware.go#L59)

```go
func Observe(next http.Handler) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {
        start := time.Now()

        id := requestID(r.Header)
```

Our request ID is retrieved.

```text
learning-001
```

Then:

```go
r = r.WithContext(
    context.WithValue(
        r.Context(),
        requestIDKey{},
        id,
    ),
)
```

We store the request ID inside the Go context so that other parts of the application can access it.

```go
w.Header().Set("X-Request-ID", id)
```

We also add it to the response.

Then:

```go
out := &response{ResponseWriter: w}
```

We wrap the response writer so that we can record the HTTP status.

Now look at this section.

```go
defer func() {
    crashed := recover() != nil

    if crashed && out.status == 0 {
        fail(out, 500)
    }

    slog.Info(
        "http request",
        "request_id", id,
        "method", r.Method,
        "route", r.Pattern,
        "status", out.status,
        "duration", time.Since(start),
        "panic", crashed,
    )
}()
```

Because this is a `defer`, it runs when the middleware finishes.

Next:

```go
next.ServeHTTP(out, r)
```

What is `next` here?

Remember:

```go
router.Handler = Observe(mux)
```

Therefore:

```go
next = mux
```

Execution enters Go's `ServeMux`, which finds our registered POST handler.

The first handler for that route is `Guard()`.

---

## Step 22. Second middleware — Guard

📄 [internal/transport/http/limits.go — line 14](internal/transport/http/limits.go#L14)

```go
func Guard(
    slots chan struct{},
    limit int64,
    next http.HandlerFunc,
) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {
```

First:

```go
select {
case slots <- struct{}{}:
    defer func() { <-slots }()

default:
    fail(w, 503)
    return
}
```

Remember this configuration?

```yaml
HTTP_MAX_IN_FLIGHT: 64
```

During startup, we created a buffered channel.

```go
slots := make(chan struct{}, 64)
```

Every active protected request occupies one slot.

| Active requests | Result |
|---|---|
| 1 | Allowed |
| 30 | Allowed |
| 64 | All slots occupied |
| Another request while all 64 are occupied | 503 |

When a request finishes, the deferred function releases its slot.

Next, we check the body size.

```go
if r.ContentLength > limit {
    fail(w, 413)
    return
}
```

Then:

```go
r.Body = http.MaxBytesReader(w, r.Body, limit)
```

This enforces the limit while reading the body, including when its full size wasn't declared upfront.

Finally:

```go
next(w, r)
```

Execution enters `requirePrincipal()`.

---

## Step 23. Third middleware — Read the authenticated caller

📄 [internal/transport/http/auth.go — line 23](internal/transport/http/auth.go#L23)

```go
func requirePrincipal(
    senders []string,
    permission string,
    next http.HandlerFunc,
) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {

        p, verified := verifiedPrincipal(r)
```

Let's follow `verifiedPrincipal()`.

📄 [auth.go — line 41](internal/transport/http/auth.go#L41)

```go
func verifiedPrincipal(
    r *http.Request,
) (application.Principal, bool) {

    if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
        return application.Principal{}, false
    }
```

First, we ensure the request arrived over a verified TLS connection.

The TLS listener has already checked the sidecar's certificate identity.

Next:

```go
kinds := r.Header.Values("X-PMF-Principal-Type")
```

Result:

```go
[]string{"service"}
```

Then:

```go
ids := r.Header.Values("X-PMF-Principal-ID")
```

Result:

```go
[]string{"okr-service"}
```

Then:

```go
scopes := r.Header.Values("X-PMF-Scopes")
```

Result:

```go
[]string{"notifications:send"}
```

After validating the header formats and checking for duplicates, we construct:

```go
return application.Principal{
    Kind:   kinds[0],
    ID:     ids[0],
    Scopes: strings.Fields(
        r.Header.Get("X-PMF-Scopes"),
    ),
}, true
```

Our application now has this Go object.

```go
Principal{
    Kind: "service",
    ID:   "okr-service",
    Scopes: []string{
        "notifications:send",
    },
}
```

Execution returns to `requirePrincipal()`.

```go
if !verified {
    w.Header().Set("WWW-Authenticate", "Bearer")
    fail(w, 401)
    return
}
```

Our identity is valid, so execution continues.

---

## Step 24. Authorization — Is this service allowed to send notifications?

Still inside [auth.go — line 32](internal/transport/http/auth.go#L32).

```go
if !p.Allows(permission, senders) {
    fail(w, 403)
    return
}
```

Now we're entering our application layer.

📄 [internal/notification/application/authorization.go — line 21](internal/notification/application/authorization.go#L21)

```go
func (p Principal) Allows(
    permission string,
    senders []string,
) bool {
```

The values passed to this function are:

```go
permission = "notifications:send"

senders = []string{
    "okr-service",
}
```

First:

```go
if p.ID == "" ||
    strings.ContainsAny(p.ID, " :,\t\r\n") ||
    !slices.Contains(p.Scopes, permission) {

    return false
}
```

This checks whether the principal has the required scope and a valid ID.

Then:

```go
switch permission {
case Send:
    return p.Kind == "service" &&
        slices.Contains(senders, p.ID)

case Read, Update:
    return p.Kind == "user"

default:
    return false
}
```

For our POST request, this evaluates to:

```go
return "service" == "service" &&
    slices.Contains(
        []string{"okr-service"},
        "okr-service",
    )
```

Result:

```go
true
```

### Why do we need this after Envoy already verified the JWT?

Authentication and authorization answer separate questions.

| Check | Result |
|---|---|
| Is the JWT authentic? | Yes |
| Is the token intended for notification-service? | Yes |
| Is the caller a service? | Yes |
| Does it have `notifications:send`? | Yes |
| Is it included in our sender allowlist? | Yes |

Only now do we allow the operation.

A valid JWT belonging to another service can still receive `403 Forbidden`.

This also demonstrates why the authorization policy belongs in our application layer. It understands the Notification Service's business permissions without depending on JWT, Envoy or HTTP.

---

## Step 25. Store the principal in the request context

Execution returns to:

📄 [auth.go — line 36](internal/transport/http/auth.go#L36)

```go
next(
    w,
    r.WithContext(
        context.WithValue(
            r.Context(),
            principalKey{},
            p,
        ),
    ),
)
```

The authenticated principal is stored in the request context.

Later, a handler can retrieve it using our existing function:

```go
principal, ok := PrincipalFromContext(r.Context())
```

📄 [auth.go — line 14](internal/transport/http/auth.go#L14)

This is how our future notification creation handler can determine who sent the notification.

```go
sourceService := principal.ID
```

The service identity comes from the authenticated request context.

---

## Step 26. Fourth middleware — Validate the request body

📄 [internal/transport/http/limits.go — line 32](internal/transport/http/limits.go#L32)

```go
func validateBody(next http.HandlerFunc) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {

        body, err := io.ReadAll(r.Body)
```

This is where our Go application reads the request body.

Next:

```go
var tooLarge *http.MaxBytesError

if errors.As(err, &tooLarge) {
    fail(w, 413)
    return
}
```

Then:

```go
checkJSON := (
    r.Method == "POST" ||
    r.Method == "PATCH"
) && len(body) > 0
```

We check whether the body contains valid JSON and valid UTF-8.

```go
if err != nil ||
    (checkJSON && (!utf8.Valid(body) || !json.Valid(body))) {

    fail(w, 400)
    return
}
```

We also reject caller-supplied identity fields.

```go
switch strings.ToLower(field) {
case "source_service",
    "caller_id",
    "principal_id",
    "principal_type",
    "user_id":

    fail(w, 400)
    return
}
```

Finally:

```go
r.Body = io.NopCloser(bytes.NewReader(body))
```

### Why are we recreating the body?

Because:

```go
io.ReadAll(r.Body)
```

consumes the request body stream.

If a future handler tries to read it again, it would otherwise encounter the end of the stream.

We recreate the reader so the next handler can access the body.

Then:

```go
next(w, r)
```

---

## Step 27. Fifth middleware — Apply the request deadline

📄 [internal/transport/http/deadline.go — line 11](internal/transport/http/deadline.go#L11)

```go
func Deadline(
    timeout time.Duration,
    next http.HandlerFunc,
) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {

        ctx, cancel := context.WithTimeout(
            r.Context(),
            timeout,
        )

        defer cancel()
```

Our configured timeout is five seconds.

The handler receives a context with a five-second processing budget.

```go
out := &deadlineWriter{
    ResponseWriter: w,
    ctx: ctx,
}

next(out, r.WithContext(ctx))
```

In the future, this context should propagate through our application service and repository into PostgreSQL operations.

For example:

```go
repo.Save(ctx, notification)
```

The database operation can then respect cancellation.

The deadline middleware also prevents an expired handler from committing a new successful HTTP response.

A context timeout is cooperative. The handler and its dependencies must respect cancellation.

---

# PART 8 — Where is the actual notification saved?

## Step 28. Our current final handler

📄 [internal/transport/http/handlers.go — line 10](internal/transport/http/handlers.go#L10)

```go
func text(status int, body string) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {

        w.Header().Set(
            "Content-Type",
            "text/plain; charset=utf-8",
        )

        w.WriteHeader(status)

        io.WriteString(w, body)
    }
}
```

Remember our route registration?

```go
demo(
    "POST",
    "",
    application.Send,
    202,
    "Demo: notification accepted",
)
```

Therefore, the current handler effectively executes:

```go
w.Header().Set(
    "Content-Type",
    "text/plain; charset=utf-8",
)

w.WriteHeader(202)

io.WriteString(w, "Demo: notification accepted")
```

**This is where our current Stage 04 implementation ends.**

We have implemented:

- TCP listeners.
- HTTP routing.
- JWT authentication.
- Mutual TLS.
- Authorization.
- Request validation.
- Request limits.
- Timeout management.
- Response handling.
- Logging.

We haven't implemented durable notification acceptance yet.

### What will change in Stage 05?

📄 [05-acceptance.md](docs/implementation/stages/05-acceptance.md)

We'll replace the demo handler with a notification creation handler.

The planned execution will look like:

```text
CreateHandler()
    ↓
AcceptNotificationService()
    ↓
NotificationRepository()
    ↓
PostgreSQL transaction
    ├── BEGIN
    ├── Reserve idempotency key
    ├── Insert notification
    ├── Insert delivery records
    ├── Insert outbox event
    └── COMMIT
    ↓
Return notification ID
    ↓
HTTP 202 Accepted
```

The future handler will conceptually resemble:

```go
func (h *Handler) Create(
    w http.ResponseWriter,
    r *http.Request,
) {
    principal, ok := PrincipalFromContext(r.Context())
    if !ok {
        fail(w, 401)
        return
    }

    var input CreateNotificationRequest

    if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
        fail(w, 400)
        return
    }

    receipt, err := h.service.Accept(
        r.Context(),
        principal.ID,
        r.Header.Get("Idempotency-Key"),
        input,
    )

    if err != nil {
        // Map the application error to an HTTP response.
        return
    }

    w.Header().Set("Content-Type", "application/json")
    w.WriteHeader(http.StatusAccepted)

    json.NewEncoder(w).Encode(receipt)
}
```

This is illustrative future code.

The transaction must commit successfully, or an existing matching receipt must be confirmed, before returning `202`.

---

# PART 9 — How does the response travel back?

## Step 29. Go writes the HTTP response

Let's return to our existing implementation.

```go
w.WriteHeader(202)

io.WriteString(w, "Demo: notification accepted")
```

You might be wondering what `w` actually is.

```go
w http.ResponseWriter
```

It is an interface supplied by Go's HTTP server and wrapped by our middleware.

The response travels through these wrappers.

```text
text()
    ↓
deadlineWriter.WriteHeader()
    ↓
response.WriteHeader()
    ↓
Go's net/http ResponseWriter
    ↓
TLS connection
    ↓
Envoy
```

### First wrapper

📄 [deadline.go — line 33](internal/transport/http/deadline.go#L33)

```go
func (w *deadlineWriter) WriteHeader(status int) {
    if !w.committed && w.ctx.Err() == nil {
        w.committed = true
        w.ResponseWriter.WriteHeader(status)
    }
}
```

It ensures the deadline has not expired before committing the HTTP status.

### Second wrapper

📄 [middleware.go — line 45](internal/transport/http/middleware.go#L45)

```go
func (w *response) WriteHeader(status int) {
    if w.status == 0 {
        w.status = status
        w.ResponseWriter.WriteHeader(status)
    }
}
```

This captures the status for logging.

The underlying Go HTTP response writer handles encoding and sending the HTTP response.

---

## Step 30. Middleware finishes executing

Remember the deferred functions?

Now the call stack starts returning.

```text
text() finishes
    ↑
Deadline() cancels context
    ↑
validateBody() finishes
    ↑
requirePrincipal() finishes
    ↑
Guard() releases its slot
    ↑
ServeMux finishes
    ↑
Observe() logs the request
```

Our `Observe()` middleware executes its deferred logging code.

📄 [middleware.go — line 66](internal/transport/http/middleware.go#L66)

```go
slog.Info(
    "http request",
    "request_id", id,
    "method", r.Method,
    "route", r.Pattern,
    "status", out.status,
    "duration", time.Since(start),
    "panic", crashed,
)
```

An example log would look like:

```text
INFO http request
request_id=learning-001
method=POST
route="POST /api/v1/notifications"
status=202
duration=1.2ms
panic=false
```

Go's HTTP server finishes the response and flushes any buffered output.

📄 [Go standard library — server.go, line 2168](<C:/Program Files/Go/src/net/http/server.go#L2168>)

```go
w.finishRequest()
```

---

## Step 31. Envoy receives the response

Earlier, Envoy forwarded our request to Go.

Throughout this exchange, Envoy maintained the relationship between the downstream request and the corresponding upstream request.

```text
Downstream connection
Postman ←──────→ Envoy

Upstream connection
Envoy ←────────→ Notification Service
```

Envoy receives Go's response.

```http
HTTP/1.1 202 Accepted
Content-Type: text/plain; charset=utf-8
X-Request-ID: learning-001

Demo: notification accepted
```

### Does Envoy wait for Go?

**Yes.**

Envoy keeps the original HTTP request open while waiting for the upstream response.

However, its event-driven architecture allows the same worker thread to process other connections and requests during that time.

For example:

```text
Request A → Waiting for Go
Request B → Verifying JWT
Request C → Returning 401
Request D → Forwarding to Go
Request E → Receiving 202
```

Each request progresses independently.

Envoy's router and HTTP connection manager handle the response path internally. Responses traverse the HTTP filter chain in reverse order before being sent downstream.

Our Lua scripts currently define request callbacks, so they don't perform additional custom response processing.

---

## Step 32. Envoy returns the response to Postman

Envoy sends the HTTP response over the original client connection.

It also records its access log.

📄 [envoy.yaml.tmpl — line 35](../auth-sidecar/config/envoy.yaml.tmpl#L35)

```yaml
access_log:
- name: envoy.access_loggers.stdout
  typed_config:
    log_format:
      json_format:
        request_id: "%REQ(X-REQUEST-ID)%"
        duration_ms: "%DURATION%"
        status: "%RESPONSE_CODE%"
        flags: "%RESPONSE_FLAGS%"
```

An illustrative log:

```json
{
    "request_id": "learning-001",
    "duration_ms": 4,
    "status": 202,
    "flags": "-"
}
```

Postman receives:

```http
HTTP/1.1 202 Accepted
Content-Type: text/plain; charset=utf-8
X-Request-ID: learning-001

Demo: notification accepted
```

The request-response cycle is complete.

The underlying TCP connections may remain open for reuse by subsequent requests.

---

# PART 10 — Complete file-by-file execution order

Keep this section as your reference while reviewing the source code.

## Auth-sidecar startup

| Order | File | Function / operation |
|---:|---|---|
| 1 | [compose.yaml](compose.yaml#L80) | Start sidecar container |
| 2 | [Dockerfile](../auth-sidecar/Dockerfile) | Execute `pmf serve` |
| 3 | [main.go](../auth-sidecar/cmd/render/main.go#L13) | `main()` |
| 4 | [envoy.go](../auth-sidecar/internal/bootstrap/envoy.go#L14) | `Serve()` |
| 5 | [settings.go](../auth-sidecar/internal/bootstrap/settings.go#L26) | `loadSettings()` |
| 6 | [jwks.go](../auth-sidecar/internal/bootstrap/jwks.go) | `checkKey()` |
| 7 | [routes.go](../auth-sidecar/internal/bootstrap/routes.go#L17) | `compileRoutes()` |
| 8 | [routes.go](../auth-sidecar/internal/bootstrap/routes.go#L55) | `buildRoute()` |
| 9 | [envoy.go](../auth-sidecar/internal/bootstrap/envoy.go#L45) | `renderBootstrap()` |
| 10 | [envoy.go](../auth-sidecar/internal/bootstrap/envoy.go#L39) | `validateEnvoy()` |
| 11 | [exec_linux.go](../auth-sidecar/internal/bootstrap/exec_linux.go#L8) | `launch()` |
| 12 | [envoy.yaml.tmpl](../auth-sidecar/config/envoy.yaml.tmpl#L7) | Envoy listens on 8001 |

## Notification Service startup

| Order | File | Function |
|---:|---|---|
| 1 | [main.go](main.go#L14) | `main()` |
| 2 | [config.go](internal/config/config.go#L42) | `config.Load()` |
| 3 | [application.go](internal/bootstrap/application.go#L13) | `bootstrap.Run()` |
| 4 | [router.go](internal/transport/http/router.go#L20) | `NewRouterWithChecks()` |
| 5 | [server.go](internal/transport/http/server.go#L17) | `Run()` |
| 6 | [tls.go](internal/transport/http/tls.go#L13) | `serverTLS()` |
| 7 | [server.go](internal/transport/http/server.go#L37) | `serve()` |
| 8 | [server.go](internal/transport/http/server.go#L52) | `server.Serve(ln)` |

## Every incoming POST request

| Order | File | Function / operation |
|---:|---|---|
| 1 | [envoy.yaml.tmpl](../auth-sidecar/config/envoy.yaml.tmpl#L11) | TCP listener |
| 2 | [envoy.yaml.tmpl](../auth-sidecar/config/envoy.yaml.tmpl#L14) | HTTP connection manager |
| 3 | [sanitize.lua](../auth-sidecar/filters/sanitize.lua#L11) | `envoy_on_request()` |
| 4 | [envoy.yaml.tmpl](../auth-sidecar/config/envoy.yaml.tmpl#L71) | JWT verification |
| 5 | [identity.lua](../auth-sidecar/filters/identity.lua#L31) | `envoy_on_request()` |
| 6 | [identity.lua](../auth-sidecar/filters/identity.lua#L17) | `identity()` |
| 7 | [envoy.yaml.tmpl](../auth-sidecar/config/envoy.yaml.tmpl#L92) | Router forwards request |
| 8 | [envoy.yaml.tmpl](../auth-sidecar/config/envoy.yaml.tmpl#L108) | Establish or reuse mTLS connection |
| 9 | [middleware.go](internal/transport/http/middleware.go#L59) | `Observe()` handler |
| 10 | [router.go](internal/transport/http/router.go#L50) | Match POST handler |
| 11 | [limits.go](internal/transport/http/limits.go#L14) | `Guard()` handler |
| 12 | [auth.go](internal/transport/http/auth.go#L23) | `requirePrincipal()` handler |
| 13 | [auth.go](internal/transport/http/auth.go#L41) | `verifiedPrincipal()` |
| 14 | [authorization.go](internal/notification/application/authorization.go#L21) | `Principal.Allows()` |
| 15 | [limits.go](internal/transport/http/limits.go#L32) | `validateBody()` handler |
| 16 | [deadline.go](internal/transport/http/deadline.go#L11) | `Deadline()` handler |
| 17 | [handlers.go](internal/transport/http/handlers.go#L10) | `text()` handler |
| 18 | [deadline.go](internal/transport/http/deadline.go#L33) | `deadlineWriter.WriteHeader()` |
| 19 | [middleware.go](internal/transport/http/middleware.go#L45) | `response.WriteHeader()` |
| 20 | [middleware.go](internal/transport/http/middleware.go#L66) | Deferred request logging |
| 21 | [envoy.yaml.tmpl](../auth-sidecar/config/envoy.yaml.tmpl#L35) | Response forwarding and access logging |
| 22 | Postman | Receives `202 Accepted` |

---

# PART 11 — How to debug this yourself

I'd recommend following one request through both containers using a custom request ID.

## 1. Open two terminals

### Terminal 1 — Auth-sidecar logs

```powershell
docker compose logs -f envoy
```

### Terminal 2 — Notification Service logs

```powershell
docker compose logs -f notification-service
```

## 2. Send a request from Postman

Add this header:

```http
X-Request-ID: learning-001
```

Send a request with a valid token.

You should see the same request ID in both containers' request logs.

## 3. Repeat with different scenarios

| Test | Envoy access log | Go request log | Expected response |
|---|---|---|---|
| Missing JWT | Yes | No | 401 |
| Invalid signature | Yes | No | 401 |
| Expired JWT | Yes | No | 401 |
| Valid JWT without send scope | Yes | Yes | 403 |
| Valid JWT from unlisted service | Yes | Yes | 403 |
| Valid JWT with invalid JSON | Yes | Yes | 400 |
| Valid authorized request | Yes | Yes | 202 |

## 4. Set these breakpoints when debugging Go

| Breakpoint | What to inspect |
|---|---|
| [middleware.go:61](internal/transport/http/middleware.go#L61) | Incoming HTTP request |
| [limits.go:16](internal/transport/http/limits.go#L16) | Request capacity |
| [auth.go:25](internal/transport/http/auth.go#L25) | Verified principal |
| [auth.go:45](internal/transport/http/auth.go#L45) | Headers received from Envoy |
| [authorization.go:22](internal/notification/application/authorization.go#L22) | Permissions and scopes |
| [limits.go:34](internal/transport/http/limits.go#L34) | Request body |
| [handlers.go:13](internal/transport/http/handlers.go#L13) | HTTP response |
| [middleware.go:71](internal/transport/http/middleware.go#L71) | Final status and duration |

Our current Docker image uses stripped Go binaries, so attaching a source-level debugger requires a debug build with debugging symbols.

---

# The most important concept to remember

Our entire architecture becomes easier to understand when you separate these five responsibilities.

```text
Docker
    Makes port 8001 reachable.

Envoy
    Listens, parses HTTP, authenticates and forwards.

Lua
    Applies our custom authentication rules.

Go net/http
    Listens on 8101 and dispatches requests to handlers.

Notification Service
    Authorizes callers and executes business logic.
```

And there are three particularly important handoff points in our code.

```go
syscall.Exec(...)
```

**Hands control from our sidecar's Go bootstrap to Envoy.**

```go
server.Serve(ln)
```

**Hands incoming Go server connections to the HTTP standard library.**

```go
next(w, r)
```

**Hands an HTTP request from one middleware to the next handler.**

Once you understand these three handoffs, you'll find it much easier to navigate both repositories and understand where each piece of functionality belongs.
