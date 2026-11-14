"""Unit of work: one pooled connection and one transaction per use-case call."""

from __future__ import annotations

from collections.abc import Iterator
from contextlib import contextmanager

import psycopg
from psycopg_pool import ConnectionPool

from minidoodle.adapters.outbound.postgres.availability_repository import PostgresAvailabilityRepository
from minidoodle.adapters.outbound.postgres.calendar_directory import PostgresCalendarDirectory
from minidoodle.adapters.outbound.postgres.meeting_repository import PostgresMeetingRepository
from minidoodle.adapters.outbound.postgres.outbox_repository import PostgresOutboxRepository
from minidoodle.adapters.outbound.postgres.slot_repository import PostgresSlotRepository
from minidoodle.application.ports import Session
from minidoodle.domain.errors import SlotContentionError


class PostgresUnitOfWork:
    def __init__(self, pool: ConnectionPool) -> None:
        self._pool = pool

    @contextmanager
    def session(self) -> Iterator[Session]:
        """One transaction. A deadlock or serialization failure becomes a contention error.

        The transaction is rolled back before the error leaves this block. It is not retried here:
        after a deadlock PostgreSQL aborts the transaction, so a retry in it could never succeed.
        """
        try:
            with self._pool.connection() as conn, conn.transaction():
                yield _PostgresSession(
                    slots=PostgresSlotRepository(conn),
                    meetings=PostgresMeetingRepository(conn),
                    availability=PostgresAvailabilityRepository(conn),
                    outbox=PostgresOutboxRepository(conn),
                    calendars=PostgresCalendarDirectory(conn),
                )
        except (psycopg.errors.DeadlockDetected, psycopg.errors.SerializationFailure) as error:
            raise SlotContentionError(
                "Slot write conflicted with a concurrent write; send the request again"
            ) from error


class _PostgresSession:
    def __init__(
        self,
        slots: PostgresSlotRepository,
        meetings: PostgresMeetingRepository,
        availability: PostgresAvailabilityRepository,
        outbox: PostgresOutboxRepository,
        calendars: PostgresCalendarDirectory,
    ) -> None:
        self.outbox = outbox
        self.slots = slots
        self.meetings = meetings
        self.availability = availability
        self.calendars = calendars
