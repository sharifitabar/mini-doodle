"""Delivers pending event records to the publisher, in a background task.

One poll is one transaction. It selects the eligible rows with `SKIP LOCKED`, delivers each,
and marks it published or counts a failed attempt. An event is eligible only when no earlier event
of its aggregate is still pending or failed, so each Time Slot keeps its capture order (FR-014,
specification 009).
"""

from __future__ import annotations

import asyncio
import logging
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
from typing import Any, Protocol
from uuid import UUID

import psycopg
from psycopg_pool import ConnectionPool

from minidoodle.adapters.outbound.observability.outbox_metrics import OutboxMetrics

LOGGER_NAME = "com.minidoodle.outbox"
log = logging.getLogger(LOGGER_NAME)

_ELIGIBLE = """
SELECT e.id, e.event_id, e.event_type, e.schema_version, e.aggregate_type, e.aggregate_id,
       e.calendar_id, e.occurred_at, e.payload, e.attempts
  FROM outbox_events e
 WHERE e.state = 'PENDING'
   AND NOT EXISTS (
         SELECT 1 FROM outbox_events earlier
          WHERE earlier.aggregate_type = e.aggregate_type
            AND earlier.aggregate_id = e.aggregate_id
            AND earlier.id < e.id
            AND earlier.state IN ('PENDING', 'FAILED'))
 ORDER BY e.id
 LIMIT %s
   FOR UPDATE SKIP LOCKED
"""


@dataclass(frozen=True, slots=True)
class OutboxMessage:
    row_id: int
    event_id: UUID
    event_type: str
    schema_version: int
    aggregate_type: str
    aggregate_id: UUID
    calendar_id: UUID | None
    occurred_at: datetime
    payload: dict[str, Any]
    attempts: int


class EventPublisher(Protocol):
    def publish(self, message: OutboxMessage) -> None: ...


class OutboxRelay:
    def __init__(
        self,
        pool: ConnectionPool,
        publisher: EventPublisher,
        metrics: OutboxMetrics,
        *,
        batch_size: int,
        max_attempts: int,
        retention: timedelta,
    ) -> None:
        self._pool = pool
        self._publisher = publisher
        self._metrics = metrics
        self._batch_size = batch_size
        self._max_attempts = max_attempts
        self._retention = retention

    def poll_once(self) -> int:
        """Runs one delivery cycle and returns the number of rows it read."""
        with self._pool.connection() as conn, conn.transaction():
            rows = conn.execute(_ELIGIBLE, (self._batch_size,)).fetchall()
            for row in rows:
                self._deliver(conn, _message(row))
        self._metrics.set_pending(self._pending_count())
        return len(rows)

    def cleanup_once(self) -> int:
        """Removes published rows older than the retention interval. Failed rows stay."""
        threshold = datetime.now(UTC) - self._retention
        with self._pool.connection() as conn, conn.transaction():
            removed = conn.execute(
                """
                DELETE FROM outbox_events
                 WHERE id IN (
                       SELECT id FROM outbox_events
                        WHERE state = 'PUBLISHED' AND published_at < %s
                        ORDER BY id LIMIT 1000)
                """,
                (threshold,),
            ).rowcount
        if removed:
            log.debug("event=outbox.cleanup removed=%d", removed)
        return removed

    async def run_polling(self, interval: float) -> None:
        while True:
            try:
                await asyncio.to_thread(self.poll_once)
            except (psycopg.Error, OSError):
                log.exception("event=outbox.poll_failed")
            await asyncio.sleep(interval)

    async def run_cleanup(self, interval: float) -> None:
        while True:
            await asyncio.sleep(interval)
            try:
                await asyncio.to_thread(self.cleanup_once)
            except (psycopg.Error, OSError):
                log.exception("event=outbox.cleanup_failed")

    def _deliver(self, conn: psycopg.Connection, message: OutboxMessage) -> None:
        try:
            self._publisher.publish(message)
        except Exception as error:
            conn.execute(
                """
                UPDATE outbox_events
                   SET attempts = attempts + 1,
                       last_error = %s,
                       state = CASE WHEN attempts + 1 >= %s THEN 'FAILED' ELSE 'PENDING' END,
                       failed_at = CASE WHEN attempts + 1 >= %s THEN now() ELSE failed_at END
                 WHERE id = %s
                """,
                (str(error), self._max_attempts, self._max_attempts, message.row_id),
            )
            self._metrics.failed()
            log.warning(
                "event=outbox.delivery_failed event_id=%s attempt=%d error=%s",
                message.event_id,
                message.attempts + 1,
                error,
            )
            return
        conn.execute(
            """
            UPDATE outbox_events SET state = 'PUBLISHED', published_at = now()
             WHERE id = %s AND state = 'PENDING'
            """,
            (message.row_id,),
        )
        self._metrics.published()

    def _pending_count(self) -> int:
        with self._pool.connection() as conn:
            row = conn.execute("SELECT count(*) FROM outbox_events WHERE state = 'PENDING'").fetchone()
        return int(row[0])


def _message(row: tuple) -> OutboxMessage:
    (
        row_id,
        event_id,
        event_type,
        schema_version,
        aggregate_type,
        aggregate_id,
        calendar_id,
        occurred_at,
        payload,
        attempts,
    ) = row
    return OutboxMessage(
        row_id=row_id,
        event_id=event_id,
        event_type=event_type,
        schema_version=schema_version,
        aggregate_type=aggregate_type,
        aggregate_id=aggregate_id,
        calendar_id=calendar_id,
        occurred_at=occurred_at,
        payload=payload,
        attempts=attempts,
    )
