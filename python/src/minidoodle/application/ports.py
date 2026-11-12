"""Ports that adapters implement: persistence, calendar lookup, transactions and time."""

from __future__ import annotations

from contextlib import AbstractContextManager
from dataclasses import dataclass
from datetime import datetime
from typing import Protocol

from minidoodle.domain.availability import Occupancy, TimeFrame
from minidoodle.domain.events import CalendarEvent
from minidoodle.domain.ids import CalendarId, SlotId, UserId
from minidoodle.domain.meeting import Meeting
from minidoodle.domain.slot import SlotStatus, TimeSlot
from minidoodle.domain.time_range import TimeRange


@dataclass(frozen=True, slots=True)
class SlotFilter:
    calendar_id: CalendarId
    from_: datetime | None
    to: datetime | None
    status: SlotStatus | None
    limit: int
    offset: int


class SlotRepository(Protocol):
    def insert(self, slot: TimeSlot) -> None: ...

    def get(
        self, slot_id: SlotId, calendar_id: CalendarId, *, for_update: bool = False
    ) -> TimeSlot | None: ...

    def update(self, slot: TimeSlot) -> None: ...

    def delete(self, slot_id: SlotId, calendar_id: CalendarId) -> bool: ...

    def overlaps(self, calendar_id: CalendarId, time_range: TimeRange, *, exclude: SlotId | None) -> bool: ...

    def search(self, query: SlotFilter) -> list[TimeSlot]: ...

    def count(self, query: SlotFilter) -> int: ...


class MeetingRepository(Protocol):
    def insert(self, meeting: Meeting) -> None: ...

    def delete(self, meeting: Meeting) -> None: ...


class CalendarDirectory(Protocol):
    def calendar_for(self, user_id: UserId) -> CalendarId | None: ...


class AvailabilityRepository(Protocol):
    def find_occupancies(self, calendar_id: CalendarId, frame: TimeFrame) -> list[Occupancy]: ...


class OutboxRepository(Protocol):
    def append(self, events: list[CalendarEvent]) -> None: ...


class Session(Protocol):
    slots: SlotRepository
    meetings: MeetingRepository
    availability: AvailabilityRepository
    outbox: OutboxRepository
    calendars: CalendarDirectory


class UnitOfWork(Protocol):
    def session(self) -> AbstractContextManager[Session]: ...


class Clock(Protocol):
    def now(self) -> datetime: ...
