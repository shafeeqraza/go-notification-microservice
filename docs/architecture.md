# Notification Service

Startup constructs the readiness service with PostgreSQL and RabbitMQ probes. HTTP handlers translate requests and call application policy for sender authorization. The verified principal carries the caller identity. Stage 05 introduces an acceptance repository with one transaction for receipt, inbox, delivery and outbox writes.

## Follow a request

1. [Bootstrap](../internal/bootstrap/application.go) supplies the database and broker probes.
2. [The router](../internal/transport/http/router.go) selects the method and path. The private listener verifies the peer certificate before serving the request.
3. [HTTP authentication](../internal/transport/http/auth.go) reads the verified principal and calls [application authorization](../internal/notification/application/authorization.go). The application uses plain Go values.
4. The handler writes the result. [Readiness](../internal/health/service.go) runs injected probes under one deadline.

The [create handler](../internal/transport/http/create.go) passes a validated command to [Accept](../internal/notification/application/accept.go). The [PostgreSQL adapter](../internal/postgres/accept.go) reserves or loads a receipt, commits new work and stores only encrypted email destinations. Development inbox reads remain simulated. The application defines the operation, PostgreSQL owns its transaction, and bootstrap supplies the concrete adapter. See [Stage 05](implementation/stages/05-acceptance.md).


## Background jobs

[Publisher](../internal/worker/publisher.go) claims due, unresolved events using short PostgreSQL transactions. The [RabbitMQ adapter](../internal/rabbitmq/jobs.go) sends references only. Routed confirms complete a publication under its lease. A consumer can resolve the event before confirmation is recorded.

[Consumers](../internal/worker/consumer.go) call the [delivery service](../internal/notification/application/deliver.go) with manual acknowledgements. The [store](../internal/postgres/deliveries.go) locks the event and claims one current delivery at a time. Provider calls run outside transactions. An expired attempt is recorded as uncertain on redelivery. Retry creation and the current event change commit together. Acknowledgement follows resolution or deduplicated quarantine. A disconnected worker leaves unfinished work for redelivery. Stage 11 covers missing broker messages and operator replay.
