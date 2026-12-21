# Migration command tests

Run `go test -count=1 -v ./cmd/migrate/tests` from the project root. [main_test.go](main_test.go) checks argument parsing and credential errors without connecting to a database.

## TestArguments

| Arguments after the command name | Expected result |
| --- | --- |
| `up` | Accept. The rollback count is zero. |
| `version` | Accept. The rollback count is zero. |
| `down` | Accept a rollback of one migration. |
| `down 2` | Accept a rollback of two migrations. |
| No arguments | Reject the missing operation. |
| `force 1` or `drop` | Reject each unsupported operation. |
| `down 0` or `down -2` | Reject each nonpositive count. |
| `down all` | Reject a nonnumeric count. |
| `up 2` or `version x` | Reject the extra argument for either operation. |
| `down 1 2` | Reject multiple counts. |

## TestCredentialErrors

Set `MIGRATION_DATABASE_URL` to a malformed PostgreSQL URL containing a test password and run `up`. The command must return an error without including the password in its message.

The [PostgreSQL integration cases](../../../tests/integration/postgres/tests.md) cover actual migrations and rollbacks.
