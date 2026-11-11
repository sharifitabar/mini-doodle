"""Unit of work: one pooled connection and one transaction per use-case call."""

from __future__ import annotations

from collections.abc import Iterator
from contextlib import contextmanager

from psycopg_pool import ConnectionPool

from minidoodle.adapters.outbound.postgres.calendar_directory import PostgresCalendarDirectory
from minidoodle.adapters.outbound.postgres.slot_repository import PostgresSlotRepository
from minidoodle.application.ports import Session


class PostgresUnitOfWork:
    def __init__(self, pool: ConnectionPool) -> None:
        self._pool = pool

    @contextmanager
    def session(self) -> Iterator[Session]:
        with self._pool.connection() as conn, conn.transaction():
            yield _PostgresSession(
                slots=PostgresSlotRepository(conn),
                calendars=PostgresCalendarDirectory(conn),
            )


class _PostgresSession:
    def __init__(self, slots: PostgresSlotRepository, calendars: PostgresCalendarDirectory) -> None:
        self.slots = slots
        self.calendars = calendars
