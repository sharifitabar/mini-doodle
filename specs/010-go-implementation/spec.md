# Go implementation

## Purpose

Add a Go service beside the Java service and the Python service.
The three services use the same API contract and the same database schema.
The goal is a fair performance comparison. The same k6 load test runs against each service.

## Scope

The Go service covers the behavior in specifications 001, 002, 003, 008, and 009.
It also covers the contention contract in [ADR 0001](../../docs/adr/0001-slot-insert-contention.md).
This scope is the scope of the Python service, plus metrics that the Grafana dashboards can read.

This change does not include:

- OpenAPI generation or Swagger UI. The contract file in specification 001 stays the only source.
- Changes to the Java service or the Python service.
- HTTP metrics for the Python service.
- The `optimistic-locking` branch. The Go service follows the locking protocol on `main`.
- Authentication other than the `X-User-Id` header.

## Requirements

- **FR-001**: The service MUST serve the nine endpoints under `/api/v1` with the request and response shapes in the specification 001, 002, and 003 contracts.
- **FR-002**: The service MUST use the `X-User-Id` header to identify the caller. It MUST return the same status code and problem body as the Java service for a missing or malformed header.
- **FR-003**: The service MUST return the same status codes and problem bodies as the contracts for each rejected request.
- **FR-004**: Update, delete, book, and cancel operations MUST lock the slot row before they load its meeting. They MUST hold the lock until the transaction ends.
- **FR-005**: A deadlock (SQLSTATE `40P01`) or a serialization failure MUST produce a 503 response with a `Retry-After` header. The value MUST equal the value of the Java service. The service MUST NOT retry the operation.
- **FR-006**: The service MUST write one outbox event in the same transaction as each state change. The relay MUST obey specifications 008 and 009, with the same setting names and default values as the Java service.
- **FR-007**: The service MUST NOT change an existing table or constraint. It MUST apply the Flyway migration files of the Java service without a change to their content.
- **FR-008**: The service MUST publish metrics at `/actuator/prometheus`. The metric names and labels MUST equal the names and labels in the Java output. This rule includes the `http_server_requests_seconds` histogram and the `application` label.
- **FR-009**: The endpoint `/actuator/health` MUST return `{"status":"UP"}` when the database is reachable. Otherwise it MUST return a 503 response.
- **FR-010**: The service MUST read its settings from the environment variable names that the Python service uses. The default port MUST be 8082.
- **FR-011**: When `APP_SEED_DEMO_DATA` is `true`, the service MUST create the demo user and the demo calendar at startup. It MUST NOT create a time slot.
- **FR-012**: The domain package MUST import only the Go standard library and `github.com/google/uuid`. The application package MUST NOT import an adapter package or `pgx`. An architecture test MUST enforce these rules.
- **FR-013**: The container image MUST contain one static binary. It MUST run as a non-root user. The build context MUST be the repository root.
- **FR-014**: The compose file MUST define a `go-app` service on port 8082. The service MUST use the database `minidoodle_go`.
- **FR-015**: A CI job MUST run `gofmt`, `go vet`, `golangci-lint`, and `go test` for changes under `go/`.
- **FR-016**: The existing k6 script MUST run against the Go service without a change. `loadtest/run.sh` and the compose file MUST take the service address (`LOADTEST_HOST_URL` and `K6_BASE_URL`) and the database name (`LOADTEST_DB`) from the environment. The defaults MUST stay the values for the Java service.
- **FR-017**: The final benchmark MUST wait until the outbox milestone is complete. It MUST use the same host, the same database version, and the same k6 profile for all three services.

## Acceptance scenarios

1. A caller creates, reads, updates, and deletes a time slot. Each response equals the response of the Java service.
2. A caller books a meeting on a free slot. A second booking returns the same conflict response as the Java service.
3. Two transactions wait for each other on a slot insert. The database aborts one transaction. The caller receives 503 with `Retry-After`.
4. A time slot change writes one outbox row. A failed change writes no row.
5. The relay delivers the events of one time slot in capture order. A failed event blocks the later events of the same time slot only.
6. A Prometheus scrape of the Go service returns every metric family that the Java service returns for the same operations.
7. The Go copies of the migration files equal the Java files. A changed Java file makes a test fail.
8. The architecture test fails when the domain package imports `pgx`.

## Accepted limits

The histogram bucket boundaries of Micrometer and the Go client can differ. A dashboard panel can show small differences for the same load.
The `detail` text of a request validation problem can differ from the Java text and the Python text.
The status, the type, and the title are equal.
An update request with no field returns `invalid-slot`, as the Java service does. The Python service returns `validation`.
The metric rule (FR-008) covers the `http_server_requests_seconds` families and the `minidoodle_` families, including the `_max` gauges.
The Go service does not publish the JVM, Tomcat, HikariCP, and logging families, or the `http_server_requests_active_seconds` families.
It publishes the Go runtime and process metrics instead.
A counter of the Go service counts after the commit of the transaction. The Java service counts before the commit.
The `start_at` field of an event payload has seconds in the Go service and in the Python service, for example `2039-03-01T09:00:00Z`.
The Java service omits zero seconds, for example `2039-03-01T09:00Z`. All other event fields are equal.
The availability response gives the frame in UTC, as the contract and the Java service do.
The Python service gives the frame in the offset of the request.
The Python service shows only its outbox gauges in the shared dashboards.
Copies of the migration files can drift from the Java files. The drift test (scenario 7) finds the drift.
Delivery stays at least once, as in specification 009.
