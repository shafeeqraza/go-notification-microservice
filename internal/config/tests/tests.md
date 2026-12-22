# Configuration tests

Run `go test -count=1 -v ./internal/config/tests` from the project root. The tests use temporary environment values and a temporary local file. They do not require a database or broker.

## [config_test.go](config_test.go)

### TestHTTPConfiguration

| Case | Input | Expected result |
| --- | --- | --- |
| Defaults | Empty environment mode, listener, request timeout and sender allowlist. | Development is disabled and the default HTTP configuration loads. |
| Empty allowlist | Enable development with no senders. | The application loads with no permitted senders. |
| Environment precedence | Provide two allowed senders. Set `HTTP_ADDR=:8282` in the process. Set `HTTP_ADDR=:8181` and `HTTP_REQUEST_TIMEOUT=2s` in the local file. | Development is enabled. The process supplies port 8282 and the file supplies the two-second timeout. |

Each of the following settings is tested separately. Loading must fail and the test secret must stay out of the error.

| Setting | Rejected value | Reason |
| --- | --- | --- |
| `APP_ENV` | Unknown mode | Only development and production are recognized. |
| `HTTP_ADDR` | `:70000` | Port exceeds 65535. |
| `HTTP_REQUEST_TIMEOUT` | `50s` | Application work exceeds the write budget. |
| `HTTP_READ_TIMEOUT` | Nonnumeric text | Invalid duration. |
| `HTTP_IDLE_TIMEOUT` | `0s` | Timeout must be positive. |
| `HTTP_MAX_BODY_BYTES` | `0` | Body limit must be positive. |
| `HTTP_MAX_IN_FLIGHT` | `-1` | Capacity must be positive. |
| `HTTP_WRITE_TIMEOUT` | `58s` | The header and write budgets together exceed the gateway timeout. |
| `NOTIFICATION_ALLOWED_SENDERS` | An ID with internal whitespace | Allowlisted service IDs must match exactly. |

### TestReadinessConfig

| Input | Expected result |
| --- | --- |
| No database or broker credentials | The server configuration loads with both probe URLs empty. |
| Only a database password and port 5555 | The PostgreSQL probe uses the runtime role on port 5555. The broker URL stays empty. |
| Only a RabbitMQ password and port 5777 | The AMQP probe uses the local broker on port 5777. The database URL stays empty. |
| Both explicit connection URLs | Each probe uses the supplied URL. |

### TestClientPorts

| Input | Expected result |
| --- | --- |
| No explicit URLs or host ports | Runtime and migration URLs use PostgreSQL port 5433. AMQP uses 5673. |
| PostgreSQL port 5455 and AMQP port 5699 | Both database URLs use 5455. AMQP uses 5699. |
| Database password containing `@`, `:`, `/` and `#` | Parsing the generated URL recovers the exact password. Migration uses the separate owner credentials. |
| Set each of `POSTGRES_PORT`, `RABBITMQ_PORT` and `RABBITMQ_MANAGEMENT_PORT` to 65536 in turn | Each invalid port causes an error. |
| Provide explicit runtime database and AMQP URLs | Both supplied URLs take precedence over local construction. |

## [database_test.go](database_test.go)

### TestDatabase

| Input | Expected result |
| --- | --- |
| Separate runtime and migration URLs with no pool overrides | Keep the URLs separate. Default to 0–4 connections and a five-second operation timeout. |
| Minimum 1, maximum 8 and timeout 500 ms | Apply all three overrides. |
| Empty runtime URL and no runtime password | Reject missing runtime credentials. |
| Maximum 0 | Reject a zero-capacity pool. |
| Minimum 9 with maximum 8 | Reject the inconsistent limits. |
| Operation timeout of −1 second | Reject the negative duration. |
| Empty migration URL and no migration password, with runtime credentials available | Reject missing migration credentials. Do not reuse runtime credentials. |
