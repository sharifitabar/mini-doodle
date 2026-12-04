# TDD - mini-doodle meeting scheduling service

| Field | Value |
|---|---|
| Tech Lead | Abbas Sharifitabar |
| Team | Abbas Sharifitabar |
| Epic/Ticket | None. The project records issues in GitHub (see `docs/agents/issue-tracker.md`). |
| Status | Draft |
| Created | 2026-12-05 |
| Last Updated | 2026-12-05 |

This technical design document (TDD) records the design of the complete system as it is now.
It refers to the ADRs and specifications for each decision. It does not replace them.

## Context

mini-doodle is a backend service for meeting scheduling.
Each user owns one calendar. A calendar contains time slots.
A user marks a time slot `FREE` or `BUSY` and books a meeting on a free time slot.
A user can also query availability over a time frame.

**Background**: The project started as a backend coding challenge.
Ten specifications (001 to 009, and 011) added the features and quality gates in sequence.
On 2026-12-04, the project removed the Go and Python services. The Java service is the only service.

**Domain**: The system has one bounded context, `calendar`.
The `shared` package contains configuration and web infrastructure for the context.
See `GLOSSARY.md` for the domain terms.

**Stakeholders**:

- API clients that manage time slots and meetings for one user.
- Operators who monitor the service with Prometheus and Grafana.
- Reviewers of the coding challenge.

## Problem Statement & Motivation

### Problems We Solve

- **Double booking**: Two concurrent requests can book or create overlapping time.
  - Impact: A user has two meetings at the same time.
- **Inconsistent aggregate state**: A meeting and its time slot can disagree after a failure.
  - Impact: A slot shows `FREE` while a meeting exists, or the opposite.
- **Lost change notifications**: A synchronous log line can describe an operation that later fails.
  - Impact: Consumers of calendar events see changes that did not occur.
- **Slow availability queries**: A user can have hundreds of time slots.
  - Impact: A naive query reads too many rows and increases latency.

### Why Now?

- The feature set is complete. The roadmap in `README.md` has no open items.
- The project removed two other implementations. One document must now describe the one service.

### Impact of NOT Solving

- **Technical**: New contributors must read ten specifications and four ADRs to understand the system.
- **Users**: A change that breaks an invariant can go unnoticed if its reason is not recorded.

## Scope

### ✅ In Scope

- Time slot management: create, list, read, update, and delete.
- Meeting scheduling: book, read, and cancel one meeting per time slot.
- Availability query over a half-open frame of at most 31 days.
- A transactional outbox for five calendar events, with ordered delivery per time slot.
- Metrics, structured logs, health, and Prometheus and Grafana dashboards.
- Quality gates: coverage floors, ArchUnit rules, Checkstyle, Spotless, and mutation testing on demand.
- A k6 load-test harness outside the standard build.

### ❌ Out of Scope

- Real authentication. The `X-User-Id` header identifies the caller without proof.
- User management through the API. Users come from the demo seed or from direct database inserts.
- Meetings across more than one calendar, or invitations to other users.
- Delivery of calendar events to an external message broker.
- Ordered event delivery across more than one application instance.

### 🔮 Future Considerations

- Real authentication with a token that the service validates.
- An outbox adapter for a message broker.
- Event order across application instances.

## Technical Solution

### Architecture Overview

The `calendar` context uses ports and adapters (hexagonal architecture).
Dependencies point inward. The domain is the innermost layer.
ArchUnit rules enforce this direction. See `docs/ARCHITECTURE.md`.

**Key Components**:

- **Domain**: The `TimeSlot` aggregate and its `Meeting` entity, value types, domain events, and `AvailabilityCalculator`.
  The domain depends only on the JDK.
- **Application**: Nine use cases behind inbound ports.
  Application services resolve the caller's calendar, load the aggregate, call domain methods, and save through outbound ports.
- **Inbound adapters**: Three REST controllers and their DTO mappers.
- **Outbound adapters**: jOOQ persistence, the outbox store and relay, Micrometer metrics, and configuration.
- **Shared**: The caller header resolver, the exception handler, and configuration properties.

**Architecture Diagram**:

```mermaid
graph LR
    C[API client] -->|HTTP + X-User-Id| W[Web adapters]
    W -->|inbound ports| A[Application services]
    A -->|domain methods| D[Domain: TimeSlot aggregate]
    A -->|outbound ports| P[Persistence adapters]
    A -->|outbound ports| M[Metrics adapters]
    A -->|outbound port| O[Outbox store]
    P --> DB[(PostgreSQL)]
    O --> DB
    R[Outbox relay] -->|poll| DB
    R -->|EventPublisher port| L[Log publisher]
    M --> PR[Prometheus endpoint]
```

### Data Flow: Book a Meeting

1. The client sends `POST /api/v1/slots/{slotId}/meeting` with the `X-User-Id` header.
2. The caller resolver parses the header into a user identity. A missing or malformed header gives `400`.
3. The controller calls the book-meeting use case with the caller and the request data.
4. The application service resolves the caller's calendar. An unknown caller gives `403`.
5. The service locks the slot row and loads the complete aggregate.
6. `TimeSlot` books the meeting. A slot that is busy, has a meeting, or has started gives `409`.
7. In one transaction, the service saves the aggregate and writes a `MeetingBooked` event to the outbox.
8. The controller returns the meeting. The relay delivers the event later.

### Ownership Rule

Every use case receives the caller identity as its first argument.
Each application service resolves the caller's calendar before it reads or changes data.
Each query then filters by that calendar.
Thus, a caller cannot read or change a time slot in another calendar.
A slot that exists in another calendar gives `404`, not `403`.

### APIs & Endpoints

All endpoints are under `/api/v1` and require the `X-User-Id` header.

| Endpoint | Method | Description | Success |
|---|---|---|---|
| `/slots` | POST | Create a time slot. It starts `FREE`. | `201` |
| `/slots` | GET | List the caller's time slots, with filters and pages. | `200` |
| `/slots/{slotId}` | GET | Read one time slot. | `200` |
| `/slots/{slotId}` | PATCH | Change status, start time, or duration. | `200` |
| `/slots/{slotId}` | DELETE | Delete a time slot. | `204` |
| `/slots/{slotId}/meeting` | POST | Book a meeting on a free time slot. | `201` |
| `/slots/{slotId}/meeting` | GET | Read the meeting on a time slot. | `200` |
| `/slots/{slotId}/meeting` | DELETE | Cancel the meeting. The slot returns to `FREE`. | `204` |
| `/availability` | GET | Get `FREE`, `BUSY`, and `UNALLOCATED` intervals for a frame. | `200` |

Error responses use the RFC 9457 problem-details format:

| Status | Cause |
|---|---|
| `400` | Validation failure, malformed input, or a missing or malformed caller header. |
| `403` | Unknown caller. |
| `404` | Unknown time slot or meeting in the caller's calendar. |
| `409` | Overlapping slot, slot not available for booking, or change to a slot with a meeting. |
| `503` | Database deadlock (SQLSTATE 40P01). The response has `Retry-After: 1`. |

See `README.md` for request and response examples.

### Database Changes

Flyway applies five migrations at startup. The service owns the schema.

| Table | Purpose | Key constraints |
|---|---|---|
| `users` | Users that own calendars. | Primary key. |
| `calendars` | One calendar per user. | `uq_calendars_user`. |
| `time_slots` | Time slots with a generated `tstzrange` column. | `ex_slot_no_overlap` GiST exclusion, duration from 1 to 1440 minutes, status `FREE` or `BUSY`. |
| `meetings` | One meeting per time slot. | `uq_meetings_slot`. Foreign key with `ON DELETE RESTRICT`. |
| `meeting_participants` | Free-form participants of a meeting. | Cascade delete with the meeting. |
| `outbox_events` | Calendar events that wait for delivery. | Partial indexes for pending and published rows. |

The exclusion constraint makes the database the final authority for the overlap rule.
Application checks alone do not give correctness under concurrency.

### Concurrency Design

- Update, delete, book, and cancel operations lock the slot row before they load the meeting.
  They hold the lock until the transaction ends.
- An insert has no row to lock. The exclusion constraint checks the new range instead.
- Two inserts can wait for each other. The database then aborts one with SQLSTATE 40P01.
  The service returns `503` and does not retry in the same request. See ADR 0001.
- Reads use a repeatable-read transaction for a consistent snapshot of the aggregate.

### Calendar Events

Five flows record one event each: slot creation, slot update, slot deletion, meeting booking, and meeting cancellation.

1. The aggregate creates the event.
2. The application service writes the event to `outbox_events` in the same transaction as the change.
3. A scheduled relay reads eligible pending rows in capture order every 500 ms, at most 50 rows.
4. The relay sends each row through the `EventPublisher` port. The current adapter writes the application log.
5. After 5 failed attempts, a row becomes failed.
6. A cleanup job removes published rows after 7 days, in batches of 1000.

Each poll selects at most one eligible event per time slot.
A pending or failed earlier event blocks its successors for that time slot only.
See ADR 0002, ADR 0003, and `docs/operations/outbox-recovery.md`.

## Risks

| Risk | Impact | Probability | Mitigation |
|---|---|---|---|
| The `X-User-Id` header has no proof of identity. Any client can act as any user. | High | High in a public deployment | Deploy only on a trusted network. Add real authentication before public use. |
| A new use case does not resolve the caller's calendar. The service then serves data without an ownership check. | High | Low | Code review. Add a test that sends an unknown caller to each endpoint (see Open Questions). |
| Two application instances deliver events out of order. | Medium | Medium if the service scales out | Run one instance, or add a per-slot lock or partition before scale-out. |
| A failed outbox event blocks all later events of its time slot. | Medium | Low | The pending gauge and failed counter show the block. Obey the outbox recovery procedure. |
| Insert contention gives `503` responses under load. | Low | Medium under heavy concurrent inserts | Clients retry with `Retry-After`. The k6 harness counts `503` responses separately. |
| Ports pass the `TimeSlot` aggregate to adapters. A change to the aggregate affects many classes. | Low | Medium | ArchUnit rules keep the dependency direction. Keep the aggregate interface small. |

## Implementation Plan

All phases below are complete. The table records the delivery order.

| Phase | Specification | Description | Status |
|---|---|---|---|
| Phase 1 - Core | 001 | Time slot management and the overlap constraint. | Done |
| | 002 | Meeting scheduling on a time slot. | Done |
| | 003 | Availability query. | Done |
| Phase 2 - Operations | 004 | Metrics and Grafana dashboards. | Done |
| Phase 3 - Quality | 005 | Checkstyle and Spotless. | Done |
| | 006 | Coverage floors, ArchUnit rules, complexity ceilings, and PIT. | Done |
| | 007 | k6 load-test harness. | Done |
| Phase 4 - Events | 008 | Transactional outbox. | Done |
| | 009 | Ordered outbox delivery. | Done |
| Phase 5 - Audit | 011 | Audit fixes: started-slot booking, outbox cleanup in batches, health details. | Done |

Specification 010 added the Go service. The project removed it on 2026-12-04.

## Security Considerations

### Authentication & Authorization

- **Authentication**: None. The `X-User-Id` header carries a UUID. The service does not validate a token.
- **Authorization**: Each user can access only the data in the user's own calendar.
  The application layer enforces this rule through the calendar of the caller.
- The health endpoint does not show component details.

### Data Protection

- Participants contain names and email addresses. These are personal data.
- Event payloads contain the participant count. They do not contain participant names or email addresses.
- The service does not encrypt data at rest. The database deployment must supply this protection.
- Database credentials come from environment variables. The defaults are for local use only.

### Input Validation

- Bean validation applies to all request bodies.
- Unknown JSON properties cause `400`.
- jOOQ uses bound parameters for all queries.
- The database enforces duration limits and the status values.

## Testing Strategy

| Test Type | Scope | Target | Approach |
|---|---|---|---|
| Unit | Domain aggregate and value types | Domain rules | JUnit 5 and AssertJ |
| Integration | Controllers, repositories, outbox | Each endpoint and each error status | MockMvc and Testcontainers with PostgreSQL |
| Concurrency | Booking and insert contention | No double booking, `503` on deadlock | Parallel transactions against PostgreSQL |
| Architecture | Package dependencies | Ten ArchUnit rules | Each rule also has a fixture that the rule must reject |
| Coverage | Production classes | 0.95 floor for line, branch, method, and complexity | JaCoCo verification in `./gradlew build` |
| Mutation | Domain package | No threshold | PIT, on demand |
| Load | 1000 simulated users | Availability p95 < 300 ms, error rate < 1% | k6, outside the standard build |

The pre-push hook and CI run `./gradlew build`. The build includes all gates except PIT and k6.

## Monitoring & Observability

### Metrics

| Metric | Type | Meaning |
|---|---|---|
| `minidoodle.slots.created`, `.updated`, `.deleted` | Counter | Successful slot changes |
| `minidoodle.slots.create`, `.list` | Timer | Slot operation latency |
| `minidoodle.meetings.booked`, `.viewed`, `.cancelled` | Counter | Meeting operations |
| `minidoodle.meetings.book`, `.get`, `.cancel` | Timer | Meeting operation latency |
| `minidoodle.availability.queries` / `.query` | Counter / Timer | Availability queries |
| `minidoodle_outbox_pending` | Gauge | Events that wait for delivery, blocked events included |
| `minidoodle_outbox_failed_total` | Counter | Failed delivery attempts |
| `minidoodle_outbox_published_total` | Counter | Delivered events |
| `http.server.requests` | Histogram | Request latency and status per URI |

The service records success counters before the transaction commits.
These counters are not an audit of committed changes.

### Logs and Dashboards

- All operations write structured logs in `event=... key=value` format.
- Grafana has two provisioned dashboards: golden signals with SLI and SLO panels, and the load test.
- Prometheus scrapes the service and a PostgreSQL exporter.

### Alerts

The project defines no alert rules. The dashboards show the signals. See Open Questions.

## Rollback Plan

- **Deployment**: Docker Compose builds one image of the service. Deploy the previous image to roll back.
- **Database**: Flyway migrations go forward only.
  A rollback of a migration needs a new forward migration.
  Make each migration compatible with the previous service version before you deploy it.
- **Outbox**: Failed rows stay in `outbox_events`. The recovery procedure tells how to release them.
- **Triggers**: A rise in `5xx` responses, a pending gauge that increases without limit, or a failed health check.

## Alternatives Considered

| Option | Why not chosen |
|---|---|
| Overlap check in the application only | Two concurrent inserts can both pass the check. The exclusion constraint closes this gap. |
| Retry the insert in the service after a deadlock | The client already has a retry path. A server retry hides contention. See ADR 0001. |
| Publish events synchronously in the request | An event can describe a change that later rolls back. See ADR 0002. |
| A separate meeting repository port | The meeting is part of the `TimeSlot` aggregate. One port saves the complete aggregate. |
| JPA and Hibernate | jOOQ gives direct control of range types, locks, and the exclusion constraint. |

## Open Questions

| # | Question | Context | Status |
|---|---|---|---|
| 1 | Add an integration test that sends an unknown caller to every endpoint? | The ownership rule depends on each service calling the calendar resolver. No rule enforces it. | Open |
| 2 | Add Prometheus alert rules? | The dashboards show the signals, but no alert fires. | Open |
| 3 | Which authentication method replaces `X-User-Id`? | Required before a public deployment. | Open |
| 4 | Must the metrics port take fields instead of the `TimeSlot` aggregate? | This removes a dependency of the metrics adapter on the domain model. | Open |

## References

- `docs/ARCHITECTURE.md`: architecture decisions.
- `docs/adr/`: ADR 0001 to ADR 0004.
- `docs/operations/outbox-recovery.md`: outbox recovery procedure.
- `specs/`: feature specifications, plans, and tasks.
- `GLOSSARY.md`: domain terms.
