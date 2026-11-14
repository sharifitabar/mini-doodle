from datetime import UTC, datetime, timedelta, timezone
from uuid import uuid4

import pytest

from minidoodle.domain.errors import InvalidSlotError
from minidoodle.domain.ids import CalendarId
from minidoodle.domain.slot import SlotLimits, SlotStatus, TimeSlot
from minidoodle.domain.time_range import TimeRange

NOW = datetime(2030, 1, 1, 12, 0, tzinfo=UTC)
LIMITS = SlotLimits(max_duration_minutes=1440)


def test_time_range_is_normalized_to_utc():
    start = datetime(2030, 1, 1, 10, 0, tzinfo=timezone(timedelta(hours=1)))
    assert TimeRange(start, 30).start == datetime(2030, 1, 1, 9, 0, tzinfo=UTC)


def test_naive_start_is_rejected():
    with pytest.raises(InvalidSlotError):
        TimeRange(datetime(2030, 1, 1, 9, 0), 30)


def test_adjacent_ranges_do_not_overlap():
    first = TimeRange(datetime(2030, 1, 2, 9, 0, tzinfo=UTC), 30)
    second = TimeRange(datetime(2030, 1, 2, 9, 30, tzinfo=UTC), 30)
    assert not first.overlaps(second)
    assert first.overlaps(TimeRange(datetime(2030, 1, 2, 9, 15, tzinfo=UTC), 30))


def _slot(start: datetime, minutes: int = 30) -> TimeSlot:
    return TimeSlot.create(
        calendar_id=CalendarId(uuid4()),
        time_range=TimeRange(start, minutes),
        now=NOW,
        limits=LIMITS,
    )


def test_new_slot_defaults_to_free():
    assert _slot(NOW + timedelta(hours=1)).status is SlotStatus.FREE


@pytest.mark.parametrize("minutes", [0, -5, 1441])
def test_duration_must_be_positive_and_within_limit(minutes):
    with pytest.raises(InvalidSlotError):
        _slot(NOW + timedelta(hours=1), minutes)


def test_start_must_be_in_the_future():
    with pytest.raises(InvalidSlotError, match="future"):
        _slot(NOW - timedelta(minutes=1))


def test_same_status_is_a_no_op_that_keeps_updated_at():
    slot = _slot(NOW + timedelta(hours=1))
    later = NOW + timedelta(minutes=5)
    slot.change_status(SlotStatus.FREE, later)
    assert slot.updated_at == NOW
