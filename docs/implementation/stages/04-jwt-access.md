# 04 · JWT authentication and authorization

[All stages](../README.md) · [Previous](03-http-configuration.md) · [Next](05-acceptance.md)

**Goal** — Allow trusted services to create notifications and users to access only their own inboxes. The prerequisite is the route table and HTTP middleware from stage 03.

## Proposed gateway contract

The gateway does not issue JWTs yet. Use local signed fixtures to test the service until the gateway adds issuance. Never treat an unsigned caller header as a verified principal. Keep protected production routes closed until a trusted authentication mechanism is available.

For future gateway integration, use `Authorization: Bearer <JWT>` and the [registered claim names in RFC 7519](https://www.rfc-editor.org/rfc/rfc7519#section-4.1). The following values and the subject format are proposals for integration.

| Claim | Required by this proposal | Purpose |
| --- | --- | --- |
| `iss` | Yes | Trusted issuer, proposed `pmf-gateway` |
| `aud` | Yes | Intended service, `notification-service` |
| `sub` | Yes | Namespaced original caller, such as `service:okr-service` or `user:u-42` |
| `exp` | Yes | Expiration time in Unix seconds |
| `iat` | Yes | Issuance time in Unix seconds for checking token age |
| `nbf` | Optional | Earliest permitted use in Unix seconds |
| `jti` | Optional | Unique token ID for tracing or revocation |

After signature verification, map the agreed `sub` prefix to a principal kind and pass the stable ID portion to storage. For example, `user:u-42` may read only recipient `u-42`. Authorize service identities against the sender policy. A refreshed JWT can change `jti` while the original service ID and `Idempotency-Key` remain stable.

## Local prototype and rollout

The local prototype currently uses the private `token_use` claim and a plain subject. Keep those fixtures separate from the future gateway profile. Select one validation profile per environment and test the migration before switching issuers.

The demo uses HS256 with a local secret, issuer `pmf-gateway` and audience `notification-service`. For production, propose asymmetric signing. The gateway holds the private key and this service receives approved public keys. Pin the allowed algorithm and issuer per environment. Follow [RFC 8725 on JWT validation](https://www.rfc-editor.org/rfc/rfc8725#section-3).

## Files and responsibilities

- `internal/auth/jwt.go` verifies the signature and required claims. A key resolver loads approved verification keys.
- `internal/transport/http/auth.go` parses the header, enforces route access and passes a verified principal to the use case.
- `internal/notification/application/principal.go` represents caller kind and ID without JWT library types. Business operations enforce permissions even if invoked later through gRPC.
- `cmd/devtoken/main.go` stays local. Production exposes no token issuance route.

## Implementation sequence

1. Configure the trust source, algorithm allowlist, audience, clock tolerance and token lifetime policy. Reject missing or insecure production configuration.
2. Reject missing, duplicate, malformed or oversized authorization headers. Verify signature and claims before using any supplied identity.
3. Map the verified subject to a typed principal. Reject an empty ID and unknown token kind. Ignore untrusted identity headers. Reject caller overrides in request bodies.
4. Require a service principal with send permission for POST. Require a user principal for listing, counting and marking read. Pass the verified user ID into every inbox query and mutation.
5. If using rotating public keys, cache a bounded set from a configured trusted endpoint, rate-limit refreshes and overlap old and new keys through token expiry. Never follow token-supplied key URLs.
6. Keep authentication errors generic and record bounded reason categories. Defer caller rate limiting.

## Errors and scaling

| Condition | Result |
| --- | --- |
| Invalid, expired or unverifiable token | 401 with a Bearer challenge |
| Valid token lacks route permission | 403 |
| Valid user requests another user’s item | Same 404 as an absent item |
| Verification infrastructure unavailable and no usable trusted key exists | Fail closed with 503 and alert |

Keep key caches replica-local with consistent trust settings. Avoid fetching keys on every request.

## Acceptance checks

- [ ] Exercise both caller types against every protected method. Public health routes work without credentials.
- [ ] Reject bad signatures, unexpected algorithms, missing claims, wrong issuer or audience, duplicate headers and tokens outside the time window.
- [ ] Attempts to spoof a subject via query, body or headers cannot change the trusted principal.
- [ ] Simulate rotation, unknown keys and key service downtime. Check that logs contain no tokens or private claims.

## Decisions for review

Review the proposed subject format, production key distribution and allowed senders when gateway JWT support is scheduled. Follow [stage 02](02-postgresql.md) for identity scope. If a tenant is required, verify it before constructing the principal.

**Next stage** [05 · Notification creation and transactional outbox](05-acceptance.md)
