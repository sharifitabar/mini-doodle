"""SQL repository for meetings. The UNIQUE(slot_id) constraint is the final guard against double booking."""

from __future__ import annotations

import psycopg

from minidoodle.domain.errors import InvalidMeetingError, MeetingConflictError
from minidoodle.domain.meeting import Meeting


class PostgresMeetingRepository:
    def __init__(self, conn: psycopg.Connection) -> None:
        self._conn = conn

    def insert(self, meeting: Meeting) -> None:
        try:
            self._conn.execute(
                """
                INSERT INTO meetings (id, slot_id, title, description, created_at, updated_at)
                VALUES (%s, %s, %s, %s, %s, %s)
                """,
                (
                    meeting.id.value,
                    meeting.slot_id.value,
                    meeting.title,
                    meeting.description,
                    meeting.created_at,
                    meeting.updated_at,
                ),
            )
            with self._conn.cursor() as cursor:
                cursor.executemany(
                    """
                    INSERT INTO meeting_participants (meeting_id, position, name, email)
                    VALUES (%s, %s, %s, %s)
                    """,
                    [
                        (meeting.id.value, position, participant.name, participant.email)
                        for position, participant in enumerate(meeting.participants)
                    ],
                )
        except psycopg.errors.UniqueViolation as error:
            raise MeetingConflictError("Slot is not available for booking") from error
        except psycopg.errors.CheckViolation as error:
            raise InvalidMeetingError("Meeting violates a stored rule") from error

    def delete(self, meeting: Meeting) -> None:
        # Participants are removed by ON DELETE CASCADE.
        self._conn.execute("DELETE FROM meetings WHERE id = %s", (meeting.id.value,))
