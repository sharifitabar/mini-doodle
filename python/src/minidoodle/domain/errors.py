"""Rejections of domain operations. The HTTP adapter maps each class to a problem type."""


class DomainError(Exception):
    """Base class for every rejected operation."""


class InvalidSlotError(DomainError):
    """A slot violates a domain rule, such as duration or start time."""


class InvalidTimeFrameError(DomainError):
    """A list query has an empty or reversed time window."""


class InvalidCallerError(DomainError):
    """The caller identity header is not a valid identifier."""


class ForbiddenAccessError(DomainError):
    """The caller is unknown or may not act on the resource."""


class SlotNotFoundError(DomainError):
    """The slot does not exist in the caller's calendar."""


class SlotOverlapError(DomainError):
    """The slot would overlap another slot in the same calendar."""


class InvalidMeetingError(DomainError):
    """A meeting violates a rule, such as a blank title or a participant without details."""


class MeetingConflictError(DomainError):
    """The slot is not free, already holds a meeting, or a slot change conflicts with a meeting."""


class MeetingNotFoundError(DomainError):
    """The slot holds no meeting."""


class SlotContentionError(DomainError):
    """A write lost a race with a concurrent transaction. The request is valid and may be sent again."""
