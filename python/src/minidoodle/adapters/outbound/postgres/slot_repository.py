"""SQL repository for time slots. Overlap rejection comes from the `ex_slot_no_overlap` constraint."""

from __future__ import annotations

from uuid import UUID

import psycopg
from psycopg import sql

from minidoodle.application.ports import SlotFilter
from minidoodle.domain.errors import MeetingConflictError, SlotOverlapError
from minidoodle.domain.ids import CalendarId, MeetingId, SlotId
from minidoodle.domain.meeting import Meeting, Participant
from minidoodle.domain.slot import SlotStatus, TimeSlot
from minidoodle.domain.time_range import TimeRange

_NIL = UUID(int=0)
_COLUMNS = "id, calendar_id, start_at, duration_minutes, status, created_at, updated_at"


def _to_slot(row: tuple) -> TimeSlot:
    id_, calendar_id, start_at, duration, status, created_at, updated_at = row
    return TimeSlot(
        id=SlotId(id_),
        calendar_id=CalendarId(calendar_id),
        time_range=TimeRange(start_at, duration),
        status=SlotStatus(status),
        created_at=created_at,
        updated_at=updated_at,
    )


class PostgresSlotRepository:
    def __init__(self, conn: psycopg.Connection) -> None:
        self._conn = conn

    def insert(self, slot: TimeSlot) -> None:
        try:
            self._conn.execute(
                """
                INSERT INTO time_slots
                    (id, calendar_id, start_at, duration_minutes, status, created_at, updated_at)
                VALUES (%s, %s, %s, %s, %s, %s, %s)
                """,
                (
                    slot.id.value,
                    slot.calendar_id.value,
                    slot.time_range.start,
                    slot.time_range.duration_minutes,
                    slot.status.value,
                    slot.created_at,
                    slot.updated_at,
                ),
            )
        except psycopg.errors.ExclusionViolation as error:
            raise SlotOverlapError("The slot overlaps another slot in this calendar") from error

    def get(self, slot_id: SlotId, calendar_id: CalendarId, *, for_update: bool = False) -> TimeSlot | None:
        lock = " FOR UPDATE" if for_update else ""
        row = self._conn.execute(
            f"SELECT {_COLUMNS} FROM time_slots WHERE id = %s AND calendar_id = %s{lock}",
            (slot_id.value, calendar_id.value),
        ).fetchone()
        if row is None:
            return None
        slot = _to_slot(row)
        slot.meeting = self._load_meeting(slot.id)
        return slot

    def _load_meeting(self, slot_id: SlotId) -> Meeting | None:
        row = self._conn.execute(
            """
            SELECT id, title, description, created_at, updated_at
              FROM meetings WHERE slot_id = %s
            """,
            (slot_id.value,),
        ).fetchone()
        if row is None:
            return None
        meeting_id, title, description, created_at, updated_at = row
        participants = [
            Participant(name=name, email=email)
            for name, email in self._conn.execute(
                "SELECT name, email FROM meeting_participants WHERE meeting_id = %s ORDER BY position",
                (meeting_id,),
            ).fetchall()
        ]
        return Meeting(
            id=MeetingId(meeting_id),
            slot_id=slot_id,
            title=title,
            description=description,
            participants=tuple(participants),
            created_at=created_at,
            updated_at=updated_at,
        )

    def update(self, slot: TimeSlot) -> None:
        try:
            self._conn.execute(
                """
                UPDATE time_slots
                   SET start_at = %s, duration_minutes = %s, status = %s, updated_at = %s
                 WHERE id = %s AND calendar_id = %s
                """,
                (
                    slot.time_range.start,
                    slot.time_range.duration_minutes,
                    slot.status.value,
                    slot.updated_at,
                    slot.id.value,
                    slot.calendar_id.value,
                ),
            )
        except psycopg.errors.ExclusionViolation as error:
            raise SlotOverlapError("The slot overlaps another slot in this calendar") from error

    def delete(self, slot_id: SlotId, calendar_id: CalendarId) -> None:
        try:
            self._conn.execute(
                "DELETE FROM time_slots WHERE id = %s AND calendar_id = %s",
                (slot_id.value, calendar_id.value),
            )
        except psycopg.errors.ForeignKeyViolation as error:
            # A meeting references the slot (ON DELETE RESTRICT). The service checks first;
            # this is the backstop.
            raise MeetingConflictError("Slot has a meeting; cancel it before deleting the slot") from error

    def overlaps(self, calendar_id: CalendarId, time_range: TimeRange, *, exclude: SlotId | None) -> bool:
        row = self._conn.execute(
            """
            SELECT EXISTS (
                SELECT 1 FROM time_slots
                 WHERE calendar_id = %s
                   AND id <> %s
                   AND slot_range && tstzrange(%s, %s, '[)')
            )
            """,
            (
                calendar_id.value,
                exclude.value if exclude is not None else _NIL,
                time_range.start,
                time_range.end,
            ),
        ).fetchone()
        return bool(row[0])

    def search(self, query: SlotFilter) -> list[TimeSlot]:
        statement, params = self._filtered(query, select=_COLUMNS)
        statement += sql.SQL(" ORDER BY start_at, id LIMIT {} OFFSET {}").format(
            sql.Literal(query.limit), sql.Literal(query.offset)
        )
        return [_to_slot(row) for row in self._conn.execute(statement, params).fetchall()]

    def count(self, query: SlotFilter) -> int:
        statement, params = self._filtered(query, select="count(*)")
        return int(self._conn.execute(statement, params).fetchone()[0])

    @staticmethod
    def _filtered(query: SlotFilter, *, select: str) -> tuple[sql.Composed, list]:
        clauses = [sql.SQL("calendar_id = %s")]
        params: list = [query.calendar_id.value]
        if query.from_ is not None or query.to is not None:
            clauses.append(sql.SQL("slot_range && tstzrange(%s, %s, '[)')"))
            params.extend([query.from_, query.to])
        if query.status is not None:
            clauses.append(sql.SQL("status = %s"))
            params.append(query.status.value)
        where = sql.SQL(" AND ").join(clauses)
        statement = sql.SQL("SELECT {} FROM time_slots WHERE {}").format(sql.SQL(select), where)
        return statement, params
