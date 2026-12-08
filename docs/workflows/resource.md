# Add a resource

```sh
go run ./cmd/forge add resource Note
```

The generator adds `internal/modules/note`, a migration, SQL registration,
OpenAPI operations, service unit tests, an HTTP integration test
(`router_integration_test.go`: 401, 403, 400, CRUD, 404), and composition
wiring, then runs
`go run ./cmd/dev generate`. List, create, get, update, and delete follow the
widget's contract and pagination conventions. Add `-dry-run` to inspect the
planned files before writing them, or `-no-generate` to add several resources
before generating once. Names must be ASCII; `main`, `internal`, and `testdata`
are rejected.

Generated SQL names must fit PostgreSQL's 63-byte limit, including the
`_list_idx` suffix; the generator rejects longer ones. Names are quoted, so
reserved words such as `Reference` work. The generator checks literal table and
index names in existing migrations but does not parse arbitrary SQL, so
generation and integration tests are still required.

Generation in one checkout is locked by `.forge-resource.lock`. If a run was
interrupted, confirm its process has stopped, delete the lock, and restore
half-written files (see `git status`) before retrying.

1. Edit the module's domain and service for its business rules.
2. Update query SQL, migrations, and OpenAPI schemas for the data model.
3. Choose access rules. Reads are public; writes require `notes:write`.
   Issue that scope or grant it to selected roles in `internal/auth/principal.go`.
4. Run `go run ./cmd/dev generate` after SQL or contract edits.
5. Test successful requests, invalid input, and denied access.
6. Run `go run ./cmd/dev check` and `go test -tags integration -count=1 ./...`.
   Integration tests apply migrations to isolated databases.

`docker compose up -d --build` applies new migrations when the stack starts.
For a database started alone with `docker compose up -d postgres`, copy
`.env.example` to `.env` and run `go run ./cmd/dev migrate`.

The logged development token has the `admin` role. For local Note writes, add
`notes:write` to that role's existing grants in `internal/auth/principal.go`
(create the entry if absent), then rebuild the stack or restart
`go run ./cmd/dev run`. Each start generates a new key and token, so copy the
new token from the logs. To try the write before granting it in code, set
`FORGE_AUTH_DEV_SCOPES=notes:write` in `.env` instead. New resources receive no
automatic role grants. See [authorization](authorization.md) for other
policies.

Do not edit `internal/gen`. Module files outside that directory are ordinary
application code. The route must appear in `/openapi.yaml` and work through
the public router before the feature is complete.

For an operation on an existing resource, add its contract path and operation
ID, regenerate, implement the typed handler, and delegate it in
`cmd/api/resources.go`. Keep policy decisions in the service.

`internal/modules/widget` includes a complete persistence and HTTP example.
