"""Resolves the caller from the `X-User-Id` header (demo authentication)."""

from __future__ import annotations

from uuid import UUID

from fastapi import Header

from minidoodle.domain.errors import InvalidCallerError
from minidoodle.domain.ids import UserId


def caller_from_header(x_user_id: str = Header(alias="X-User-Id")) -> UserId:
    try:
        return UserId(UUID(x_user_id))
    except ValueError as error:
        raise InvalidCallerError("X-User-Id must be a UUID") from error
