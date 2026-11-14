package domain

import (
	"sort"
	"time"
)

// MaxFrameSpan is the longest time frame that an availability query accepts.
const MaxFrameSpan = 31 * 24 * time.Hour

// IntervalKind labels an interval of an availability result.
type IntervalKind string

// The interval kinds.
const (
	// IntervalFree is time that the caller declared as available.
	IntervalFree IntervalKind = "FREE"
	// IntervalBusy is time of a slot that is marked BUSY or holds a meeting.
	IntervalBusy IntervalKind = "BUSY"
	// IntervalUnallocated is time that no slot covers.
	IntervalUnallocated IntervalKind = "UNALLOCATED"
)

// TimeFrame is the half-open frame [start, end). The end is after the start, and the frame is
// not longer than MaxFrameSpan. Both bounds are in UTC.
type TimeFrame struct {
	start time.Time
	end   time.Time
}

// NewTimeFrame normalizes the bounds to UTC, truncates them to microseconds (the precision of
// PostgreSQL and of the Java service), checks them, and returns the frame.
func NewTimeFrame(start, end time.Time) (TimeFrame, error) {
	start, end = start.UTC().Truncate(time.Microsecond), end.UTC().Truncate(time.Microsecond)
	if !end.After(start) {
		return TimeFrame{}, NewError(KindInvalidTimeFrame, "to must be after from")
	}
	if end.Sub(start) > MaxFrameSpan {
		return TimeFrame{}, NewError(KindInvalidTimeFrame, "frame must not exceed 31 days")
	}
	return TimeFrame{start: start, end: end}, nil
}

// Start returns the first instant of the frame.
func (f TimeFrame) Start() time.Time { return f.start }

// End returns the first instant after the frame.
func (f TimeFrame) End() time.Time { return f.end }

// Occupancy is the time of one slot and whether it counts as busy.
type Occupancy struct {
	TimeRange TimeRange
	// Busy is true when the slot is marked BUSY or holds a meeting.
	Busy bool
}

// Interval is one part of an availability result.
type Interval struct {
	Start time.Time
	End   time.Time
	Kind  IntervalKind
}

// Calculate clips the occupancies to the frame, merges blocks of one kind that touch, and fills
// the gaps with UNALLOCATED intervals. The result covers the frame exactly, in order, without
// overlap. Two intervals that touch always differ in kind. Free time that touches busy time
// stays separate.
func Calculate(frame TimeFrame, occupancies []Occupancy) []Interval {
	blocks := make([]Interval, 0, len(occupancies))
	for _, o := range occupancies {
		start, end := laterOf(o.TimeRange.Start(), frame.start), earlierOf(o.TimeRange.End(), frame.end)
		if !end.After(start) {
			continue
		}
		kind := IntervalFree
		if o.Busy {
			kind = IntervalBusy
		}
		blocks = append(blocks, Interval{Start: start, End: end, Kind: kind})
	}
	sort.Slice(blocks, func(i, j int) bool {
		if !blocks[i].Start.Equal(blocks[j].Start) {
			return blocks[i].Start.Before(blocks[j].Start)
		}
		return blocks[i].End.Before(blocks[j].End)
	})

	merged := make([]Interval, 0, len(blocks))
	for _, block := range blocks {
		if n := len(merged); n > 0 && merged[n-1].Kind == block.Kind && !block.Start.After(merged[n-1].End) {
			merged[n-1].End = laterOf(merged[n-1].End, block.End)
			continue
		}
		merged = append(merged, block)
	}

	intervals := make([]Interval, 0, 2*len(merged)+1)
	cursor := frame.start
	for _, block := range merged {
		if block.Start.After(cursor) {
			intervals = append(intervals, Interval{Start: cursor, End: block.Start, Kind: IntervalUnallocated})
		}
		intervals = append(intervals, block)
		cursor = block.End
	}
	if cursor.Before(frame.end) {
		intervals = append(intervals, Interval{Start: cursor, End: frame.end, Kind: IntervalUnallocated})
	}
	return intervals
}

func laterOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlierOf(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
