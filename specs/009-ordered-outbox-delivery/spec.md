# Ordered outbox delivery

## Finding

Before this change, the relay read pending events in capture order. After a delivery failure, it continued with other events in the batch.
A later event of the same Time Slot can thus reach the publisher before the earlier event succeeds.
This behavior broke FR-014 in [specification 008](../008-domain-event-outbox/spec.md).
The existing order test uses different Time Slots. The existing failure test makes all delivery attempts fail.
Neither test covers a failure of only the first event of one Time Slot.

## Scope

This change applies to one application instance. It keeps the existing poll interface, publisher port, and event payloads.
It adds no HTTP endpoint, command-line application, or recovery-history table.

## Requirements

- **FR-001**: The relay MUST deliver events of each Time Slot in capture order.
- **FR-002**: An earlier `PENDING` or `FAILED` event MUST prevent delivery of later events of the same Time Slot.
- **FR-003**: Events of other Time Slots MUST stay eligible for delivery.
- **FR-004**: The database query MUST NOT include blocked events when the batch limit applies.
- **FR-005**: Each poll MUST select at most one event per Time Slot, including polls without failures.
- **FR-006**: A `FAILED` event MUST stay a blocker until an operator starts recovery through the documented SQL procedure.
- **FR-007**: Recovery MUST keep the original sequence, event ID, payload, envelope, and creation time.
- **FR-008**: Recovery MUST reset `attempts` to zero and clear failure and publication metadata. Only a `FAILED` row can change.
- **FR-009**: Before recovery, the procedure MUST show the previous failure details for the operator to record.
- **FR-010**: Each recovery MUST start a new cycle of five automatic delivery attempts with the default configuration.
- **FR-011**: The pending gauge MUST include blocked pending events. The failed counter MUST count failed attempts.
- **FR-012**: Recovery MUST NOT decrease the cumulative published or failed counters.
- **FR-013**: A forward migration MUST add an index for unresolved events of each aggregate.

## Acceptance scenarios

1. Event A fails. Event B of the same Time Slot stays pending with zero attempts. Event C of another Time Slot succeeds.
2. Event A reaches `FAILED`. Event B stays blocked across later polls and application restarts.
3. An operator recovers A. A succeeds in the next poll. B can succeed in a subsequent poll.
4. More than one batch of blocked events precedes C. The next poll still selects C.
5. A and B have no delivery failures. Separate polls deliver A and B in that order.

## Accepted limits

One event per Time Slot per poll limits throughput for each Time Slot.
With the default 500 ms interval, the upper limit is approximately two events per second, before poll execution time.
A failed event can prevent delivery for its Time Slot without a time limit. Operators must correct the cause before recovery.
Delivery is still at least once. A publisher can accept an event before the database transaction fails.
The attempt count describes the current recovery cycle. It is not a lifetime failure count.
