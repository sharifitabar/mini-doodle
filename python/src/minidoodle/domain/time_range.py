"""A half-open time range defined by a start instant and a duration in minutes."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import UTC, datetime, timedelta

from minidoodle.domain.errors import InvalidSlotError


@dataclass(frozen=True, slots=True)
class TimeRange:
    start: datetime
    duration_minutes: int

    def __post_init__(self) -> None:
        if self.start.tzinfo is None or self.start.utcoffset() is None:
            raise InvalidSlotError("startAt must include a timezone offset")
        # Normalize to UTC so equality and storage are unambiguous (FR-014).
        object.__setattr__(self, "start", self.start.astimezone(UTC))

    @property
    def end(self) -> datetime:
        return self.start + timedelta(minutes=self.duration_minutes)

    def overlaps(self, other: TimeRange) -> bool:
        """Adjacent ranges do not overlap, matching the `[)` bounds of the database constraint."""
        return self.start < other.end and other.start < self.end
