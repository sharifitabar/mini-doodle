"""The time slot aggregate: a free or busy block of time in one calendar."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime
from enum import StrEnum
from uuid import uuid4

from minidoodle.domain.errors import InvalidSlotError
from minidoodle.domain.ids import CalendarId, SlotId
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
        return cls(
            id=SlotId(uuid4()),
            calendar_id=calendar_id,
            time_range=time_range,
            status=SlotStatus.FREE,
            created_at=now,
            updated_at=now,
        )

    def change_status(self, status: SlotStatus, now: datetime) -> None:
        """Setting the current status is a no-op success and leaves `updated_at` unchanged."""
        if status == self.status:
            return
        self.status = status
        self.updated_at = now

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
        self.time_range = new_range
        self.updated_at = now
