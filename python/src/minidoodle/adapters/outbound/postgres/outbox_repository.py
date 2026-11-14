"""Writes event records into `outbox_events`, in the caller's transaction."""

from __future__ import annotations

import psycopg
from psycopg.types.json import Jsonb

from minidoodle.domain.events import CalendarEvent


class PostgresOutboxRepository:
    def __init__(self, conn: psycopg.Connection) -> None:
        self._conn = conn

    def append(self, events: list[CalendarEvent]) -> None:
        for event in events:
            self._conn.execute(
                """
                INSERT INTO outbox_events
                    (event_id, event_type, schema_version, aggregate_type, aggregate_id,
                     calendar_id, occurred_at, payload)
                VALUES (%s, %s, %s, %s, %s, %s, %s, %s)
                """,
                (
                    event.event_id,
                    event.type,
                    1,
                    "slot",
                    event.aggregate_id,
                    event.calendar_id,
                    event.occurred_at,
                    Jsonb(event.payload()),
                ),
            )
