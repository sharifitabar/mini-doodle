package domain

import "time"

// TimeRange is a half-open range: a start instant and a duration in minutes.
// The start is always in UTC, so equality and storage are unambiguous.
type TimeRange struct {
	start           time.Time
	durationMinutes int
}

// NewTimeRange returns a range that starts at start, normalized to UTC.
func NewTimeRange(start time.Time, durationMinutes int) TimeRange {
	return TimeRange{start: start.UTC(), durationMinutes: durationMinutes}
}

// Start returns the first instant of the range.
func (r TimeRange) Start() time.Time { return r.start }

// DurationMinutes returns the length of the range.
func (r TimeRange) DurationMinutes() int { return r.durationMinutes }

// End returns the first instant after the range.
func (r TimeRange) End() time.Time {
	return r.start.Add(time.Duration(r.durationMinutes) * time.Minute)
}

// Equal reports whether both ranges start at the same instant and have the same length.
func (r TimeRange) Equal(other TimeRange) bool {
	return r.start.Equal(other.start) && r.durationMinutes == other.durationMinutes
}

// Overlaps reports whether the ranges share an instant. Adjacent ranges do not overlap,
// which matches the `[)` bounds of the database constraint.
func (r TimeRange) Overlaps(other TimeRange) bool {
	return r.start.Before(other.End()) && other.start.Before(r.End())
}
