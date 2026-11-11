"""Finds the calendar that belongs to a user."""

from __future__ import annotations

import psycopg

from minidoodle.domain.ids import CalendarId, UserId


class PostgresCalendarDirectory:
    def __init__(self, conn: psycopg.Connection) -> None:
        self._conn = conn

    def calendar_for(self, user_id: UserId) -> CalendarId | None:
        row = self._conn.execute("SELECT id FROM calendars WHERE user_id = %s", (user_id.value,)).fetchone()
        return None if row is None else CalendarId(row[0])
