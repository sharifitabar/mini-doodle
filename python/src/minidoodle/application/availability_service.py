"""Use case: the caller's free, busy and unallocated intervals over a time frame. Read-only."""

from __future__ import annotations

from datetime import datetime

from minidoodle.application.ports import UnitOfWork
from minidoodle.application.slot_service import calendar_of
from minidoodle.domain.availability import Interval, TimeFrame, calculate
from minidoodle.domain.ids import UserId


class AvailabilityService:
    def __init__(self, uow: UnitOfWork) -> None:
        self._uow = uow

    def get_availability(
        self, caller: UserId, start: datetime, end: datetime
    ) -> tuple[TimeFrame, list[Interval]]:
        # The frame is validated before the caller is resolved, as in the Java service.
        frame = TimeFrame(start, end)
        with self._uow.session() as session:
            calendar_id = calendar_of(session.calendars, caller)
            occupancies = session.availability.find_occupancies(calendar_id, frame)
        return frame, calculate(frame, occupancies)
