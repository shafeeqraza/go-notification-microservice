# Development rules

Keep transport and CLI entry points thin. Put decisions in application services or domain policies. Construct dependencies at startup. Define a narrow repository interface in the use case that needs durable data and implement its transactions in the storage adapter.

Use descriptive names, focused functions and explicit errors. Keep credentials out of logs. Preserve documented HTTP, JWT, TLS and CLI contracts. Cover each changed behavior with a named test. Run the unit and integration suites and refresh [the test report](test.md) with observed results. See [architecture](docs/architecture.md).

## Test isolation

Every test, including an individual IDE run, must use fakes or fresh, isolated resources. Never take a database, RabbitMQ endpoint, volume or provider credential from the developer environment or a project .env. Use disposable, per-run networks, generated credentials and verified ownership before migrations, writes or cleanup. Fail closed if Docker or identity checks fail. Never use global pruning. Test-only failure injection must be absent from production builds. Exercise isolation with a decoy before running new infrastructure tests.
