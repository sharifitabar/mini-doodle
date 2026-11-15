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
	meeting    *Meeting

	// The aggregate records one event for each real change. The caller of DrainEvents saves the
	// events in the transaction of the change (specification 008).
	events    []CalendarEvent
	changed   []string // the fields that an update changed, in order
	changedAt time.Time
}

// NewTimeSlot creates a FREE slot after it checks the duration limit and the start time.
// The slot records a SlotCreated event.
func NewTimeSlot(calendarID CalendarID, r TimeRange, now time.Time, limits SlotLimits) (*TimeSlot, error) {
	if err := validate(r, now, limits); err != nil {
		return nil, err
	}
	slot := &TimeSlot{
		id:         NewSlotID(),
		calendarID: calendarID,
		timeRange:  r,
		status:     SlotFree,
		createdAt:  now,
		updatedAt:  now,
	}
	slot.events = append(slot.events, SlotCreated{
		eventEnvelope: newEnvelope(calendarID, slot.id, now), facts: factsOf(slot),
	})
	return slot, nil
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

// Meeting returns the meeting on the slot, or nil.
func (s *TimeSlot) Meeting() *Meeting { return s.meeting }

// AttachMeeting sets the stored meeting when the repository rebuilds the slot.
// It does not change the status. Use Book to book a meeting.
func (s *TimeSlot) AttachMeeting(m *Meeting) { s.meeting = m }

// Book books a meeting on a free slot that holds none. The slot becomes BUSY.
func (s *TimeSlot) Book(title, description string, participants []Participant, now time.Time) (*Meeting, error) {
	if s.meeting != nil || s.status != SlotFree {
		return nil, NewError(KindMeetingConflict, "Slot is not available for booking")
	}
	if !s.timeRange.start.After(now) {
		return nil, NewError(KindInvalidSlot, "A slot that starts in the past cannot be booked")
	}
	meeting, err := NewMeeting(s.id, title, description, participants, now)
	if err != nil {
		return nil, err
	}
	s.meeting = meeting
	s.status = SlotBusy
	s.updatedAt = now
	s.events = append(s.events, MeetingBooked{
		eventEnvelope:    newEnvelope(s.calendarID, s.id, now),
		meetingID:        meeting.id,
		title:            meeting.title,
		participantCount: len(meeting.participants),
	})
	return meeting, nil
}

// RequireMeeting returns the meeting, or a not-found error when the slot holds none.
func (s *TimeSlot) RequireMeeting() (*Meeting, error) {
	if s.meeting == nil {
		return nil, NewError(KindMeetingNotFound, fmt.Sprintf("No meeting on slot %s", s.id))
	}
	return s.meeting, nil
}

// CancelMeeting removes the meeting and returns the slot to FREE. It returns the removed meeting.
func (s *TimeSlot) CancelMeeting(now time.Time) (*Meeting, error) {
	cancelled, err := s.RequireMeeting()
	if err != nil {
		return nil, err
	}
	s.meeting = nil
	s.status = SlotFree
	s.updatedAt = now
	s.events = append(s.events, MeetingCancelled{
		eventEnvelope: newEnvelope(s.calendarID, s.id, now), meetingID: cancelled.id,
	})
	return cancelled, nil
}

// EnsureEditable rejects a change of a slot that holds a meeting.
func (s *TimeSlot) EnsureEditable() error {
	if s.meeting != nil {
		return NewError(KindMeetingConflict, "Slot has a meeting; cancel it before updating the slot")
	}
	return nil
}

// EnsureDeletable rejects the deletion of a slot that holds a meeting.
func (s *TimeSlot) EnsureDeletable() error {
	if s.meeting != nil {
		return NewError(KindMeetingConflict, "Slot has a meeting; cancel it before deleting the slot")
	}
	return nil
}

// ChangeStatus sets the status. Setting the current status is a success that changes nothing,
// and it leaves updatedAt unchanged.
func (s *TimeSlot) ChangeStatus(status SlotStatus, now time.Time) {
	if status == s.status {
		return
	}
	s.status = status
	s.updatedAt = now
	s.markChanged("status", now)
}

// RecordDeletion records a SlotDeleted event with the last values of the slot. The caller removes
// the row in the same unit of work.
func (s *TimeSlot) RecordDeletion(now time.Time) {
	s.events = append(s.events, SlotDeleted{
		eventEnvelope: newEnvelope(s.calendarID, s.id, now), facts: factsOf(s),
	})
}

// DrainEvents returns the events of the changes since the last call and clears them. All fields
// that an update changed give one SlotUpdated event, which comes after the other events.
func (s *TimeSlot) DrainEvents() []CalendarEvent {
	events := s.events
	if len(s.changed) > 0 {
		events = append(events, SlotUpdated{
			eventEnvelope: newEnvelope(s.calendarID, s.id, s.changedAt),
			facts:         factsOf(s),
			changed:       append([]string(nil), s.changed...),
		})
	}
	s.events, s.changed, s.changedAt = nil, nil, time.Time{}
	return events
}

func (s *TimeSlot) markChanged(field string, at time.Time) {
	for _, name := range s.changed {
		if name == field {
			s.changedAt = at
			return
		}
	}
	s.changed = append(s.changed, field)
	s.changedAt = at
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
	if !next.start.Equal(s.timeRange.start) {
		s.markChanged("start_at", now)
	}
	if next.durationMinutes != s.timeRange.durationMinutes {
		s.markChanged("duration_minutes", now)
	}
	s.timeRange = next
	s.updatedAt = now
	return nil
}
