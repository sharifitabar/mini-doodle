"""Read-only query for the slots that overlap a frame, with whether each holds a meeting."""

from __future__ import annotations

import psycopg

from minidoodle.domain.availability import Occupancy, TimeFrame
from minidoodle.domain.ids import CalendarId
from minidoodle.domain.time_range import TimeRange


class PostgresAvailabilityRepository:
    def __init__(self, conn: psycopg.Connection) -> None:
        self._conn = conn

    def find_occupancies(self, calendar_id: CalendarId, frame: TimeFrame) -> list[Occupancy]:
        # The GiST index on slot_range serves the overlap predicate. Nothing is written.
        rows = self._conn.execute(
            """
            SELECT s.start_at, s.duration_minutes, s.status, (m.id IS NOT NULL) AS holds_meeting
              FROM time_slots s
              LEFT JOIN meetings m ON m.slot_id = s.id
             WHERE s.calendar_id = %s
               AND s.slot_range && tstzrange(%s, %s, '[)')
             ORDER BY s.start_at, s.id
            """,
            (calendar_id.value, frame.start, frame.end),
        ).fetchall()
        return [
            Occupancy(
                time_range=TimeRange(start_at, duration),
                is_busy=status == "BUSY" or holds_meeting,
            )
            for start_at, duration, status, holds_meeting in rows
        ]
