# Implementation plan

## Design

Keep the application ports and relay transaction. Change the database selection rule in `JooqEventOutbox`.
Select a pending row only if no earlier unresolved row has the same aggregate type and aggregate ID.
Use `NOT EXISTS` before `ORDER BY` and `LIMIT`. Keep the row locks and `SKIP LOCKED`.
Use literal state values so PostgreSQL can match the partial index predicate.
Add migration V5 with an index on aggregate type, aggregate ID, and sequence for `PENDING` and `FAILED` rows.

Provide a SQL recovery procedure and SQL diagnostics. Lock the failed row before the procedure displays its previous failure details.
Reset only delivery metadata. Keep event identity and content unchanged.

## Test interfaces

Use the existing poll interface and publisher port with real PostgreSQL.
Observe deliveries, durable event rows, and the existing metrics.
Cover temporary failure, terminal failure, recovery, batch selection, and successful delivery order.
Run one failing regression before the selection change. Add each subsequent behavior test as a separate implementation step.

## Constitution check

The change keeps one Gradle module and the existing hexagonal boundaries.
The domain has no new framework dependency. Flyway owns the schema change.
The change adds no mocking framework, build hook, or CI path.
Coverage floors and complexity ceilings stay unchanged.

## Completion checks

Run the outbox integration tests. Run `./gradlew spotlessApply`, then `./gradlew check`.
Examine the documentation against `docs/WRITING.md` and the local STE standard.
Request separate approval before a commit or push.
