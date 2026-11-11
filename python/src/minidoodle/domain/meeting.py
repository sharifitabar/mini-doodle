"""A meeting booked on one time slot, with its participants as the caller provided them."""

from __future__ import annotations

import re
from dataclasses import dataclass
from datetime import datetime
from uuid import uuid4

from minidoodle.domain.errors import InvalidMeetingError
from minidoodle.domain.ids import MeetingId, SlotId

MAX_TITLE_LENGTH = 200
MAX_DESCRIPTION_LENGTH = 2000
MAX_PARTICIPANTS = 100
MAX_NAME_LENGTH = 100
MAX_EMAIL_LENGTH = 254
_EMAIL = re.compile(r"^[^@\s]+@[^@\s]+\.[^@\s]+$")


def _blank_to_none(value: str | None) -> str | None:
    if value is None:
        return None
    stripped = value.strip()
    return stripped or None


@dataclass(frozen=True, slots=True)
class Participant:
    """Name and/or email, at least one non-blank. Participants need not be platform users."""

    name: str | None
    email: str | None

    def __post_init__(self) -> None:
        name = _blank_to_none(self.name)
        email = _blank_to_none(self.email)
        if name is None and email is None:
            raise InvalidMeetingError("A participant must have a name or an email")
        if name is not None and len(name) > MAX_NAME_LENGTH:
            raise InvalidMeetingError(f"Participant name must not exceed {MAX_NAME_LENGTH} characters")
        if email is not None:
            if len(email) > MAX_EMAIL_LENGTH:
                raise InvalidMeetingError(f"Participant email must not exceed {MAX_EMAIL_LENGTH} characters")
            if not _EMAIL.match(email):
                raise InvalidMeetingError("Participant email must be a valid email address")
        object.__setattr__(self, "name", name)
        object.__setattr__(self, "email", email)


@dataclass(slots=True)
class Meeting:
    id: MeetingId
    slot_id: SlotId
    title: str
    description: str | None
    participants: tuple[Participant, ...]
    created_at: datetime
    updated_at: datetime

    @classmethod
    def create(
        cls,
        *,
        slot_id: SlotId,
        title: str | None,
        description: str | None,
        participants: list[Participant] | None,
        now: datetime,
    ) -> Meeting:
        clean_title = (title or "").strip()
        if not clean_title:
            raise InvalidMeetingError("Meeting title must not be blank")
        if len(clean_title) > MAX_TITLE_LENGTH:
            raise InvalidMeetingError(f"Meeting title must not exceed {MAX_TITLE_LENGTH} characters")
        clean_description = _blank_to_none(description)
        if clean_description is not None and len(clean_description) > MAX_DESCRIPTION_LENGTH:
            raise InvalidMeetingError(
                f"Meeting description must not exceed {MAX_DESCRIPTION_LENGTH} characters"
            )
        if not participants:
            raise InvalidMeetingError("A meeting must have at least one participant")
        if len(participants) > MAX_PARTICIPANTS:
            raise InvalidMeetingError(f"A meeting must not have more than {MAX_PARTICIPANTS} participants")
        return cls(
            id=MeetingId(uuid4()),
            slot_id=slot_id,
            title=clean_title,
            description=clean_description,
            participants=tuple(participants),
            created_at=now,
            updated_at=now,
        )
