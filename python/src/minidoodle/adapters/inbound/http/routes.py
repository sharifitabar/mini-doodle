"""Routes under `/api/v1/slots`. Each handler calls one use case and maps the result."""

from __future__ import annotations

from datetime import datetime
from typing import Annotated
from uuid import UUID

from fastapi import APIRouter, Depends, Path, Query, Request, Response

from minidoodle.adapters.inbound.http.caller import caller_from_header
from minidoodle.adapters.inbound.http.problems import PROBLEM_MEDIA_TYPE
from minidoodle.adapters.inbound.http.schemas import (
    CreateSlotRequest,
    SlotPageResponse,
    SlotResponse,
    UpdateSlotRequest,
)
from minidoodle.application.slot_service import SlotService
from minidoodle.domain.ids import SlotId, UserId
from minidoodle.domain.slot import SlotStatus

router = APIRouter(prefix="/api/v1/slots", tags=["Slots"])

_PROBLEM_RESPONSES = {
    400: {"description": "Validation failure", "content": {PROBLEM_MEDIA_TYPE: {}}},
    403: {"description": "Caller may not act on this resource", "content": {PROBLEM_MEDIA_TYPE: {}}},
}


def get_slot_service(request: Request) -> SlotService:
    service: SlotService = request.app.state.slot_service
    return service


@router.post(
    "",
    status_code=201,
    response_model=SlotResponse,
    responses={
        **_PROBLEM_RESPONSES,
        409: {"description": "Overlaps another slot", "content": {PROBLEM_MEDIA_TYPE: {}}},
        503: {
            "description": "Database contention aborted the write; retry after Retry-After",
            "content": {PROBLEM_MEDIA_TYPE: {}},
        },
    },
    summary="Create a time slot",
    operation_id="createSlot",
)
def create_slot(
    body: CreateSlotRequest,
    request: Request,
    response: Response,
    caller: UserId = Depends(caller_from_header),
    service: SlotService = Depends(get_slot_service),
) -> SlotResponse:
    slot = service.create_slot(caller, body.start_at, body.duration_minutes)
    response.headers["Location"] = str(request.url_for("get_slot", slotId=slot.id.value))
    return SlotResponse.from_domain(slot)


@router.get(
    "",
    response_model=SlotPageResponse,
    responses=_PROBLEM_RESPONSES,
    summary="List the caller's time slots",
    operation_id="listSlots",
)
def list_slots(
    caller: UserId = Depends(caller_from_header),
    service: SlotService = Depends(get_slot_service),
    from_: datetime | None = Query(default=None, alias="from"),
    to: datetime | None = Query(default=None),
    status: SlotStatus | None = Query(default=None),
    limit: int = Query(default=50, ge=1, le=100),
    offset: int = Query(default=0, ge=0),
) -> SlotPageResponse:
    items, total = service.list_slots(caller, from_=from_, to=to, status=status, limit=limit, offset=offset)
    return SlotPageResponse(
        items=[SlotResponse.from_domain(slot) for slot in items],
        limit=limit,
        offset=offset,
        total=total,
    )


@router.get(
    "/{slotId}",
    response_model=SlotResponse,
    responses={
        **_PROBLEM_RESPONSES,
        404: {"description": "Slot not found", "content": {PROBLEM_MEDIA_TYPE: {}}},
    },
    summary="Retrieve a time slot",
    operation_id="getSlot",
    name="get_slot",
)
def get_slot(
    slot_id: Annotated[UUID, Path(alias="slotId")],
    caller: UserId = Depends(caller_from_header),
    service: SlotService = Depends(get_slot_service),
) -> SlotResponse:
    return SlotResponse.from_domain(service.get_slot(caller, SlotId(slot_id)))


@router.patch(
    "/{slotId}",
    response_model=SlotResponse,
    responses={
        **_PROBLEM_RESPONSES,
        404: {"description": "Slot not found", "content": {PROBLEM_MEDIA_TYPE: {}}},
        409: {"description": "Overlaps another slot", "content": {PROBLEM_MEDIA_TYPE: {}}},
        503: {
            "description": "Database contention aborted the write; retry after Retry-After",
            "content": {PROBLEM_MEDIA_TYPE: {}},
        },
    },
    summary="Modify a slot's time, duration, and/or status",
    operation_id="updateSlot",
)
def update_slot(
    slot_id: Annotated[UUID, Path(alias="slotId")],
    body: UpdateSlotRequest,
    caller: UserId = Depends(caller_from_header),
    service: SlotService = Depends(get_slot_service),
) -> SlotResponse:
    slot = service.update_slot(
        caller,
        SlotId(slot_id),
        start=body.start_at,
        duration_minutes=body.duration_minutes,
        status=body.status,
    )
    return SlotResponse.from_domain(slot)


@router.delete(
    "/{slotId}",
    status_code=204,
    responses={
        **_PROBLEM_RESPONSES,
        404: {"description": "Slot not found", "content": {PROBLEM_MEDIA_TYPE: {}}},
    },
    summary="Delete a slot",
    operation_id="deleteSlot",
)
def delete_slot(
    slot_id: Annotated[UUID, Path(alias="slotId")],
    caller: UserId = Depends(caller_from_header),
    service: SlotService = Depends(get_slot_service),
) -> Response:
    service.delete_slot(caller, SlotId(slot_id))
    return Response(status_code=204)
