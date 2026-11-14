package domain

import (
	"fmt"
	"time"
)

// SlotStatus tells whether a slot can take a booking.
type SlotStatus string

// The slot statuses.
const (
	SlotFree SlotStatus = "FREE"
	SlotBusy SlotStatus = "BUSY"
)

// ParseSlotStatus converts text to a status. It reports false for an unknown value.
func ParseSlotStatus(value string) (SlotStatus, bool) {
	switch s := SlotStatus(value); s {
	case SlotFree, SlotBusy:
		return s, true
	default:
		return "", false
	}
}

// SlotLimits holds the configurable limits of a slot.
type SlotLimits struct {
	MaxDurationMinutes int
}

// DefaultMaxDurationMinutes is the default longest slot, one day.
const DefaultMaxDurationMinutes = 1440

func validate(r TimeRange, now time.Time, limits SlotLimits) error {
	if r.durationMinutes < 1 || r.durationMinutes > limits.MaxDurationMinutes {
		return NewError(KindInvalidSlot,
			fmt.Sprintf("durationMinutes must be between 1 and %d", limits.MaxDurationMinutes))
	}
	if !r.start.After(now) {
		return NewError(KindInvalidSlot, "startAt must be in the future")
	}
	return nil
}

// TimeSlot is the aggregate root: a free or busy block of time in one calendar.
type TimeSlot struct {
	id         SlotID
	calendarID CalendarID
	timeRange  TimeRange
	status     SlotStatus
	createdAt  time.Time
	updatedAt  time.Time
}

// NewTimeSlot creates a FREE slot after it checks the duration limit and the start time.
func NewTimeSlot(calendarID CalendarID, r TimeRange, now time.Time, limits SlotLimits) (*TimeSlot, error) {
	if err := validate(r, now, limits); err != nil {
		return nil, err
	}
	return &TimeSlot{
		id:         NewSlotID(),
		calendarID: calendarID,
		timeRange:  r,
		status:     SlotFree,
		createdAt:  now,
		updatedAt:  now,
	}, nil
}

// RestoreTimeSlot rebuilds a slot from stored data. It does not validate the data.
func RestoreTimeSlot(
	id SlotID, calendarID CalendarID, r TimeRange, status SlotStatus, createdAt, updatedAt time.Time,
) *TimeSlot {
	return &TimeSlot{
		id: id, calendarID: calendarID, timeRange: r, status: status,
		createdAt: createdAt, updatedAt: updatedAt,
	}
}

// ID returns the slot identifier.
func (s *TimeSlot) ID() SlotID { return s.id }

// CalendarID returns the calendar that owns the slot.
func (s *TimeSlot) CalendarID() CalendarID { return s.calendarID }

// TimeRange returns the time covered by the slot.
func (s *TimeSlot) TimeRange() TimeRange { return s.timeRange }

// Status returns the availability status.
func (s *TimeSlot) Status() SlotStatus { return s.status }

// CreatedAt returns the creation instant.
func (s *TimeSlot) CreatedAt() time.Time { return s.createdAt }

// UpdatedAt returns the instant of the last change.
func (s *TimeSlot) UpdatedAt() time.Time { return s.updatedAt }

// ChangeStatus sets the status. Setting the current status is a success that changes nothing,
// and it leaves updatedAt unchanged.
func (s *TimeSlot) ChangeStatus(status SlotStatus, now time.Time) {
	if status == s.status {
		return
	}
	s.status = status
	s.updatedAt = now
}

// Reschedule replaces the start and/or the duration. A nil value keeps the current value.
func (s *TimeSlot) Reschedule(start *time.Time, durationMinutes *int, now time.Time, limits SlotLimits) error {
	next := NewTimeRange(s.timeRange.start, s.timeRange.durationMinutes)
	if start != nil {
		next.start = start.UTC()
	}
	if durationMinutes != nil {
		next.durationMinutes = *durationMinutes
	}
	if err := validate(next, now, limits); err != nil {
		return err
	}
	if next.Equal(s.timeRange) {
		return nil
	}
	s.timeRange = next
	s.updatedAt = now
	return nil
}
