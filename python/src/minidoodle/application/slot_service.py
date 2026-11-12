"""Use cases for time slots. Every operation resolves the caller's calendar first."""

from __future__ import annotations

from datetime import datetime

from minidoodle.application.ports import CalendarDirectory, Clock, Session, SlotFilter, UnitOfWork
from minidoodle.domain.errors import (
    ForbiddenAccessError,
    InvalidTimeFrameError,
    SlotNotFoundError,
    SlotOverlapError,
)
from minidoodle.domain.ids import CalendarId, SlotId, UserId
from minidoodle.domain.meeting import Participant
from minidoodle.domain.slot import SlotLimits, SlotStatus, TimeSlot
from minidoodle.domain.time_range import TimeRange


def calendar_of(calendars: CalendarDirectory, caller: UserId) -> CalendarId:
    calendar_id = calendars.calendar_for(caller)
    if calendar_id is None:
        # FR-016: an unknown caller is never treated as the owner of a calendar.
        raise ForbiddenAccessError(f"Unknown caller: {caller.value}")
    return calendar_id


class SlotService:
    def __init__(self, uow: UnitOfWork, clock: Clock, limits: SlotLimits) -> None:
        self._uow = uow
        self._clock = clock
        self._limits = limits

    def create_slot(self, caller: UserId, start: datetime, duration_minutes: int) -> TimeSlot:
        with self._uow.session() as session:
            calendar_id = calendar_of(session.calendars, caller)
            now = self._clock.now()
            slot = TimeSlot.create(
                calendar_id=calendar_id,
                time_range=TimeRange(start, duration_minutes),
                now=now,
                limits=self._limits,
            )
            _reject_overlap(session, calendar_id, slot.time_range, exclude=None)
            session.slots.insert(slot)
            session.outbox.append(slot.drain_events())
            return slot

    def get_slot(self, caller: UserId, slot_id: SlotId) -> TimeSlot:
        with self._uow.session() as session:
            calendar_id = calendar_of(session.calendars, caller)
            return _require_slot(session, slot_id, calendar_id)

    def list_slots(
        self,
        caller: UserId,
        *,
        from_: datetime | None,
        to: datetime | None,
        status: SlotStatus | None,
        limit: int,
        offset: int,
    ) -> tuple[list[TimeSlot], int]:
        if from_ is not None and to is not None and to <= from_:
            raise InvalidTimeFrameError("to must be after from")
        with self._uow.session() as session:
            calendar_id = calendar_of(session.calendars, caller)
            query = SlotFilter(calendar_id, from_, to, status, limit, offset)
            return session.slots.search(query), session.slots.count(query)

    def update_slot(
        self,
        caller: UserId,
        slot_id: SlotId,
        *,
        start: datetime | None,
        duration_minutes: int | None,
        status: SlotStatus | None,
    ) -> TimeSlot:
        with self._uow.session() as session:
            calendar_id = calendar_of(session.calendars, caller)
            slot = _require_slot(session, slot_id, calendar_id, for_update=True)
            slot.ensure_editable()
            now = self._clock.now()
            if start is not None or duration_minutes is not None:
                slot.reschedule(
                    start=start,
                    duration_minutes=duration_minutes,
                    now=now,
                    limits=self._limits,
                )
                _reject_overlap(session, calendar_id, slot.time_range, exclude=slot.id)
            if status is not None:
                slot.change_status(status, now)
            session.slots.update(slot)
            session.outbox.append(slot.drain_events())
            return slot

    def delete_slot(self, caller: UserId, slot_id: SlotId) -> None:
        with self._uow.session() as session:
            calendar_id = calendar_of(session.calendars, caller)
            slot = _require_slot(session, slot_id, calendar_id, for_update=True)
            slot.ensure_deletable()
            slot.record_deletion(self._clock.now())
            session.slots.delete(slot.id, calendar_id)
            session.outbox.append(slot.drain_events())

    def book_meeting(
        self,
        caller: UserId,
        slot_id: SlotId,
        *,
        title: str | None,
        description: str | None,
        participants: list[Participant] | None,
    ) -> TimeSlot:
        with self._uow.session() as session:
            calendar_id = calendar_of(session.calendars, caller)
            slot = _require_slot(session, slot_id, calendar_id, for_update=True)
            meeting = slot.book(
                title=title,
                description=description,
                participants=participants,
                now=self._clock.now(),
            )
            session.slots.update(slot)
            session.meetings.insert(meeting)
            session.outbox.append(slot.drain_events())
            return slot

    def get_meeting(self, caller: UserId, slot_id: SlotId) -> TimeSlot:
        with self._uow.session() as session:
            calendar_id = calendar_of(session.calendars, caller)
            slot = _require_slot(session, slot_id, calendar_id)
            slot.require_meeting()
            return slot

    def cancel_meeting(self, caller: UserId, slot_id: SlotId) -> None:
        with self._uow.session() as session:
            calendar_id = calendar_of(session.calendars, caller)
            slot = _require_slot(session, slot_id, calendar_id, for_update=True)
            meeting = slot.cancel_meeting(self._clock.now())
            session.meetings.delete(meeting)
            session.slots.update(slot)
            session.outbox.append(slot.drain_events())


def _require_slot(
    session: Session, slot_id: SlotId, calendar_id: CalendarId, *, for_update: bool = False
) -> TimeSlot:
    slot = session.slots.get(slot_id, calendar_id, for_update=for_update)
    if slot is None:
        raise SlotNotFoundError(f"Slot not found: {slot_id.value}")
    return slot


def _reject_overlap(
    session: Session, calendar_id: CalendarId, time_range: TimeRange, *, exclude: SlotId | None
) -> None:
    # The database exclusion constraint is the final guard (FR-010). This pre-check gives a clear error.
    if session.slots.overlaps(calendar_id, time_range, exclude=exclude):
        raise SlotOverlapError("The slot overlaps another slot in this calendar")
