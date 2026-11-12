"""Calendar events. Each one is a record of one change, with the changed facts as its payload.

The payload follows `specs/008-domain-event-outbox/contracts/outbox-event.schema.json`.
"""

from __future__ import annotations

from dataclasses import dataclass
from datetime import UTC, datetime
from typing import Any
from uuid import UUID

SCHEMA_VERSION = 1
AGGREGATE_TYPE = "slot"


def _instant(value: datetime) -> str:
    return value.astimezone(UTC).isoformat().replace("+00:00", "Z")


@dataclass(frozen=True, slots=True, kw_only=True)
class CalendarEvent:
    """The envelope shared by all five event types. Subclasses add the type and the payload."""

    event_id: UUID
    calendar_id: UUID
    aggregate_id: UUID
    occurred_at: datetime

    type: str = ""

    def payload(self) -> dict[str, Any]:
        raise NotImplementedError


@dataclass(frozen=True, slots=True, kw_only=True)
class SlotCreated(CalendarEvent):
    start_at: datetime
    duration_minutes: int = 0
    status: str = ""
    type: str = "slot.created"

    def payload(self) -> dict[str, Any]:
        return {
            "start_at": _instant(self.start_at),
            "duration_minutes": self.duration_minutes,
            "status": self.status,
        }


@dataclass(frozen=True, slots=True, kw_only=True)
class SlotUpdated(CalendarEvent):
    start_at: datetime
    duration_minutes: int = 0
    status: str = ""
    changed: tuple[str, ...] = ()
    type: str = "slot.updated"

    def payload(self) -> dict[str, Any]:
        return {
            "start_at": _instant(self.start_at),
            "duration_minutes": self.duration_minutes,
            "status": self.status,
            "changed": list(self.changed),
        }


@dataclass(frozen=True, slots=True, kw_only=True)
class SlotDeleted(CalendarEvent):
    start_at: datetime
    duration_minutes: int = 0
    status: str = ""
    type: str = "slot.deleted"

    def payload(self) -> dict[str, Any]:
        return {
            "start_at": _instant(self.start_at),
            "duration_minutes": self.duration_minutes,
            "status": self.status,
        }


@dataclass(frozen=True, slots=True, kw_only=True)
class MeetingBooked(CalendarEvent):
    meeting_id: UUID
    title: str = ""
    participant_count: int = 0
    type: str = "meeting.booked"

    def payload(self) -> dict[str, Any]:
        return {
            "meeting_id": str(self.meeting_id),
            "title": self.title,
            "participant_count": self.participant_count,
        }


@dataclass(frozen=True, slots=True, kw_only=True)
class MeetingCancelled(CalendarEvent):
    meeting_id: UUID
    type: str = "meeting.cancelled"

    def payload(self) -> dict[str, Any]:
        return {"meeting_id": str(self.meeting_id)}
