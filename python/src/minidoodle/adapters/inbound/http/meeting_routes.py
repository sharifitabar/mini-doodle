"""Routes under `/api/v1/slots/{slotId}/meeting`: book, read and cancel the meeting on a slot."""

from __future__ import annotations

from typing import Annotated
from uuid import UUID

from fastapi import APIRouter, Depends, Path, Request, Response

from minidoodle.adapters.inbound.http.caller import caller_from_header
from minidoodle.adapters.inbound.http.problems import PROBLEM_MEDIA_TYPE
from minidoodle.adapters.inbound.http.routes import get_slot_service
from minidoodle.adapters.inbound.http.schemas import BookMeetingRequest, MeetingResponse
from minidoodle.application.slot_service import SlotService
from minidoodle.domain.ids import SlotId, UserId
from minidoodle.domain.meeting import Participant

router = APIRouter(prefix="/api/v1/slots/{slotId}/meeting", tags=["Meetings"])

_PROBLEM = {"content": {PROBLEM_MEDIA_TYPE: {}}}
_SLOT_ID = Annotated[UUID, Path(alias="slotId")]


@router.post(
    "",
    status_code=201,
    response_model=MeetingResponse,
    responses={
        400: {"description": "Validation failure", **_PROBLEM},
        403: {"description": "Unknown caller", **_PROBLEM},
        404: {"description": "Slot not found", **_PROBLEM},
        409: {"description": "Slot is not free or already holds a meeting", **_PROBLEM},
        503: {"description": "Database contention aborted the write; retry after Retry-After", **_PROBLEM},
    },
    summary="Book a meeting from an available slot",
    operation_id="bookMeeting",
)
def book_meeting(
    slot_id: _SLOT_ID,
    body: BookMeetingRequest,
    request: Request,
    response: Response,
    caller: UserId = Depends(caller_from_header),
    service: SlotService = Depends(get_slot_service),
) -> MeetingResponse:
    slot = service.book_meeting(
        caller,
        SlotId(slot_id),
        title=body.title,
        description=body.description,
        participants=[Participant(p.name, p.email) for p in body.participants],
    )
    response.headers["Location"] = str(request.url_for("get_meeting", slotId=slot_id))
    return MeetingResponse.from_domain(slot)


@router.get(
    "",
    response_model=MeetingResponse,
    responses={
        403: {"description": "Unknown caller", **_PROBLEM},
        404: {"description": "Slot or meeting not found", **_PROBLEM},
    },
    summary="Retrieve the meeting for a slot",
    operation_id="getMeeting",
    name="get_meeting",
)
def get_meeting(
    slot_id: _SLOT_ID,
    caller: UserId = Depends(caller_from_header),
    service: SlotService = Depends(get_slot_service),
) -> MeetingResponse:
    return MeetingResponse.from_domain(service.get_meeting(caller, SlotId(slot_id)))


@router.delete(
    "",
    status_code=204,
    responses={
        403: {"description": "Unknown caller", **_PROBLEM},
        404: {"description": "Slot or meeting not found", **_PROBLEM},
        503: {"description": "Database contention aborted the write; retry after Retry-After", **_PROBLEM},
    },
    summary="Cancel the meeting for a slot",
    operation_id="cancelMeeting",
)
def cancel_meeting(
    slot_id: _SLOT_ID,
    caller: UserId = Depends(caller_from_header),
    service: SlotService = Depends(get_slot_service),
) -> Response:
    service.cancel_meeting(caller, SlotId(slot_id))
    return Response(status_code=204)
