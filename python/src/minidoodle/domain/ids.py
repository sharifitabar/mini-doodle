"""Identifier value objects. They prevent mixing up user, calendar and slot identifiers."""

from __future__ import annotations

from dataclasses import dataclass
from uuid import UUID


@dataclass(frozen=True, slots=True)
class UserId:
    value: UUID


@dataclass(frozen=True, slots=True)
class CalendarId:
    value: UUID


@dataclass(frozen=True, slots=True)
class SlotId:
    value: UUID


@dataclass(frozen=True, slots=True)
class MeetingId:
    value: UUID
