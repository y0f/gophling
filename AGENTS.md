# Repository guide

Go HTTP API backed by PostgreSQL. Resources live in `internal/modules/<name>`;
`cmd/api` wires them together. `internal/modules/widget` is the working
reference for a resource.

## Commands

```sh
go run ./cmd/dev bootstrap  # build the pinned tools into bin/; network on first use
go run ./cmd/dev check      # generation, format, build, lint, unit tests
go run ./cmd/dev generate   # regenerate internal/gen from SQL and OpenAPI
go run ./cmd/dev fmt        # gofumpt and goimports; pass packages to scope
go test -tags integration -count=1 ./...  # needs Docker or FORGE_TEST_DATABASE_URL
go run ./cmd/dev ci         # full local gate; needs Docker and a C compiler
go run ./cmd/dev doctor     # which prerequisites are available
```

Run a focused package test while editing and the fast check before handing
off. The fast check stops at generation or compile errors; otherwise it reports
every lint and test failure. Use integration tests for SQL, migrations,
transactions, and HTTP behavior. Report checks that could not run and why.

## Rules

- Change `api/openapi.yaml`, `migrations/`, and `queries.sql` files, then
  regenerate. Never edit `internal/gen` by hand or run generators off `$PATH`.
- Add a resource with `go run ./cmd/forge add resource <Name>`.
- Authorization belongs in services, before persistence. Being authenticated
  grants no resource permission. Generated reads are public and writes need an
  explicit permission; change that per resource when needed.
- Add a regression test for every behavior change. Never weaken or skip an
  existing check to make a change pass.
- Do not delete the local database volume (`docker compose down -v`) unless
  asked.
- In pull requests, complete the AI-assistance declaration in the template.

## Parallel work

Give each worker its own worktree and its own module. Shared files
(`api/openapi.yaml`, `migrations/`, `cmd/api/resources.go`, `sqlc.yaml`) are
merged by one coordinator, who then runs generate and the checks. Two branches
can pick the same migration number; `generate` reports the clash.

## Guides

| Change | Read |
| --- | --- |
| Resource or endpoint | [docs/workflows/resource.md](docs/workflows/resource.md) |
| Persisted field | [docs/workflows/schema.md](docs/workflows/schema.md) |
| Access rules | [docs/workflows/authorization.md](docs/workflows/authorization.md) |
| Failing check | [docs/workflows/testing.md](docs/workflows/testing.md) |
| Package boundaries | [docs/architecture.md](docs/architecture.md) |
| Hosted agent environment | [docs/agents.md](docs/agents.md) |
