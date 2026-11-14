# Implementation plan

## Design

Put the service in `go/` with its own `go.mod`.
The module path is `github.com/sharifitabar/mini-doodle/go`.
Use the latest stable Go release. Pin it in `go.mod` when you start milestone 1.

Use this layout:

- `go/cmd/minidoodle/main.go` starts the service.
- `go/internal/domain` holds the time slot aggregate, the meeting, the time range, the availability calculation, the events, and the errors.
- `go/internal/application` holds the services and the ports.
- `go/internal/adapter/http`, `postgres`, `outbox`, and `observability` hold the adapters.
- `go/internal/config` reads the environment.

Use the standard library `net/http` with the pattern mux.
Write the caller, problem response, and metrics middleware by hand.

Use `pgx` and `pgxpool` with hand-written SQL.
Port the queries of `python/src/minidoodle/adapters/outbound/postgres` and keep the Java lock order.
The application layer calls `UnitOfWork.Do(ctx, func(Tx) error) error`.
The adapter owns `BEGIN` and `COMMIT`.
It maps SQLSTATE `40P01` and serialization failures to a contention error.
It rolls back when the context ends.

## Migrations

See [ADR 0004](../../docs/adr/0004-go-migrations.md).
Embed byte-identical copies of the Java migration files in `go/internal/adapter/postgres/migrations`.
Register each file with `goose` as a Go migration that runs the SQL text.
`goose` stores its history in its own table. It does not use `flyway_schema_history`.
A `make sync-migrations` target copies the files. A test compares the copies with `src/main/resources/db/migration`.

## Metrics

List the metric families from a live scrape of the Java service.
Save the list in `go/testdata/java-metric-families.txt`.
A Go test makes sure that the Go service publishes each family.
Use `prometheus/client_golang`.
Add the `application` label with the same value as the Java service.

## Monitoring wiring

Add a scrape job for `go-app:8082` and a scrape job for `python-app:8081` to `prometheus/prometheus.yml`.
Give each job an `impl` label with the value `java`, `python`, or `go`.
Add an `impl` variable to the Grafana dashboards.

## Test interfaces

Port the Python tests by area: domain, availability, contract, concurrency, contention, migrations, and outbox.
Use `testcontainers-go` with a real PostgreSQL container.
Check the responses against `specs/001-time-slot-management/contracts/openapi.yaml`.
Run `loadtest/tests/responses.py` against port 8082 for the 409 and 503 checks.

## Quality gates

Add the workflow `.github/workflows/go.yml`.
A path filter limits it to changes under `go/`, the Java migration files, and the workflow file.
A separate workflow keeps the Java job in `ci.yml` independent of this filter.
The job runs `gofmt`, `go vet`, `golangci-lint`, and `go test`.
Add `go/Makefile` with the same commands.
Keep `.githooks/pre-push` unchanged.

## Milestones

1. Skeleton, health, migrations, compose service, and the architecture test.
2. Specification 001: time slots.
3. Specification 002: meetings.
4. Specification 003: availability.
5. Metrics and monitoring wiring. Then do a k6 smoke run.
6. Specifications 008 and 009: outbox and ordered delivery.
7. Benchmark of the three services. Record the results in the `loadtest` documentation.

## Constitution check

The change adds no code to the Java or Python modules.
The Go domain has no framework dependency.
The Java migration files stay the only schema source.

## Completion checks

Run the Go quality gates and the full test suite.
Examine each changed document against `docs/WRITING.md` and the local STE standard.
Request separate approval before a commit or push.
