# gophling

<!-- forge:scaffold -->
<img src="docs/assets/gophling.png" alt="gophling mascot" width="128" height="128" align="right">

Go REST API starter with a resource generator: PostgreSQL, sqlc, OpenAPI,
OIDC/JWT auth, and one-command checks. Each resource is its own package, so
developers and coding agents can add features one module at a time.

[![CI](https://github.com/y0f/gophling/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/y0f/gophling/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/y0f/gophling?label=Go%20minimum&color=2563eb)](go.mod)
[![Release](https://img.shields.io/github/v/release/y0f/gophling?sort=semver&color=2563eb)](https://github.com/y0f/gophling/releases/latest)
[![License](https://img.shields.io/badge/license-MIT-2563eb.svg)](LICENSE)

## Start a project

You need Go 1.26.11 or newer, Git, and Docker for the local database.

```sh
go run github.com/y0f/gophling/v2/cmd/forge@latest new myapp -module github.com/you/myapp
cd myapp
go run ./cmd/dev bootstrap
```

`forge new` copies the scaffold at the release it was run at, renames the
module and every use of the name gophling, removes scaffold-only files, and
stages the result in a fresh Git repository, ready for the first commit. From a
local checkout of this repository, copy its last commit instead:

```sh
go run ./cmd/forge new ../myapp -module github.com/you/myapp -source . -ref HEAD
```

The optional parts are listed under [Included](#included).
<!-- /forge:scaffold -->

<!-- Describe what this service does in one sentence. -->

## Run and verify

```sh
go run ./cmd/dev check        # generation, format, build, lint, unit tests
docker compose up -d --build  # API and PostgreSQL
docker compose logs api       # shows the development bearer token
docker compose down           # stops the stack and keeps the data
```

The fast check needs no database. The API serves on `http://localhost:8080`,
its reference at `/docs`, and the contract at `/openapi.yaml`. In development
the API logs a bearer token at startup. `docker compose down -v` also deletes
the database volume. Compose reads `COMPOSE_PROJECT_NAME`,
`FORGE_DEV_API_PORT`, `FORGE_DEV_DB_PORT`, `FORGE_OTEL_OTLP_ENDPOINT`,
`FORGE_AUTH_DEV_ROLES`, and `FORGE_AUTH_DEV_SCOPES` from `.env`; inside the
container, `localhost` is the container itself.

To run the API from source, start only the database, then migrate and run:

```sh
cp .env.example .env
docker compose up -d postgres
go run ./cmd/dev migrate
go run ./cmd/dev run
```

Both commands load `.env`; variables already set in the environment win. The
full stack and `dev run` both listen on port 8080, so do not run them at once;
`docker compose stop api` frees the port.

## Add a feature

```sh
go run ./cmd/forge add resource Note
go run ./cmd/dev check
```

The generator adds a module, migration, SQL queries, OpenAPI operations, tests,
and route wiring, then regenerates the bindings. Reads are public; writes
require `notes:write`, which no role has until you grant it. The
[resource guide](docs/workflows/resource.md) has the full workflow.

A coding agent can do the same from a prompt such as:

> Add a Note resource. Keep reads public and require notes:write for writes.
> Test invalid input and denied writes, then run the fast check and integration tests.

Agents read [AGENTS.md](AGENTS.md); [agent setup](docs/agents.md) covers hosted
environments.

## Included

| Area | Implementation |
| --- | --- |
| HTTP | `net/http`, chi, OpenAPI validation, generated interfaces, RFC 9457 errors |
| Data | PostgreSQL, pgx, sqlc, embedded goose migrations |
| Auth | OIDC/JWKS or RSA verification; permissions checked in services |
| Operations | Structured logs, Prometheus metrics on `/metrics` (public on the API port; restrict it at the proxy or network), health probes, graceful drain, OpenTelemetry tracing (exported when `FORGE_OTEL_OTLP_ENDPOINT` is set) |
| Tests | Unit tests and isolated real-PostgreSQL integration tests |
| Supply chain | Pinned tools and Actions, vulnerability checks, non-root image, signed releases |

These parts are optional:

| Part | What it does |
| --- | --- |
| `internal/outbox` | Commits events with the state change and relays them with retries. The default publisher only logs; replace it for real delivery. |
| `internal/idempotency` | Replays a create request sent again with the same `Idempotency-Key`; a changed body gets 409. |
| `internal/server/admin.go` | Token-protected pprof and expvar on a separate port, off by default. |
| `internal/modules/widget` | The reference resource. Remove it once you have your own. |

To remove one:

1. Delete its package or file, its migrations, and its `queries.sql` line in
   `sqlc.yaml` (sqlc fails on a missing file).
2. Drop its migrations from `releasedMigrations` in `cmd/migrate/main_test.go`.
   The widget's migration test starts at version 4, an outbox migration; move
   it to the version before `00005` that remains, or delete it with the widget.
3. For the widget, also remove its operations and schemas from
   `api/openapi.yaml` and its grants from `internal/auth/principal.go`, and
   point `AGENTS.md` and `docs/workflows` at one of your own resources. For
   idempotency, also remove the `Idempotency-Key` text, the
   `Idempotency-Replayed` header and the 409 response from `createWidget` in
   `api/openapi.yaml`, and both headers from the CORS lists in
   `internal/server/middleware.go`. For the admin listener, also remove
   `AdminConfig` from `internal/config`, its `FORGE_ADMIN_*` entries in
   `.env.example`, and its start in `cmd/api/main.go`.
4. Run `go run ./cmd/dev generate`, then fix what no longer compiles or calls
   `/v1/widgets`: `cmd/api/resources.go`, the end-to-end test
   `cmd/api/docker_test.go`, and the tests in `internal/server`.
   `grep -rni` for `widget`, `outbox`, `idempotency` or `admin` finds the rest.

Resources generated afterwards no longer use the outbox or idempotency.

Production mode requires `FORGE_AUTH_ISSUER`, `FORGE_AUTH_AUDIENCE`, and
exactly one of `FORGE_AUTH_JWKS_URL` and `FORGE_AUTH_PUBLIC_KEY_PATH`. The local
Compose stack runs in development mode, which signs tokens with a temporary
key.

## Documentation

- [Architecture and decisions](docs/architecture.md)
- [Add a resource](docs/workflows/resource.md)
- [Schema changes](docs/workflows/schema.md)
- [Authorization](docs/workflows/authorization.md)
- [Testing](docs/workflows/testing.md)
- [Agent setup](docs/agents.md)
- [Contributing](.github/CONTRIBUTING.md)
- [Releases and verification](.github/RELEASING.md)

MIT. See [LICENSE](LICENSE).
