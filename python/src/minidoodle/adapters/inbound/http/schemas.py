"""Request and response bodies. Field names follow the JSON contract (camelCase)."""

from __future__ import annotations

from datetime import datetime
from typing import Self
from uuid import UUID

from pydantic import AwareDatetime, BaseModel, ConfigDict, Field, model_validator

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
