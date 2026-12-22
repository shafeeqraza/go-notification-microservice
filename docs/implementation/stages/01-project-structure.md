# 01 · Project structure and dependencies

[All stages](../README.md) · [Next](02-postgresql.md)

**Goal** — Set up one Go module whose business rules can be tested without PostgreSQL, RabbitMQ or a network. This first review needs no prior stage.

## Scope and deliverables

Review the existing prototype, agree on package boundaries, select dependencies and define the local development workflow. Preserve `go run .` as the API entry point. Since Stage 04, the API requires mTLS credentials. Use the [Compose setup](../../../README.md#run-locally) to run it with Envoy. Add a package when it first has a responsibility. Later stages own the handlers, migrations and delivery code.

## Proposed file ownership

Paths below describe the target layout. Only startup, module files, development tools and dependency configuration belong to this stage.

```text
main.go                                process entry point and shutdown signals
cmd/checkdeps/main.go                  optional authenticated connectivity probe
cmd/devtoken/main.go                   development-only JWT helper
internal/
  config/config.go                     typed settings
  notification/application/            verified principals and notification policies
  transport/http/                      router, middleware, handlers, API tests
  notification/
    domain/                            notification, delivery, transitions
    application/                       accept, inbox, publish, deliver, recovery
  postgres/                            transactions, queries and leases
  rabbitmq/                            channel lifecycle, publication and consumption
  worker/                              poll and consume loops
  delivery/onesignal/                   push adapter
  delivery/smtp/                        email adapter
migrations/                            versioned notification schema changes
docs/implementation/                   roadmap and stage reviews
go.mod, go.sum                         module identity and dependency checksums
.env.example, .gitignore, compose.yaml  reproducible development environment
```

## Implementation sequence

1. Use `module notification-service` in `go.mod`. Build internal imports from that name, for example `notification-service/internal/config`. Preserve the development entry point.
2. Use the [latest stable Go release](https://go.dev/dl/) including its current patch. Exclude previews. Record the exact selected toolchain in CI and build images for reproducibility. Update development and CI together when a stable release passes the test suite.
3. Put business invariants in the domain. Let application use cases define the smallest interfaces they consume. For example, `AcceptStore` commits an entire acceptance operation. A SQL implementation owns the transaction. HTTP handlers never manage rows.
4. Wire concrete dependencies once at startup. Pass a context and explicit dependencies into each operation. Avoid global mutable connections, a generic CRUD repository and an interface for every struct.
5. Define local-only Compose services and named volumes. Use a single development copy of the shared master database and one broker. Keep generated credentials out of source control. Make the probe read-only and safe to repeat.
6. Define repeatable formatting, build, test, dependency verification and static analysis checks. Keep application startup independent of development token generation.

## Dependency choices

| Responsibility | Proposed choice | Boundary |
| --- | --- | --- |
| Routing and server lifecycle | Go `net/http` | HTTP adapter |
| Local environment loading | `godotenv` | Configuration loader |
| JWT handling | `golang-jwt/jwt/v5` | Development signing and tests. [Stage 04](04-jwt-access.md) uses Envoy for runtime verification. |
| PostgreSQL pools and queries | `pgx/v5` | Storage adapter |
| RabbitMQ protocol | `amqp091-go` | Queue adapter |

## Environment-controlled ports

The following environment names are the proposed configuration contract. Keep today's port numbers as defaults. Implement these settings across `.env.example`, the Go loader and Compose in the configuration stage.

| Environment variable | Local default | What changes |
| --- | --- | --- |
| `HTTP_ADDR` | `:8001` | Go HTTP listener, for example `:8101` |
| `POSTGRES_PORT` | `5433` | PostgreSQL host binding and port used by the local database client |
| `RABBITMQ_PORT` | `5673` | RabbitMQ host binding and port used by the AMQP client |
| `RABBITMQ_MANAGEMENT_PORT` | `15673` | Local management UI host binding |

Keep container ports 5432, 5672 and 15672 fixed. Bind local database and broker ports to loopback. Build local connection URLs from the resolved host ports. Explicit `DATABASE_URL` and `RABBITMQ_URL` overrides take precedence for externally managed services. Reject invalid port numbers and report conflicts without printing credentials.

## Failure and scale checks

A failed connection probe should name the dependency and exit unsuccessfully without printing a connection string. Production will use deployment-provided credentials. The same binary should allow bounded worker concurrency and independent loop startup later.

## Acceptance checks

- [ ] A clean checkout can restore dependencies, build and run unit tests using documented settings. Run `go mod verify`, `go test ./...` and `go vet ./...`.
- [ ] Inspect the import graph. Domain has no infrastructure imports. Application depends on domain and its own interfaces. Adapters depend inward.
- [ ] The dependency probe succeeds with local services and fails safely with invalid credentials. It creates no queues, tables or user data.
- [ ] A second developer can start and stop the local stack without changing another project’s database or broker.
- [ ] Verify all four default ports and repeat with overrides. Confirm client URLs track host mappings unless an explicit URL is supplied.

## Decisions for review

Choose a migration runner during stage 02. Defer a second deployable binary until load measurements justify it.

**Next stage** [02 · PostgreSQL schema and migrations](02-postgresql.md)
