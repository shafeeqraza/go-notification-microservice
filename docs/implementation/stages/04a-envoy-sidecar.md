# 04A · Reusable Envoy authentication sidecar

[All stages](../README.md) · [Notification integration](04-jwt-access.md)

**Status — local implementation delivered with Stage 04.** Build one versioned Linux image. Run a separate instance beside each HTTP service replica. A service team supplies configuration, certificates and its own authorization rules. It never needs to copy a JWT verifier, Envoy template or Lua filter.

```text
                    one image digest
                    /              \
     notification sidecar         OKR sidecar
       aud=notification-service     aud=okr-service
             | mTLS                     | mTLS
     Notification API (Go)        OKR API (any language)
```

## Build and release once

1. Create an independent sibling project `auth-sidecar/` alongside `notification-service/`. Keep its Dockerfile, Envoy bootstrap template, configuration renderer, Lua filters, tests, deployment examples and release notes together. Ship the image as `pmf-auth-sidecar`. Keep notification permissions, database settings and signing utilities in their owning projects.
2. Pin a supported stable Envoy image by digest with the JWT and Lua filters included. Build a non-root image. At startup validate deployment inputs, render typed configuration using a serializer, run `envoy --mode validate -c <rendered-file>` and start Envoy only on success. Do not bake credentials, service names or deployment URLs into the image.
3. Build once in CI, test that exact image with both consumers, then tag the tested artifact with a semantic version and record its digest. Publish through the project's approved registry workflow. Until a registry is available, both local consumers can use the same locally loaded image ID.
4. Pin the digest in each service deployment. Roll out to a test replica, check readiness, auth failures and upstream latency, then upgrade the remaining instances. Keep the previous compatible digest and configuration for rollback. Coordinate breaking header or certificate changes as a major release with consumer compatibility tests.

## Configure each instance

These are runtime inputs to the shared image. Validation must reject missing trust settings, invalid URLs, insecure upstream TLS and unsupported environments.

| Setting | Notification deployment | Example OKR deployment |
| --- | --- | --- |
| Image | `pmf-auth-sidecar:1.1.0` | Same digest |
| Published local port → Envoy | `127.0.0.1:8001 → 8001` | `127.0.0.1:8002 → 8001` |
| `JWT_AUDIENCE` | `notification-service` | `okr-service` |
| `UPSTREAM_URL` | `https://notification-service:8101` | `https://okr-service:8101` |
| Expected client certificate URI at API | `spiffe://pmf.dev/notification-service/envoy` | `spiffe://pmf.dev/okr-service/envoy` |
| Route file | Notification methods and paths | OKR methods and paths |

The Python fixture emulates an OKR API for the integration suite. Both development instances use `APP_ENV=development`, `JWT_ISSUER=pmf-auth-dev`, `JWT_KEY_ID=pmf-auth-dev-01`, `JWT_MAX_LIFETIME=15m`, `JWT_CLOCK_SKEW=30s` and `JWT_MAX_HEADER_BYTES=4096`.

Mount `jwks.json`, `ca.crt`, `client.crt`, `client.key` and `routes.json` read-only under `/etc/pmf/`. Assign distinct client keys and API server certificates per service. Verify the upstream DNS name against its certificate. Restrict the Envoy admin interface to the container. Use HTTPS for all non-loopback client traffic.

The route file declares allowed methods, paths and public exceptions. A small second consumer can supply the following data.

```json
[
  {"method":"GET","path":"/health/live","public":true},
  {"method":"GET","path":"/health/ready","public":true},
  {"method":"GET","path":"/api/v1/objectives","public":false}
]
```

Support exact paths and single-segment `{id}` placeholders. Register HEAD alongside GET. Default each listed route to protected. Permit public exceptions only for exact health routes and the development root greeting. Match using one normalized route decision throughout the filter chain. Return 404 on unknown paths and 405 with `Allow` for unsupported methods. Disallow production demo routes. Sidecar 1.1.0 enables protected routes in production only with an explicit `"production":true` flag. The notification POST is the only business route that opts in.

## Token contract

Use `Authorization: Bearer <JWT>`. Local tooling issues signed fixtures. The future Auth Service authenticates users and service clients and assigns their identity and scopes. A service creating a notification obtains its own access token targeting `notification-service`. A token issued exclusively for the OKR API cannot authorize that call.

| Field | Required behavior |
| --- | --- |
| `alg`, `typ`, `kid` | Require `RS256`, `JWT` and the configured key ID. Use the matching RSA-3072 signing public key in the local JWKS. |
| `iss`, `aud` | Require the exact trusted issuer and membership of this instance's audience. |
| `sub` | Require `user:<id>` or `service:<id>`. Reject unknown prefixes, empty IDs, extra separators, whitespace and control characters. |
| `iat`, `exp` | Require integer Unix seconds and `0 < exp - iat <= 900` by default. Enforce expiry, maximum age and future issuance with 30 seconds of clock tolerance. |
| `nbf`, `jti` | Honor optional earliest-use time with the same tolerance. A token ID never identifies the caller. |
| `scope` | Space-separated permission names. Missing or empty scope grants nothing. Reject malformed values. |

### Request processing

1. **Sanitize input.** Establish a safe `X-Request-ID` using the [Stage 03 rules](03-http-configuration.md). Remove all inbound `X-PMF-*` headers, including duplicates and case variants. Reject ambiguous header aliases. On protected routes require exactly one well-formed, bounded Bearer header. Reject query and cookie credentials as authentication sources.
2. **Verify the signature.** Configure [Envoy JWT authentication](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/jwt_authn/v3/config.proto.html) with explicit header extraction, the trusted local JWKS, issuer, audience, required expiration and clock skew. Restrict the JWK to RS256. Write successfully verified header and payload metadata under distinct names. Never follow token-supplied key locations.
3. **Enforce the contract.** Use a small [Lua HTTP filter](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/lua_filter.html) to check verified metadata against the table, including the exact algorithm, type, key ID and issued lifetime. Envoy's `max_lifetime` checks remaining lifetime, so check `exp - iat` explicitly. Fail closed on missing verified metadata or filter errors. Keep signature verification in Envoy.
4. **Forward once.** Remove the original `Authorization` header and set the trusted headers below. Public requests carry no principal. Preserve method, path, query, body, content type, request ID and `Idempotency-Key`. Use a fixed upstream with [mutual TLS](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/security/ssl). Disable proxy retries and hedging. Bound upstream timeouts within the existing client budget.

## Identity contract

| Internal header | Verified source | Example |
| --- | --- | --- |
| `X-PMF-Principal-Type` | Subject prefix | `service` |
| `X-PMF-Principal-ID` | Stable ID after the prefix | `okr-service` |
| `X-PMF-Scopes` | Granted permissions | `notifications:send` |
| `X-Request-ID` | Validated or generated correlation ID | `request-123` |

Each backend authenticates its assigned Envoy identity before trusting headers. On protected requests reject missing, duplicate or malformed principal type and ID. Treat absent scopes as empty. Check exact scope membership, caller permissions and resource ownership in application code. Never infer identity from query parameters, legacy headers or request bodies. See [RFC 9700 section 4.13](https://www.rfc-editor.org/rfc/rfc9700.html#section-4.13) for the proxy trust boundary.

Return generic JSON errors with `code`, `message` and `request_id`. Invalid authentication returns 401 with a Bearer challenge. Applications return 403 for insufficient permissions. Upstream unavailability returns 503 and timeout returns 504. Log request IDs, bounded failure categories, status and duration. Exclude credentials, claims and request bodies.

## Prove reuse before release

From the Notification Service checkout, build the candidate with `docker build -t pmf-auth-sidecar:1.1.0 ../auth-sidecar` and run `python ../auth-sidecar/tests/run.py`. The suite starts disposable instances using a fresh issuer key and an isolated network per pair. It compares local image IDs and checks that neither application publishes a port. The sidecar release is local only. Registry publication will supply the registry digest.

The Stage 05 suite used sidecar 1.1.0 with image ID `sha256:aee466291626ca60200be8c46e91b93bfd11b3091386c58ef24eb635564bca20` on 2026-12-24.

Historical local Linux image ID for the 1.0.0 candidate on 2026-12-22:

```text
sha256:8babef271d00c90a88aced4ed0c90559d5aca3769fa9c5a6e0630d580f1f48e0
```

- [x] Start the Go notification API and a minimal Python test API on separate private networks. Deploy the same image digest twice using the settings above. The Python fixture needs only mTLS, header parsing and an example scope check.
- [x] Use a shared test issuer. Each audience's token succeeds on its intended endpoint and gets 401 at the other proxy. Verify identical principal extraction and no forwarded bearer credentials. Changing only deployment inputs must suffice.
- [x] Reject unsigned, HS256, wrong-key, wrong-issuer, expired, future, missing-claim and overlong tokens. Include a token issued for an hour with only five minutes remaining. Test clock boundaries and optional `nbf`.
- [x] Reject malformed, duplicate and oversized credentials. Confirm a valid token with forged identity headers yields only the signed identity. Ensure public paths cannot inject a principal and protected paths cannot bypass verification.
- [x] Check that neither private API publishes a host port. From a test container on the private network, try plaintext, missing, expired, untrusted and swapped client certificates. Each must fail before handler execution. A wrong server identity must also fail.
- [x] Verify generic errors, no credential leakage, one upstream attempt per POST, request cancellation, readiness, draining and restoration of development configuration after testing production isolation. Keep the management port inaccessible from clients.

- [ ] After registry publication, exercise rollback to a previously released digest.

## Service-to-service mTLS

**Open follow-up.** Revisit when connecting the first calling service or gateway. Review the results again at [Stage 13](13-release.md#acceptance-checks).

| Connection | Current local setup | Work to track |
| --- | --- | --- |
| Calling service or gateway → notification Envoy | HTTP on `127.0.0.1:8001` with a bearer token on protected routes | Authenticate both workloads and encrypt this connection before sending tokens across hosts. |
| Notification Envoy → Notification API | TLS 1.3 with mutual authentication on private port `8101` | Preserve the API's check for its assigned Envoy identity and replace development certificates. |
| Notification Service → PostgreSQL and RabbitMQ | Local PostgreSQL and AMQP connections without TLS | Track each dependency separately when defining production transport security. |

### Before connecting services

- [ ] Map each allowed caller and destination, including direct calls and calls through a future gateway. Record the expected certificate identity at both ends of each connection.
- [ ] Decide where outbound mTLS runs. Compare a client or outbound Envoy using managed certificates with an Istio deployment if a service mesh becomes useful. Record the choice and who operates it. Istio remains optional.
- [ ] Configure the caller to verify the destination and the receiving proxy to require an approved client identity. Keep the local HTTP listener restricted to development. Prevent direct access to the private API.
- [ ] Define which JWT subjects each authenticated workload may present. For example, a direct OKR caller presents `service:okr-service`. Document which subjects a gateway may forward on behalf of others. Keep audience, scope, sender allowlist and inbox ownership checks.
- [ ] Inventory the remaining internal connections, including future Auth Service calls. Document TLS settings and whether each dependency requires client certificates.

### Before production rollout

- [ ] Issue separate workload certificates from a managed authority. Automate renewal and trust bundle updates. Alert on approaching expiry, failed renewals and rejected handshakes.
- [ ] Extend the two-consumer test to call across services. Prove an approved caller succeeds and that plaintext, missing, expired, untrusted or wrong-identity certificates fail even with a valid JWT. Verify the caller rejects an unexpected server identity.
- [ ] With valid mTLS, verify an invalid JWT still returns 401 and insufficient permissions return 403. Test direct calls and any gateway delegation rules independently.
- [ ] Rehearse certificate and CA rotation under traffic, removal of retired trust and rollback without reopening plaintext access. Link the test results and recovery instructions from the release review.

## Later integration

- **Auth Service** — Switch the issuer to `pmf-auth` and use a configured HTTPS JWKS endpoint. Test cache lifetime, bounded refresh, unknown key IDs, overlapping rotation through expiry plus skew and outages. Fail closed with 503 and alert when infrastructure failure leaves no usable key. Keep issuance and refresh in the Auth Service.
- **Gateway** — Forward an access token for the target audience. Each sidecar verifies independently. Use managed certificates and test renewal before production traffic.
- **Post-quantum evaluation** — Test issuer and Envoy support for [ML-DSA JWT signatures](https://www.rfc-editor.org/rfc/rfc9964.html), including proxy header sizes, performance and interoperability. If needed, evaluate a supported extension or external verifier. Preserve the internal identity contract and test every consumer before retiring an algorithm.
