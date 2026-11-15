package application

import (
	"context"
	"time"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// SlotFilter selects the slots of one calendar.
type SlotFilter struct {
	CalendarID domain.CalendarID
	From       *time.Time // include slots that overlap this instant or a later one
	To         *time.Time // exclude slots that start at or after this instant
	Status     *domain.SlotStatus
	Limit      int
	Offset     int
}

// SlotRepository stores time slots.
type SlotRepository interface {
	Insert(ctx context.Context, slot *domain.TimeSlot) error
	// Get returns the slot of the calendar. With forUpdate it locks the slot row until the
	// transaction ends. The second result is false when no such slot exists.
	Get(ctx context.Context, id domain.SlotID, calendarID domain.CalendarID, forUpdate bool) (*domain.TimeSlot, bool, error)
	Update(ctx context.Context, slot *domain.TimeSlot) error
	Delete(ctx context.Context, id domain.SlotID, calendarID domain.CalendarID) error
	// Overlaps reports whether another slot of the calendar overlaps the range.
	Overlaps(ctx context.Context, calendarID domain.CalendarID, r domain.TimeRange, exclude *domain.SlotID) (bool, error)
	Search(ctx context.Context, filter SlotFilter) ([]*domain.TimeSlot, error)
	Count(ctx context.Context, filter SlotFilter) (int, error)
}

// CalendarDirectory finds the calendar of a user.
type CalendarDirectory interface {
	// CalendarFor returns false when the user is unknown.
	CalendarFor(ctx context.Context, user domain.UserID) (domain.CalendarID, bool, error)
}

// MeetingRepository stores the meeting of a slot. The meeting is part of the TimeSlot aggregate,
// so only the use cases of the slot service call it.
type MeetingRepository interface {
	// Insert stores the meeting and its participants in order.
	Insert(ctx context.Context, meeting *domain.Meeting) error
	// Delete removes the meeting and its participants.
	Delete(ctx context.Context, meeting *domain.Meeting) error
}

// AvailabilityRepository reads the slots that overlap a time frame.
type AvailabilityRepository interface {
	// FindOccupancies returns the slots of the calendar that overlap the frame, in start order.
	// A slot is busy when it is marked BUSY or holds a meeting.
	FindOccupancies(ctx context.Context, calendarID domain.CalendarID, frame domain.TimeFrame) ([]domain.Occupancy, error)
}

// Session gives access to the repositories inside one transaction.
type Session struct {
	Slots        SlotRepository
	Meetings     MeetingRepository
	Availability AvailabilityRepository
	Calendars    CalendarDirectory
	Outbox       EventOutbox
}

// UnitOfWork runs a function in one transaction.
type UnitOfWork interface {
	// Do runs a read-write transaction. It commits when fn returns nil and rolls back otherwise.
	// It does not retry. A write that loses a race returns a domain.KindSlotContention error.
	Do(ctx context.Context, fn func(ctx context.Context, s Session) error) error
	// View runs a read-only transaction with one consistent snapshot.
	View(ctx context.Context, fn func(ctx context.Context, s Session) error) error
}

// Clock tells the current time.
type Clock interface {
	Now() time.Time
}
