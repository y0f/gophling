# Repository guide

Go REST API on PostgreSQL. Each resource is one package in
`internal/modules/<name>`; `internal/modules/widget` is the reference. `cmd/api`
wires the modules together. `internal/gen` is generated from SQL and OpenAPI
and committed.

## Commands

```sh
go run ./cmd/dev bootstrap                # build the pinned tools into bin/
go test ./internal/modules/<name>/        # focused test while editing
go run ./cmd/dev generate                 # regenerate internal/gen
go run ./cmd/dev check                    # fast check: generation, format, build, lint, unit tests
go test -tags integration -count=1 ./...  # needs Docker or FORGE_TEST_DATABASE_URL
go run ./cmd/dev ci                       # full local gate; Docker, a C compiler, network
go run ./cmd/dev doctor                   # which prerequisites are available
go run ./cmd/dev migrate                  # apply migrations to the .env database
go run ./cmd/dev run                      # run the API from source with .env
go run ./cmd/dev fmt [paths]              # gofumpt and goimports
```

Each package's integration tests start their own Postgres container; on Docker
Desktop with many modules, add `-p=2` or set `FORGE_TEST_DATABASE_URL`.

`check` reformats changed Go files; keep those edits. It stops at generation or
compile errors; otherwise it reports every lint and test failure. Run it before
handing off, and integration tests for SQL, migrations, transactions, and HTTP
behavior. Report checks that could not run and why.

`go run` does not pass SIGTERM on, so a supervisor or background job that stops
`go run ./cmd/dev run` leaves the API on its port. Build dev first,
`go build -o bin/ ./cmd/dev && bin/dev run`, or signal the whole process group.

## Rules

- Edit `api/openapi.yaml`, `migrations/`, and `queries.sql` files (register a
  new `queries.sql` in `sqlc.yaml`), then regenerate. Never edit `internal/gen` by hand or run generators from `$PATH`.
- Add a resource with `go run ./cmd/forge add resource <Name>`; preview it with
  `-dry-run` first.
- Add a field with a new migration; never edit an applied one. An index on an
  existing table needs `CREATE INDEX CONCURRENTLY` under
  `-- +goose NO TRANSACTION`; a test in `cmd/migrate` enforces it.
- Authorization belongs in services, before persistence. Reads are public;
  writes need `<table>:write`, granted by a token scope or in
  `internal/auth/principal.go`. The development token, logged at startup
  (`docker compose logs api` or the `dev run` output), has the `admin` role,
  which gets no automatic grants for new resources. Set
  `FORGE_AUTH_DEV_ROLES` or `FORGE_AUTH_DEV_SCOPES` in `.env` (comma-separated,
  development only) to test a denied write or a scope grant; every start logs a
  new token.
- Every behavior change gets a regression test. Never weaken or skip a check to
  make a change pass.
- Never run `docker compose down -v` unless asked; it deletes the database.
- Commits follow Conventional Commits. In pull requests, complete the
  AI-assistance section of the template.

## Parallel work

Give each worker its own worktree and its own module. One coordinator merges
the shared files (`api/openapi.yaml`, `migrations/`, `sqlc.yaml`,
`cmd/api/resources.go`, `internal/auth/principal.go`), then runs generate and
the checks; generate reports duplicate migration numbers. Integration tests
create their own databases, but Compose stacks do not: give each worktree its
own `COMPOSE_PROJECT_NAME`, `FORGE_DEV_API_PORT`, and `FORGE_DEV_DB_PORT` in
`.env`; for `go run ./cmd/dev run`, also `FORGE_HTTP_PORT` and the port in
`FORGE_DB_URL`. Run `go run ./cmd/dev bootstrap` once per worktree.

## Guides

| Change | Read |
| --- | --- |
| Resource or endpoint | [docs/workflows/resource.md](docs/workflows/resource.md) |
| Persisted field | [docs/workflows/schema.md](docs/workflows/schema.md) |
| Access rules | [docs/workflows/authorization.md](docs/workflows/authorization.md) |
| Failing check | [docs/workflows/testing.md](docs/workflows/testing.md) |
| Package boundaries | [docs/architecture.md](docs/architecture.md) |
| Hosted agent environment | [docs/agents.md](docs/agents.md) |
