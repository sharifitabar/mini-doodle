"""Route `GET /api/v1/availability`: the caller's aggregated free, busy and unallocated intervals."""

from __future__ import annotations

from datetime import datetime

from fastapi import APIRouter, Depends, Query, Request

from minidoodle.adapters.inbound.http.caller import caller_from_header
from minidoodle.adapters.inbound.http.problems import PROBLEM_MEDIA_TYPE
from minidoodle.adapters.inbound.http.schemas import (
    AvailabilityIntervalResponse,
    AvailabilityResponse,
)
from minidoodle.application.availability_service import AvailabilityService
from minidoodle.domain.ids import UserId

router = APIRouter(prefix="/api/v1/availability", tags=["Availability"])
_PROBLEM = {"content": {PROBLEM_MEDIA_TYPE: {}}}


def get_availability_service(request: Request) -> AvailabilityService:
    service: AvailabilityService = request.app.state.availability_service
    return service


@router.get(
    "",
    response_model=AvailabilityResponse,
    responses={
        400: {
            "description": "Missing or inverted frame, frame over 31 days, or bad caller",
            **_PROBLEM,
        },
        403: {"description": "Unknown caller", **_PROBLEM},
    },
    summary="Get the caller's aggregated availability over a time frame",
    operation_id="getAvailability",
)
def get_availability(
    from_: datetime = Query(alias="from"),
    to: datetime = Query(),
    caller: UserId = Depends(caller_from_header),
    service: AvailabilityService = Depends(get_availability_service),
) -> AvailabilityResponse:
    frame, intervals = service.get_availability(caller, from_, to)
    return AvailabilityResponse(
        from_=frame.start,
        to=frame.end,
        intervals=[
            AvailabilityIntervalResponse(start_at=i.start, end_at=i.end, kind=i.kind) for i in intervals
        ],
    )
