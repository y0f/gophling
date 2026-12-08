# Contributing

## Getting started

```sh
go run ./cmd/dev bootstrap
go run ./cmd/dev check
```

The generators are built with the Go release pinned by `toolchain` in
`tools/go.mod`, because the generated code embeds the OpenAPI spec compressed
by that release. Bootstrap takes care of it; never run the generators off
`$PATH`.

## Before opening a pull request

With Docker and a C compiler available, run the full local gate:

```sh
go run ./cmd/dev ci
```

It adds the vulnerability scan, race, integration and Docker end-to-end tests,
and the container checks to the fast check. CI also runs the tests with the
minimum Go version. See [testing](../docs/workflows/testing.md) for focused
checks.
<!-- forge:scaffold -->
In this repository it also runs the `forge new` generator test, which projects
created from it do not have.
<!-- /forge:scaffold -->

If you change SQL or the OpenAPI spec, run `go run ./cmd/dev generate` and
commit the output. CI fails when `internal/gen` is out of date.

## AI-assisted contributions

Every pull request answers yes or no to AI assistance in the template, covering
design, code, tests, documentation, and review. If yes, name the tools and,
when known, the models, and say which parts they helped with. Keep the answer
current during review.

You stay responsible for the whole change: review the full diff, check behavior
and security assumptions, and check the origin and license of any incorporated
code. List the commands you actually ran and their results, including checks
that failed or could not run. Leave out prompts, transcripts, and secrets.
Formatters, linters, and code generators do not count as AI assistance.

## Conventions

- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org)
  (`feat:`, `fix:`, `docs:`, ...). Release notes are generated from them.
- Format with `go run ./cmd/dev fmt [paths]`, which runs the formatters the
  linter enforces (gofumpt and goimports).
- Add resources with `go run ./cmd/forge add resource <Name>`, one package per
  resource.
- Handlers implement the generated server interface with `net/http` types.
  Authorization lives in the service layer.
- Add tests for changed behavior: real-PostgreSQL integration tests for
  persistence, unit tests for service rules.

After `pre-commit install`, the fast check runs before each commit that
changes Go, SQL, or YAML files.
