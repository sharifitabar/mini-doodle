"""Request and response bodies. Field names follow the JSON contract (camelCase)."""

from __future__ import annotations

from datetime import datetime
from typing import Self
from uuid import UUID

from pydantic import AwareDatetime, BaseModel, ConfigDict, Field, model_serializer, model_validator

from minidoodle.domain.availability import IntervalKind
from minidoodle.domain.slot import SlotStatus, TimeSlot

MAX_DURATION_MINUTES = 1440


class CreateSlotRequest(BaseModel):
    model_config = ConfigDict(extra="forbid", populate_by_name=True)

    start_at: AwareDatetime = Field(alias="startAt")
    duration_minutes: int = Field(alias="durationMinutes", ge=1, le=MAX_DURATION_MINUTES)


class UpdateSlotRequest(BaseModel):
    model_config = ConfigDict(extra="forbid", populate_by_name=True)

    start_at: AwareDatetime | None = Field(default=None, alias="startAt")
    duration_minutes: int | None = Field(default=None, alias="durationMinutes", ge=1, le=MAX_DURATION_MINUTES)
    status: SlotStatus | None = None

    @model_validator(mode="after")
    def _at_least_one_field(self) -> Self:
        if not self.model_fields_set:
            raise ValueError("at least one of startAt, durationMinutes or status is required")
        for name in ("start_at", "duration_minutes", "status"):
            if name in self.model_fields_set and getattr(self, name) is None:
                raise ValueError(f"{name} must not be null")
        return self


class SlotResponse(BaseModel):
    model_config = ConfigDict(populate_by_name=True)

    id: UUID
    start_at: datetime = Field(serialization_alias="startAt")
    end_at: datetime = Field(serialization_alias="endAt")
    duration_minutes: int = Field(serialization_alias="durationMinutes")
    status: SlotStatus
    created_at: datetime = Field(serialization_alias="createdAt")
    updated_at: datetime = Field(serialization_alias="updatedAt")

    @classmethod
    def from_domain(cls, slot: TimeSlot) -> SlotResponse:
        return cls(
            id=slot.id.value,
            start_at=slot.time_range.start,
            end_at=slot.time_range.end,
            duration_minutes=slot.time_range.duration_minutes,
            status=slot.status,
            created_at=slot.created_at,
            updated_at=slot.updated_at,
        )


class SlotPageResponse(BaseModel):
    items: list[SlotResponse]
    limit: int
    offset: int
    total: int


class ParticipantRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")

    name: str | None = Field(default=None, max_length=100)
    email: str | None = Field(default=None, max_length=254)


class BookMeetingRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")

    title: str = Field(min_length=1, max_length=200)
    description: str | None = Field(default=None, max_length=2000)
    participants: list[ParticipantRequest] = Field(min_length=1, max_length=100)


class ParticipantResponse(BaseModel):
    """A participant as recorded. Absent details are omitted, not sent as null."""

    name: str | None = None
    email: str | None = None

    @model_serializer(mode="wrap")
    def _omit_missing(self, handler):
        return {key: value for key, value in handler(self).items() if value is not None}


class MeetingResponse(BaseModel):
    model_config = ConfigDict(populate_by_name=True)

    slot_id: UUID = Field(serialization_alias="slotId")
    title: str
    description: str | None
    participants: list[ParticipantResponse]
    start_at: datetime = Field(serialization_alias="startAt")
    end_at: datetime = Field(serialization_alias="endAt")
    created_at: datetime = Field(serialization_alias="createdAt")
    updated_at: datetime = Field(serialization_alias="updatedAt")

    @classmethod
    def from_domain(cls, slot: TimeSlot) -> MeetingResponse:
        meeting = slot.require_meeting()
        return cls(
            slot_id=slot.id.value,
            title=meeting.title,
            description=meeting.description,
            participants=[ParticipantResponse(name=p.name, email=p.email) for p in meeting.participants],
            start_at=slot.time_range.start,
            end_at=slot.time_range.end,
            created_at=meeting.created_at,
            updated_at=meeting.updated_at,
        )


class AvailabilityIntervalResponse(BaseModel):
    start_at: datetime = Field(serialization_alias="startAt")
    end_at: datetime = Field(serialization_alias="endAt")
    kind: IntervalKind


class AvailabilityResponse(BaseModel):
    model_config = ConfigDict(populate_by_name=True)

    from_: datetime = Field(serialization_alias="from")
    to: datetime
    intervals: list[AvailabilityIntervalResponse]
