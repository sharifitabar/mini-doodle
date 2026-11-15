package application

import (
	"context"
	"fmt"
	"time"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// ListQuery holds the filters and the page of a slot list.
type ListQuery struct {
	From   *time.Time
	To     *time.Time
	Status *domain.SlotStatus
	Limit  int
	Offset int
}

// SlotPage is one page of slots and the number of all slots that match the filter.
type SlotPage struct {
	Items []*domain.TimeSlot
	Total int
}

// SlotUpdate holds the changes of a slot. A nil field stays unchanged.
type SlotUpdate struct {
	Start           *time.Time
	DurationMinutes *int
	Status          *domain.SlotStatus
}

// SlotService holds the use cases for time slots. Each use case resolves the calendar of the
// caller first.
type SlotService struct {
	uow     UnitOfWork
	clock   Clock
	limits  domain.SlotLimits
	metrics Metrics
}

// NewSlotService returns a service that uses the given collaborators.
func NewSlotService(uow UnitOfWork, clock Clock, limits domain.SlotLimits, metrics Metrics) *SlotService {
	return &SlotService{uow: uow, clock: clock, limits: limits, metrics: metrics}
}

// observe records the duration of an operation. Call it with defer and time.Now() as the start.
func (s *SlotService) observe(op Operation, start time.Time) {
	s.metrics.Observe(op, time.Since(start))
}

// CreateSlot creates a FREE slot in the calendar of the caller.
func (s *SlotService) CreateSlot(
	ctx context.Context, caller domain.UserID, start time.Time, durationMinutes int,
) (*domain.TimeSlot, error) {
	defer s.observe(OpSlotCreate, time.Now())
	var created *domain.TimeSlot
	err := s.uow.Do(ctx, func(ctx context.Context, tx Session) error {
		calendarID, err := calendarOf(ctx, tx.Calendars, caller)
		if err != nil {
			return err
		}
		slot, err := domain.NewTimeSlot(
			calendarID, domain.NewTimeRange(start, durationMinutes), s.clock.Now(), s.limits)
		if err != nil {
			return err
		}
		if err := rejectOverlap(ctx, tx, calendarID, slot.TimeRange(), nil); err != nil {
			return err
		}
		if err := tx.Slots.Insert(ctx, slot); err != nil {
			return err
		}
		if err := saveEvents(ctx, tx, slot); err != nil {
			return err
		}
		created = slot
		return nil
	})
	if err == nil {
		s.metrics.SlotCreated()
	}
	return created, err
}

// GetSlot returns one slot of the caller.
func (s *SlotService) GetSlot(ctx context.Context, caller domain.UserID, id domain.SlotID) (*domain.TimeSlot, error) {
	var found *domain.TimeSlot
	err := s.uow.View(ctx, func(ctx context.Context, tx Session) error {
		calendarID, err := calendarOf(ctx, tx.Calendars, caller)
		if err != nil {
			return err
		}
		found, err = requireSlot(ctx, tx, id, calendarID, false)
		return err
	})
	return found, err
}

// ListSlots returns a page of the slots of the caller, ordered by start time.
func (s *SlotService) ListSlots(ctx context.Context, caller domain.UserID, q ListQuery) (SlotPage, error) {
	defer s.observe(OpSlotList, time.Now())
	if q.From != nil && q.To != nil && !q.To.After(*q.From) {
		return SlotPage{}, domain.NewError(domain.KindInvalidTimeFrame, "to must be after from")
	}
	var page SlotPage
	err := s.uow.View(ctx, func(ctx context.Context, tx Session) error {
		calendarID, err := calendarOf(ctx, tx.Calendars, caller)
		if err != nil {
			return err
		}
		filter := SlotFilter{
			CalendarID: calendarID, From: q.From, To: q.To, Status: q.Status, Limit: q.Limit, Offset: q.Offset,
		}
		if page.Items, err = tx.Slots.Search(ctx, filter); err != nil {
			return err
		}
		page.Total, err = tx.Slots.Count(ctx, filter)
		return err
	})
	return page, err
}

// UpdateSlot changes the time, the duration, and/or the status of a slot.
func (s *SlotService) UpdateSlot(
	ctx context.Context, caller domain.UserID, id domain.SlotID, change SlotUpdate,
) (*domain.TimeSlot, error) {
	var updated *domain.TimeSlot
	err := s.uow.Do(ctx, func(ctx context.Context, tx Session) error {
		calendarID, err := calendarOf(ctx, tx.Calendars, caller)
		if err != nil {
			return err
		}
		slot, err := requireSlot(ctx, tx, id, calendarID, true)
		if err != nil {
			return err
		}
		if err := slot.EnsureEditable(); err != nil {
			return err
		}
		now := s.clock.Now()
		if change.Start != nil || change.DurationMinutes != nil {
			if err := slot.Reschedule(change.Start, change.DurationMinutes, now, s.limits); err != nil {
				return err
			}
			if err := rejectOverlap(ctx, tx, calendarID, slot.TimeRange(), &id); err != nil {
				return err
			}
		}
		if change.Status != nil {
			slot.ChangeStatus(*change.Status, now)
		}
		if err := tx.Slots.Update(ctx, slot); err != nil {
			return err
		}
		if err := saveEvents(ctx, tx, slot); err != nil {
			return err
		}
		updated = slot
		return nil
	})
	if err == nil {
		s.metrics.SlotUpdated()
	}
	return updated, err
}

// DeleteSlot removes a slot of the caller.
func (s *SlotService) DeleteSlot(ctx context.Context, caller domain.UserID, id domain.SlotID) error {
	err := s.uow.Do(ctx, func(ctx context.Context, tx Session) error {
		calendarID, err := calendarOf(ctx, tx.Calendars, caller)
		if err != nil {
			return err
		}
		slot, err := requireSlot(ctx, tx, id, calendarID, true)
		if err != nil {
			return err
		}
		if err := slot.EnsureDeletable(); err != nil {
			return err
		}
		slot.RecordDeletion(s.clock.Now())
		if err := tx.Slots.Delete(ctx, slot.ID(), calendarID); err != nil {
			return err
		}
		return saveEvents(ctx, tx, slot)
	})
	if err == nil {
		s.metrics.SlotDeleted()
	}
	return err
}

// BookMeeting holds the details of a meeting to book.
type BookMeeting struct {
	Title        string
	Description  string // an empty value means "none"
	Participants []domain.Participant
}

// BookMeeting books a meeting on a free slot of the caller. The slot becomes BUSY.
// It locks the slot row before it loads the meeting, so concurrent writes see one state.
func (s *SlotService) BookMeeting(
	ctx context.Context, caller domain.UserID, id domain.SlotID, cmd BookMeeting,
) (*domain.TimeSlot, error) {
	defer s.observe(OpMeetingBook, time.Now())
	var booked *domain.TimeSlot
	err := s.uow.Do(ctx, func(ctx context.Context, tx Session) error {
		calendarID, err := calendarOf(ctx, tx.Calendars, caller)
		if err != nil {
			return err
		}
		slot, err := requireSlot(ctx, tx, id, calendarID, true)
		if err != nil {
			return err
		}
		meeting, err := slot.Book(cmd.Title, cmd.Description, cmd.Participants, s.clock.Now())
		if err != nil {
			return err
		}
		if err := tx.Slots.Update(ctx, slot); err != nil {
			return err
		}
		if err := tx.Meetings.Insert(ctx, meeting); err != nil {
			return err
		}
		if err := saveEvents(ctx, tx, slot); err != nil {
			return err
		}
		booked = slot
		return nil
	})
	if err == nil {
		s.metrics.MeetingBooked()
	}
	return booked, err
}

// GetMeeting returns the slot that holds a meeting. It fails when the slot holds none.
func (s *SlotService) GetMeeting(ctx context.Context, caller domain.UserID, id domain.SlotID) (*domain.TimeSlot, error) {
	defer s.observe(OpMeetingGet, time.Now())
	var found *domain.TimeSlot
	err := s.uow.View(ctx, func(ctx context.Context, tx Session) error {
		calendarID, err := calendarOf(ctx, tx.Calendars, caller)
		if err != nil {
			return err
		}
		slot, err := requireSlot(ctx, tx, id, calendarID, false)
		if err != nil {
			return err
		}
		if _, err := slot.RequireMeeting(); err != nil {
			return err
		}
		found = slot
		return nil
	})
	if err == nil {
		s.metrics.MeetingViewed()
	}
	return found, err
}

// CancelMeeting removes the meeting of a slot of the caller and returns the slot to FREE.
func (s *SlotService) CancelMeeting(ctx context.Context, caller domain.UserID, id domain.SlotID) error {
	defer s.observe(OpMeetingCancel, time.Now())
	err := s.uow.Do(ctx, func(ctx context.Context, tx Session) error {
		calendarID, err := calendarOf(ctx, tx.Calendars, caller)
		if err != nil {
			return err
		}
		slot, err := requireSlot(ctx, tx, id, calendarID, true)
		if err != nil {
			return err
		}
		meeting, err := slot.CancelMeeting(s.clock.Now())
		if err != nil {
			return err
		}
		if err := tx.Meetings.Delete(ctx, meeting); err != nil {
			return err
		}
		if err := tx.Slots.Update(ctx, slot); err != nil {
			return err
		}
		return saveEvents(ctx, tx, slot)
	})
	if err == nil {
		s.metrics.MeetingCancelled()
	}
	return err
}

// saveEvents writes the events of the change in the transaction of the change.
func saveEvents(ctx context.Context, tx Session, slot *domain.TimeSlot) error {
	return tx.Outbox.Append(ctx, slot.DrainEvents())
}

func calendarOf(ctx context.Context, calendars CalendarDirectory, caller domain.UserID) (domain.CalendarID, error) {
	calendarID, found, err := calendars.CalendarFor(ctx, caller)
	if err != nil {
		return domain.CalendarID{}, err
	}
	if !found {
		// An unknown caller never owns a calendar (FR-016).
		return domain.CalendarID{}, domain.NewError(domain.KindForbidden, fmt.Sprintf("Unknown caller: %s", caller))
	}
	return calendarID, nil
}

func requireSlot(
	ctx context.Context, tx Session, id domain.SlotID, calendarID domain.CalendarID, forUpdate bool,
) (*domain.TimeSlot, error) {
	slot, found, err := tx.Slots.Get(ctx, id, calendarID, forUpdate)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, domain.NewError(domain.KindSlotNotFound, fmt.Sprintf("Slot not found: %s", id))
	}
	return slot, nil
}

// rejectOverlap gives a clear error before the insert. The database exclusion constraint is the
// final guard against a concurrent overlap.
func rejectOverlap(
	ctx context.Context, tx Session, calendarID domain.CalendarID, r domain.TimeRange, exclude *domain.SlotID,
) error {
	overlaps, err := tx.Slots.Overlaps(ctx, calendarID, r, exclude)
	if err != nil {
		return err
	}
	if overlaps {
		return domain.NewError(domain.KindSlotOverlap, "The slot overlaps another slot in this calendar")
	}
	return nil
}
