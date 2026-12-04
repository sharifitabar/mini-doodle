# Implementation plan

## Design

Add the start-time condition to the existing booking check in `TimeSlot.book`.
The aggregate then rejects a past slot with the same `MeetingConflictException` as a busy slot.
No new exception, port, or HTTP mapping is necessary.

Keep `JooqEventOutbox.deletePublishedBefore` as one bounded statement of at most 1000 events.
Give the limit a name in that class. In `OutboxRelay.cleanupOnce`, run the statement again while it removes a full batch.
Each call runs in its own transaction, because `cleanupOnce` has no transaction of its own.

Remove the `MaxSlotDuration` annotation and its validator from the web adapter.
`SlotApplicationService.requireDurationWithinLimits` stays the only check of the configured maximum.
Keep `@Min(1)` on the request fields.

Remove `JooqMeetingRepository.existsBySlotId`. Remove its assertion from `MeetingRepositoryIT`.
The same test already makes sure that `findBySlotId` returns no meeting.

Remove `management.endpoint.health.show-details` from `application.yml`. The Spring Boot default is `never`.

## Test interfaces

Use the existing domain test, MockMvc tests, and real PostgreSQL.

- `TimeSlotBookingTest`: a booking at the start time and after the start time gets a conflict.
- `MeetingControllerBookIT`: a booking on a slot that started one hour before gets `409 Conflict`.
- `OutboxCleanupIT`: one cleanup run removes 1001 old published events.
- `SlotDurationConfigIT`: the existing tests make sure that the limit still applies to create and update requests.
- `HealthEndpointIT`: `/actuator/health` shows the status `UP` and no component details.

## Constitution check

The aggregate enforces the booking rule (Principle I). The change adds no dependency, layer, or migration.
The change removes code and keeps the hexagonal boundaries. Coverage floors and complexity ceilings stay unchanged.
The demo authentication stays as the constitution specifies.

## Completion checks

Run `./gradlew spotlessApply`, then `./gradlew build`.
Examine the documentation against `docs/WRITING.md` and the local STE standard.
Request separate approval before a commit or push.
