# Run and diagnose checks

```sh
go run ./cmd/dev check
go test -tags integration -count=1 ./...
```

| Failure | Check first |
| --- | --- |
| Missing/wrong tool | `go run ./cmd/dev bootstrap`; never run generators from `$PATH` |
| Generated drift | Fix the SQL/OpenAPI source, then `go run ./cmd/dev generate` |
| Postgres unavailable | `go run ./cmd/dev doctor -integration`; Docker or test database URL |
| Migration failure | Ordering, duplicate versions, and SQL against a fresh database |
| HTTP 401 | Token signature, issuer, audience, expiry |
| HTTP 403 | Service permission and caller roles/scopes |
| New route 404/501 | Contract operation, implementation, composition wiring |
| Race detector unavailable | Install a C compiler; report the check as unrun |

Integration tests use isolated databases. They use Docker unless
`FORGE_TEST_DATABASE_URL` points to a dedicated test account with permission
to create databases. Each package starts its own container: on Docker Desktop
with many modules, add `-p=2` or set `FORGE_TEST_DATABASE_URL`.

Keep a regression test for the observed failure. Do not disable checks or edit
generated code to make a test pass. Investigate blocked I/O and missing cleanup
before extending timeouts.

`go run ./cmd/dev ci` is the full local gate. CI also runs the tests on Linux
with Go 1.27.x and the minimum, 1.26.x. Workflow files define the checks
run on a pull request.
