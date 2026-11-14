"""Availability over a time frame: free, busy and unallocated intervals that cover the frame exactly."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime, timedelta
from enum import StrEnum

from minidoodle.domain.errors import InvalidTimeFrameError
from minidoodle.domain.time_range import TimeRange

MAX_SPAN = timedelta(days=31)


class IntervalKind(StrEnum):
    FREE = "FREE"
    BUSY = "BUSY"
    UNALLOCATED = "UNALLOCATED"


@dataclass(frozen=True, slots=True)
class TimeFrame:
    """The half-open frame `[start, end)`. The end must be after the start, within 31 days."""

    start: datetime
    end: datetime

    def __post_init__(self) -> None:
        if self.start is None or self.end is None:
            raise InvalidTimeFrameError("from and to are required")
        if self.start.tzinfo is None or self.end.tzinfo is None:
            raise InvalidTimeFrameError("from and to must include a timezone offset")
        if self.end <= self.start:
            raise InvalidTimeFrameError("to must be after from")
        if self.end - self.start > MAX_SPAN:
            raise InvalidTimeFrameError(f"frame must not exceed {MAX_SPAN.days} days")


@dataclass(frozen=True, slots=True)
class Occupancy:
    """A slot's time and whether it counts as busy (marked BUSY or holding a meeting)."""

    time_range: TimeRange
    is_busy: bool


@dataclass(frozen=True, slots=True)
class Interval:
    start: datetime
    end: datetime
    kind: IntervalKind


def calculate(frame: TimeFrame, occupancies: list[Occupancy]) -> list[Interval]:
    """Clips occupancies to the frame, merges same-kind blocks that touch, and fills gaps.

    Adjacent intervals always differ in kind. Free time that touches busy time stays separate.
    """
    blocks: list[Interval] = []
    for occupancy in occupancies:
        start = max(occupancy.time_range.start, frame.start)
        end = min(occupancy.time_range.end, frame.end)
        if end > start:
            kind = IntervalKind.BUSY if occupancy.is_busy else IntervalKind.FREE
            blocks.append(Interval(start, end, kind))
    blocks.sort(key=lambda block: (block.start, block.end))

    merged: list[Interval] = []
    for block in blocks:
        last = merged[-1] if merged else None
        if last is not None and last.kind is block.kind and block.start <= last.end:
            merged[-1] = Interval(last.start, max(last.end, block.end), last.kind)
        else:
            merged.append(block)

    intervals: list[Interval] = []
    cursor = frame.start
    for block in merged:
        if block.start > cursor:
            intervals.append(Interval(cursor, block.start, IntervalKind.UNALLOCATED))
        intervals.append(block)
        cursor = block.end
    if cursor < frame.end:
        intervals.append(Interval(cursor, frame.end, IntervalKind.UNALLOCATED))
    return intervals
