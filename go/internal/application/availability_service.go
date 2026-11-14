package application

import (
	"context"
	"time"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// AvailabilityService answers the availability query. It only reads.
type AvailabilityService struct {
	uow     UnitOfWork
	metrics Metrics
}

// NewAvailabilityService returns a service that reads through the unit of work.
func NewAvailabilityService(uow UnitOfWork, metrics Metrics) *AvailabilityService {
	return &AvailabilityService{uow: uow, metrics: metrics}
}

// GetAvailability returns the free, busy, and unallocated intervals of the calendar of the caller
// over the half-open frame [start, end).
func (s *AvailabilityService) GetAvailability(
	ctx context.Context, caller domain.UserID, start, end time.Time,
) (domain.TimeFrame, []domain.Interval, error) {
	defer func(begin time.Time) { s.metrics.Observe(OpAvailabilityQuery, time.Since(begin)) }(time.Now())
	// The frame is checked before the caller is resolved, as in the Java service.
	frame, err := domain.NewTimeFrame(start, end)
	if err != nil {
		return domain.TimeFrame{}, nil, err
	}

	var occupancies []domain.Occupancy
	err = s.uow.View(ctx, func(ctx context.Context, tx Session) error {
		calendarID, err := calendarOf(ctx, tx.Calendars, caller)
		if err != nil {
			return err
		}
		occupancies, err = tx.Availability.FindOccupancies(ctx, calendarID, frame)
		return err
	})
	if err != nil {
		return domain.TimeFrame{}, nil, err
	}
	s.metrics.AvailabilityQueried()
	return frame, domain.Calculate(frame, occupancies), nil
}
