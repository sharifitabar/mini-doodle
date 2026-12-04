# Audit fixes for the Java service

## Findings

An audit of the Java service on 2026-12-04 found these problems:

1. The service books a meeting on a Time Slot that started before the booking.
   [Specification 002](../002-meeting-scheduling/spec.md) does not permit this booking.
   `TimeSlot.book` makes a check of the status and the meeting. It does not compare the start time with the current time.
2. The outbox cleanup removes at most 1000 published events in each run. The cleanup runs once each hour.
   Thus, it removes at most 24,000 events each day.
   At the load-test rate, the service writes approximately 86,000 events each day.
   After the retention time, approximately 62,000 old events stay in the table each day.
3. The service applies the configured maximum slot duration in two locations.
   The web adapter and `SlotApplicationService` read the same setting. The two checks must change together.
4. `JooqMeetingRepository.existsBySlotId` has no production caller. Only one test uses it.
5. `/actuator/health` shows the database type and the disk space. An `X-User-Id` header is not necessary for this endpoint.

## Scope

This change applies to the Java service. It keeps the HTTP endpoints, the request bodies, the event payloads, and the database schema.
It does not change the demo authentication. The constitution specifies the `X-User-Id` header as the demo method.

## Requirements

- **FR-001**: The service MUST reject a booking if the start time of the Time Slot is not after the current time.
  The response MUST be `409 Conflict` with the `meeting-conflict` problem type.
- **FR-002**: The rejection MUST apply also to a Time Slot that started but did not end.
- **FR-003**: One cleanup run MUST remove all published events that are older than the retention time.
- **FR-004**: Each delete statement of the cleanup MUST remove at most 1000 events. Each statement MUST run in its own database transaction.
- **FR-005**: The cleanup MUST keep pending events, failed events, and published events that are not older than the retention time.
- **FR-006**: The service MUST apply the configured maximum slot duration in the application layer only.
  A create or update request above the limit MUST get `400 Bad Request`.
- **FR-007**: `/actuator/health` MUST show only the overall status. It MUST NOT show the details of its components.

## Acceptance scenarios

1. A free Time Slot starts one hour before the request. A booking request gets `409 Conflict`. The slot stays free and has no meeting.
2. A free Time Slot starts at the current time. A booking request gets `409 Conflict`.
3. A free Time Slot starts in the future. A booking request gets `201 Created`, as before.
4. The outbox contains 1001 published events that are older than the retention time. One cleanup run removes all 1001 events.
5. The configured maximum is 60 minutes. A create or update request for 61 minutes gets `400 Bad Request`. The service accepts a request for 60 minutes.
6. A request to `/actuator/health` gets the overall status and no component details.

## Accepted limits

A request above the configured maximum duration now gets the `invalid-slot` problem type.
Before this change, it got the `validation` problem type. The HTTP status stays `400 Bad Request`.
An update request above the maximum on a Time Slot with a meeting now gets `409 Conflict`.
The service examines the meeting before the duration.

One cleanup run can take longer than before when many old events exist.
Each delete statement still holds its locks for a short time only.

The health status is still public. The endpoint does not show its details.
