# Add a persisted field

1. Add a new migration, `migrations/<next 5-digit number>_<change>.sql`, with
   `-- +goose Up` and `-- +goose Down` sections. Keep applied migrations
   unchanged. Define the default or backfill for existing rows before making
   the field required.
2. Update the resource's query SQL, its domain `Input` and `Validate` (mirror
   the schema bounds), and its store mapping.
3. Update the OpenAPI input/output schemas, including bounds and optionality.
4. Run `go run ./cmd/dev generate`, then map the generated types in the
   handler. Apply omitted-value defaults there; validation does not inject them
   into requests.
5. Test create, read, update, invalid values, explicit null, omitted defaults,
   and migration of existing rows.
6. Run `go run ./cmd/dev check` and `go test -tags integration -count=1 ./...`.

An index on an existing table must not lock it: build it with
`CREATE INDEX CONCURRENTLY` (and drop one with `DROP INDEX CONCURRENTLY`) in a
migration marked `-- +goose NO TRANSACTION`. A test in `cmd/migrate` fails
otherwise. `migrations/00005_widgets_list_index.sql` is an example.

Migrations use increasing numeric versions. Renumber an unapplied migration
if parallel branches chose the same version; `go run ./cmd/dev generate`
reports the clash. Review rollback behavior before deployment, especially when
it removes data.

A passing build does not prove persistence: write the field and read it back
from the real test database. To test a migration against existing rows, stop
before it, insert rows, then apply the rest. The test file needs
`//go:build integration`, and the version is the one just before your
migration: 6 when you add `00007` to a fresh project.

```go
pool, migrateRest := testutil.NewDBAtVersion(t, 6) // stops before 00007
// insert rows the old schema allows
migrateRest(t)
// assert the rows survived with the expected values
```

`internal/modules/widget/migration_integration_test.go` is an example.
