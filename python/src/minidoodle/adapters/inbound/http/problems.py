"""RFC 7807 problem responses. Types, titles and statuses match the Java service."""

from __future__ import annotations

from typing import Any

from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse

from minidoodle.domain.errors import (
    DomainError,
    ForbiddenAccessError,
    InvalidCallerError,
    InvalidMeetingError,
    InvalidSlotError,
    InvalidTimeFrameError,
    MeetingConflictError,
    MeetingNotFoundError,
    SlotContentionError,
    SlotNotFoundError,
    SlotOverlapError,
)

PROBLEM_BASE = "https://minidoodle.example/problems/"
PROBLEM_MEDIA_TYPE = "application/problem+json"

_DOMAIN_PROBLEMS: dict[type[DomainError], tuple[int, str, str]] = {
    InvalidSlotError: (400, "invalid-slot", "Invalid slot"),
    InvalidTimeFrameError: (400, "invalid-time-frame", "Invalid time frame"),
    InvalidCallerError: (400, "invalid-caller", "Invalid caller identity"),
    ForbiddenAccessError: (403, "forbidden", "Forbidden"),
    SlotNotFoundError: (404, "slot-not-found", "Slot not found"),
    SlotOverlapError: (409, "slot-overlap", "Slot overlaps an existing slot"),
    InvalidMeetingError: (400, "invalid-meeting", "Invalid meeting"),
    MeetingConflictError: (409, "meeting-conflict", "Meeting conflict"),
    MeetingNotFoundError: (404, "meeting-not-found", "Meeting not found"),
}


# Seconds a client waits before it sends a contended write again. The Java service sends the same value.
RETRY_AFTER_SECONDS = "1"


def problem(
    status: int,
    slug: str,
    title: str,
    detail: str,
    instance: str,
    headers: dict[str, str] | None = None,
) -> JSONResponse:
    body: dict[str, Any] = {
        "type": PROBLEM_BASE + slug,
        "title": title,
        "status": status,
        "detail": detail,
        "instance": instance,
    }
    return JSONResponse(status_code=status, content=body, media_type=PROBLEM_MEDIA_TYPE, headers=headers)


def register_problem_handlers(app: FastAPI) -> None:
    @app.exception_handler(DomainError)
    async def handle_domain_error(request: Request, exc: DomainError) -> JSONResponse:
        if isinstance(exc, SlotContentionError):
            # The request was valid, so the client may repeat it after the Retry-After delay.
            return problem(
                503,
                "slot-contention",
                "Slot write conflicts with a concurrent write",
                str(exc),
                request.url.path,
                headers={"Retry-After": RETRY_AFTER_SECONDS},
            )
        status, slug, title = _DOMAIN_PROBLEMS.get(type(exc), (500, "internal", "Internal error"))
        return problem(status, slug, title, str(exc), request.url.path)

    @app.exception_handler(RequestValidationError)
    async def handle_validation_error(request: Request, exc: RequestValidationError) -> JSONResponse:
        detail = "; ".join(
            f"{'.'.join(str(part) for part in error['loc'])}: {error['msg']}" for error in exc.errors()
        )
        return problem(400, "validation", "Validation failed", detail, request.url.path)
