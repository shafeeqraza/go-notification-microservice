# Permission tests

Run `go test -count=1 ./internal/notification/application/tests`. Verify exact scope matching, separate user and service roles, denial for empty identities and sender sets, and explicit service grants. No JWTs, containers or network are needed.
