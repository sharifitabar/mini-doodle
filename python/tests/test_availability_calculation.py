"""Pure calculation rules for specification 003, including the coverage invariant (SC-002)."""

import random
from datetime import UTC, datetime, timedelta

import pytest

from minidoodle.domain.availability import MAX_SPAN, IntervalKind, Occupancy, TimeFrame, calculate
from minidoodle.domain.errors import InvalidTimeFrameError
from minidoodle.domain.time_range import TimeRange

BASE = datetime(2030, 1, 1, 9, 0, tzinfo=UTC)
FRAME = TimeFrame(BASE, BASE + timedelta(hours=10))


def at(hours: float) -> datetime:
    return BASE + timedelta(hours=hours)


def slot(start_h: float, hours: float, busy: bool = False) -> Occupancy:
    return Occupancy(TimeRange(at(start_h), round(hours * 60)), busy)


def kinds(intervals):
    return [(i.start, i.end, i.kind) for i in intervals]


def test_empty_frame_is_one_unallocated_interval():
    assert kinds(calculate(FRAME, [])) == [(FRAME.start, FRAME.end, IntervalKind.UNALLOCATED)]


def test_touching_free_slots_merge_into_one_window():
    result = calculate(FRAME, [slot(1, 1), slot(2, 1)])
    assert kinds(result) == [
        (FRAME.start, at(1), IntervalKind.UNALLOCATED),
        (at(1), at(3), IntervalKind.FREE),
        (at(3), FRAME.end, IntervalKind.UNALLOCATED),
    ]


def test_free_meeting_busy_stay_separate():
    result = calculate(FRAME, [slot(0, 1), slot(1, 1, busy=True)])
    assert [i.kind for i in result] == [IntervalKind.FREE, IntervalKind.BUSY, IntervalKind.UNALLOCATED]


def test_slots_are_clipped_to_the_frame():
    result = calculate(FRAME, [slot(-2, 3), slot(9, 4)])
    assert kinds(result) == [
        (FRAME.start, at(1), IntervalKind.FREE),
        (at(1), at(9), IntervalKind.UNALLOCATED),
        (at(9), FRAME.end, IntervalKind.FREE),
    ]


def test_slot_entirely_outside_the_frame_is_ignored():
    assert kinds(calculate(FRAME, [slot(20, 1)])) == [(FRAME.start, FRAME.end, IntervalKind.UNALLOCATED)]


def test_frame_is_half_open_and_validated():
    with pytest.raises(InvalidTimeFrameError):
        TimeFrame(FRAME.start, FRAME.start)
    with pytest.raises(InvalidTimeFrameError):
        TimeFrame(FRAME.end, FRAME.start)
    with pytest.raises(InvalidTimeFrameError):
        TimeFrame(FRAME.start, FRAME.start + MAX_SPAN + timedelta(seconds=1))
    TimeFrame(FRAME.start, FRAME.start + MAX_SPAN)  # exactly 31 days is allowed


def random_layout(rng: random.Random) -> list[Occupancy]:
    """Non-overlapping slots at random positions, each randomly busy or free."""
    occupancies, cursor = [], 0.0
    while cursor < 14:
        gap = rng.choice([0, 0, 0.25, 0.5, 1])
        length = rng.choice([0.25, 0.5, 1, 2])
        cursor += gap
        occupancies.append(slot(cursor, length, busy=rng.random() < 0.3))
        cursor += length
    return occupancies


@pytest.mark.parametrize("seed", range(200))
def test_intervals_cover_the_frame_exactly_and_alternate_kinds(seed):
    rng = random.Random(seed)
    frame_start = rng.choice([-3, -1, 0, 2])
    frame = TimeFrame(at(frame_start), at(frame_start + rng.choice([1, 4, 8])))
    intervals = calculate(frame, random_layout(rng))

    assert intervals[0].start == frame.start
    assert intervals[-1].end == frame.end
    for left, right in zip(intervals, intervals[1:], strict=False):
        assert left.end == right.start, "intervals must have no gaps or overlaps"
        assert left.kind is not right.kind, "same-kind neighbours must be merged"
    for interval in intervals:
        assert interval.end > interval.start
