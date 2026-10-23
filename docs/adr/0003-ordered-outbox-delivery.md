# ADR 0003: Keep event order after a delivery failure

Status: Accepted

## Context

[ADR 0002](0002-event-outbox.md) requires capture order for events of one Time Slot with one application instance.
The relay could deliver a successor after an earlier delivery failure. The next attempt could thus reverse successful delivery order.
[Specification 009](../../specs/009-ordered-outbox-delivery/spec.md) records the finding and requirements.

## Decision

Select only the earliest unresolved event of each Time Slot per poll.
An unresolved event has state `PENDING` or `FAILED`. Do not include blocked events when the batch limit applies.
Keep unrelated Time Slots eligible. Use a forward migration for the unresolved-event index.

Keep a failed event as a blocker until an operator corrects the cause and starts SQL recovery.
Recovery keeps event identity and content. It clears delivery metadata and starts a new attempt cycle.
The procedure displays previous failure details for the operation record. Add no recovery-history table or recovery endpoint.

## Alternatives

Continued delivery after a failure permits reversed order.
A stop of the complete batch prevents delivery for unrelated Time Slots.
A skipped failed event breaks the required order. A new event ID breaks the identity of the original fact.

## Consequences

Each Time Slot has at most one delivery attempt per poll, including successful polls.
The default interval permits approximately two events per second for each Time Slot, before poll execution time.
A failed event can prevent delivery for its Time Slot without a time limit. Operators must use the [recovery procedure](../operations/outbox-recovery.md).
The pending gauge includes blocked events. The failed counter remains a count of failed attempts.
The attempt count describes the current cycle. Delivery is still at least once.
