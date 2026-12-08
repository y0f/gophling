# Architecture

## Layout

```
cmd/
  api/        composition root: load config, wire dependencies, serve
  migrate/    apply migrations as an explicit deploy step
  forge/      generator: forge new, forge add resource
  dev/        pinned tools, checks, and local run commands
internal/
  config/         typed, validated environment configuration
  observability/  slog (trace correlation + redaction), OpenTelemetry, Prometheus
  platform/
    database/   pgx pool and transaction helper
    httpjson/   JSON responses and request-body error mapping
    problem/    RFC 9457 problem+json responses
  server/         http.Server, middleware, router, health, graceful drain
  auth/           JWKS/RSA verification, RBAC, OpenAPI authenticator
  modules/        one package per resource (SQL, store, service, handler)
  outbox/         optional: events committed with the change, relayed with retries
  idempotency/    optional: replay of repeated create requests
  maintenance/    periodic cleanup of tables that grow over time
  gen/            generated code (sqlc + oapi-codegen), committed
  testutil/       isolated Postgres databases, Docker or an external test server
api/openapi.yaml  the API contract, source of truth
migrations/       versioned SQL, embedded into the binaries
tools/            pinned tool modules (tools/go.mod, tools/lint/go.mod)
compose.yaml      local stack: Postgres, migrations, API
deployments/      Dockerfile
```

## Request flow

Client → middleware → OpenAPI validation and authentication → handler →
service authorization and rules → store → PostgreSQL.

A request passes global middleware, then the OpenAPI validator checks it against
`api/openapi.yaml` and runs the bearer authentication function for protected
operations. The handler maps transport types to the service, which enforces
authorization before calling the store.

Writes that emit events persist the event to `outbox_messages` in the same
transaction; a relay publishes them at-least-once and, while batches come back
full, keeps draining within a tick. A message the publisher rejects records the
attempt and error and backs off (up to an hour between tries) without holding
up the rest, so delivery order is not guaranteed and consumers must be
idempotent.

The default `outbox.LogPublisher` logs event metadata and treats delivery as
successful. Replace it in `cmd/api/main.go` with a broker or webhook `Publisher`
when the application needs external delivery. The relay publishes while it
holds the batch's row locks and transaction, so keep `Publish` bounded by a
timeout: a slow broker otherwise holds the transaction open.

The rate limiter keeps its buckets in process memory, so each replica limits
on its own. Enforce a global limit at the load balancer or gateway.

## Boundaries

- The store sits behind an interface, so business logic is unit-tested with a
  fake. Other dependencies use concrete types: the router is an `http.Handler`
  and the logger a `*slog.Logger`.
- `internal/gen` is generated and never edited by hand. CI fails if it drifts
  from `migrations/`, the query files, or `api/openapi.yaml`.
- Each resource is one package (a vertical slice), which keeps the blast radius
  of domain changes small. The generator also updates the shared contract, SQL
  registration, and explicit handler composition in `cmd/api`.
- Resource operations use the same OpenAPI validation path. The composition
  layer delegates each operation to its module's handler; it contains wiring,
  not business rules.

## Observability

Every log line and problem response carries the trace ID of the active span, so
a log backend can link a line to its trace. Metrics are exposed at `/metrics`
for Prometheus. Spans are exported over OTLP/gRPC when
`FORGE_OTEL_OTLP_ENDPOINT` names a collector.

`/metrics`, `/livez`, and `/readyz` are unauthenticated on the public listener,
which is the usual Prometheus and Kubernetes-probe convention; restrict them at
the network layer in production. pprof and expvar are kept off the public
listener entirely, on a separate token-gated admin server.

## Decisions

- [0001 Record architecture decisions](adr/0001-record-architecture-decisions.md)
- [0002 Vertical-slice modules over horizontal layers](adr/0002-vertical-slice-modules.md)
- [0003 Generate type-safe DB and API code](adr/0003-type-safe-codegen.md)
- [0004 Build on net/http and chi, not a framework](adr/0004-stdlib-and-chi-no-framework.md)
