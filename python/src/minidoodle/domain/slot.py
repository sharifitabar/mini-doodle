"""The time slot aggregate: a free or busy block of time in one calendar."""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime
from enum import StrEnum
from uuid import uuid4

from minidoodle.domain.errors import (
    InvalidSlotError,
    MeetingConflictError,
    MeetingNotFoundError,
)
from minidoodle.domain.events import (
    CalendarEvent,
    MeetingBooked,
    MeetingCancelled,
    SlotCreated,
    SlotDeleted,
    SlotUpdated,
)
from minidoodle.domain.ids import CalendarId, SlotId
from minidoodle.domain.meeting import Meeting, Participant
from minidoodle.domain.time_range import TimeRange


class SlotStatus(StrEnum):
    FREE = "FREE"
    BUSY = "BUSY"


@dataclass(frozen=True, slots=True)
class SlotLimits:
    max_duration_minutes: int = 1440


def _validate(time_range: TimeRange, now: datetime, limits: SlotLimits) -> None:
    if time_range.duration_minutes < 1 or time_range.duration_minutes > limits.max_duration_minutes:
        raise InvalidSlotError(f"durationMinutes must be between 1 and {limits.max_duration_minutes}")
    if time_range.start <= now:
        raise InvalidSlotError("startAt must be in the future")


@dataclass(slots=True)
class TimeSlot:
    id: SlotId
    calendar_id: CalendarId
    time_range: TimeRange
    status: SlotStatus
    created_at: datetime
    updated_at: datetime
    meeting: Meeting | None = None
    _events: list[CalendarEvent] = field(default_factory=list, repr=False)
    _changed: list[str] = field(default_factory=list, repr=False)
    _changed_at: datetime | None = field(default=None, repr=False)

    @classmethod
    def create(
        cls,
        *,
        calendar_id: CalendarId,
        time_range: TimeRange,
        now: datetime,
        limits: SlotLimits,
    ) -> TimeSlot:
        _validate(time_range, now, limits)
        slot = cls(
            id=SlotId(uuid4()),
            calendar_id=calendar_id,
            time_range=time_range,
            status=SlotStatus.FREE,
            created_at=now,
            updated_at=now,
        )
        slot._events.append(
            SlotCreated(
                event_id=uuid4(),
                calendar_id=calendar_id.value,
                aggregate_id=slot.id.value,
                occurred_at=now,
                start_at=time_range.start,
                duration_minutes=time_range.duration_minutes,
                status=SlotStatus.FREE.value,
            )
        )
        return slot

    def change_status(self, status: SlotStatus, now: datetime) -> None:
        """Setting the current status is a no-op success and leaves `updated_at` unchanged."""
        if status == self.status:
            return
        self.status = status
        self.updated_at = now
        self._mark_changed("status", now)

    def reschedule(
        self,
        *,
        start: datetime | None,
        duration_minutes: int | None,
        now: datetime,
        limits: SlotLimits,
    ) -> None:
        """Replaces the start and/or duration. Omitted values keep their current value."""
        new_range = TimeRange(
            start if start is not None else self.time_range.start,
            duration_minutes if duration_minutes is not None else self.time_range.duration_minutes,
        )
        _validate(new_range, now, limits)
        if new_range == self.time_range:
            return
        if new_range.start != self.time_range.start:
            self._mark_changed("start_at", now)
        if new_range.duration_minutes != self.time_range.duration_minutes:
            self._mark_changed("duration_minutes", now)
        self.time_range = new_range
        self.updated_at = now

    def book(
        self,
        *,
        title: str | None,
        description: str | None,
        participants: list[Participant] | None,
        now: datetime,
    ) -> Meeting:
        """Books a meeting on a free slot that holds none. The slot becomes BUSY."""
        if self.meeting is not None or self.status is not SlotStatus.FREE:
            raise MeetingConflictError("Slot is not available for booking")
        if self.time_range.start <= now:
            raise InvalidSlotError("A slot that starts in the past cannot be booked")
        meeting = Meeting.create(
            slot_id=self.id,
            title=title,
            description=description,
            participants=participants,
            now=now,
        )
        self.meeting = meeting
        self.status = SlotStatus.BUSY
        self.updated_at = now
        self._events.append(
            MeetingBooked(
                event_id=uuid4(),
                calendar_id=self.calendar_id.value,
                aggregate_id=self.id.value,
                occurred_at=now,
                meeting_id=meeting.id.value,
                title=meeting.title,
                participant_count=len(meeting.participants),
            )
        )
        return meeting

    def require_meeting(self) -> Meeting:
        if self.meeting is None:
            raise MeetingNotFoundError(f"No meeting on slot {self.id.value}")
        return self.meeting

    def cancel_meeting(self, now: datetime) -> Meeting:
        """Removes the meeting and returns the slot to FREE."""
        cancelled = self.require_meeting()
        self.meeting = None
        self.status = SlotStatus.FREE
        self.updated_at = now
        self._events.append(
            MeetingCancelled(
                event_id=uuid4(),
                calendar_id=self.calendar_id.value,
                aggregate_id=self.id.value,
                occurred_at=now,
                meeting_id=cancelled.id.value,
            )
        )
        return cancelled

    def ensure_editable(self) -> None:
        if self.meeting is not None:
            raise MeetingConflictError("Slot has a meeting; cancel it before updating the slot")

    def ensure_deletable(self) -> None:
        if self.meeting is not None:
            raise MeetingConflictError("Slot has a meeting; cancel it before deleting the slot")

    def record_deletion(self, now: datetime) -> None:
        """Records the deletion. The caller removes the row in the same unit of work."""
        self._events.append(
            SlotDeleted(
                event_id=uuid4(),
                calendar_id=self.calendar_id.value,
                aggregate_id=self.id.value,
                occurred_at=now,
                start_at=self.time_range.start,
                duration_minutes=self.time_range.duration_minutes,
                status=self.status.value,
            )
        )

    def drain_events(self) -> list[CalendarEvent]:
        """Returns the events of this change, one SlotUpdated for all changed fields, and clears them."""
        events = list(self._events)
        if self._changed and self._changed_at is not None:
            events.append(
                SlotUpdated(
                    event_id=uuid4(),
                    calendar_id=self.calendar_id.value,
                    aggregate_id=self.id.value,
                    occurred_at=self._changed_at,
                    start_at=self.time_range.start,
                    duration_minutes=self.time_range.duration_minutes,
                    status=self.status.value,
                    changed=tuple(self._changed),
                )
            )
        self._events.clear()
        self._changed.clear()
        self._changed_at = None
        return events

    def _mark_changed(self, field_name: str, at: datetime) -> None:
        if field_name not in self._changed:
            self._changed.append(field_name)
        self._changed_at = at
