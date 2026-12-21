# PostgreSQL pool tests

Run `go test -count=1 -v ./internal/postgres/tests` from the project root. [pool_test.go](pool_test.go) uses invalid settings so it needs no running database.

## TestInvalidPool

| Case | Input | Expected result |
| --- | --- | --- |
| Malformed database URL | A URL containing a test password and invalid host, a one-connection maximum and a one-second timeout. | Opening the pool fails. The error omits the password. |
| Inconsistent pool limits | Keep the same configuration and set the minimum to two connections while the maximum is one. | Opening the pool fails. |

See the [PostgreSQL integration cases](../../../tests/integration/postgres/tests.md) for real transactions, pool contention and rollback.
