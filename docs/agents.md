# Coding agent setup

[AGENTS.md](../AGENTS.md) is the single instruction file. Codex, Cursor, and
GitHub Copilot read it directly; `CLAUDE.md` imports it for Claude Code. For
another client, point its repository-instructions setting at `AGENTS.md`.

## Local

```sh
go run ./cmd/dev bootstrap
go run ./cmd/dev check
```

Bootstrap builds the tools pinned in `tools/go.mod` and `tools/lint/go.mod`
into `bin/` with the toolchain pinned there, downloading it if needed.

| Check | Needs |
| --- | --- |
| `go run ./cmd/dev check` | Nothing after bootstrap |
| `go test -tags integration -count=1 ./...` | Docker or `FORGE_TEST_DATABASE_URL` |
| `go test -race ./...` | `CGO_ENABLED=1` and a C compiler |
| `go run ./cmd/dev ci` | Docker, a C compiler, and network for vulnerability data |

The fast check creates temporary Git repositories and starts loopback HTTP
servers, so a sandbox must allow both. When it does not, report the blocked
checks and leave them to CI rather than changing the tests.

## Parallel agents

Run each agent in its own Git worktree. Integration tests create their own
databases, but the Compose stack does not: give each worktree its own
`COMPOSE_PROJECT_NAME`, `FORGE_DEV_API_PORT`, and `FORGE_DEV_DB_PORT` in `.env`
so stacks do not share a volume or a port. For `go run ./cmd/dev run`, also set
`FORGE_HTTP_PORT` and the port in `FORGE_DB_URL`.
[AGENTS.md](../AGENTS.md#parallel-work) says who merges the shared files.

## Hosted environments

Run `go run ./cmd/dev bootstrap` during environment setup; it also downloads
the module dependencies. Cache Go's module and build directories between
sessions.

Without Docker, set `FORGE_TEST_DATABASE_URL` to a dedicated PostgreSQL test
server whose user may create databases; the tests create and drop their own.
Never point it at a database with data you need. Keep the credentials in the
environment's secret settings. With neither available, report integration
tests as not run.
