# Tasks

## Milestone 1: skeleton

- [ ] Create `go/go.mod` with the latest stable Go release.
- [ ] Add `go/cmd/minidoodle/main.go`, the configuration reader, and `/actuator/health`.
- [ ] Add the embedded migration copies, the `goose` loader, and `make sync-migrations`.
- [ ] Add the drift test for the migration copies.
- [ ] Add the architecture test for the domain and application packages.
- [ ] Add `go/Dockerfile`, `go/docker/initdb`, and the `go-app` compose service.
- [ ] Add the `go` job to `.github/workflows/ci.yml` and `go/Makefile`.

## Milestone 2: specification 001

- [ ] Port the domain tests, then the time slot aggregate.
- [ ] Add the unit of work, the slot repository, and the contention mapping.
- [ ] Add the slot routes, the caller middleware, and the problem responses.
- [ ] Port the slot contract, concurrency, and contention tests.
- [ ] Add the demo seeder.

## Milestone 3: specification 002

- [ ] Add the meeting, the booking rules, and the meeting routes.
- [ ] Port the meeting concurrency tests.

## Milestone 4: specification 003

- [ ] Add the availability calculation and its route.
- [ ] Port the availability tests.

## Milestone 5: metrics

- [ ] Save the Java metric family list in `go/testdata/java-metric-families.txt`.
- [ ] Add the metrics middleware, the business counters, and the timers.
- [ ] Add the metric family test.
- [ ] Add the Prometheus scrape jobs and the `impl` variable on the dashboards.
- [ ] Do a k6 smoke run against port 8082.

## Milestone 6: specifications 008 and 009

- [ ] Add the outbox repository and the events written in the same transaction.
- [ ] Add the relay with ordered delivery and one event for each time slot in a poll.
- [ ] Add the log publisher, the outbox gauges, and the cleanup job.
- [ ] Port the outbox tests.

## Milestone 7: benchmark

- [ ] Run the same k6 profile against the three services on the same host.
- [ ] Record the results and the limits in the `loadtest` documentation.

## Documentation and completion

- [ ] Add a Go section to `README.md` and `go/README.md`.
- [ ] Run the Go quality gates and the full test suite.
- [ ] Examine the documents against `docs/WRITING.md`.
- [ ] Examine the final diff and report the limits.
