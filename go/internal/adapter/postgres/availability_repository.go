package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// availabilityRepository reads the slots that overlap a frame. It writes nothing.
type availabilityRepository struct {
	tx pgx.Tx
}

var _ application.AvailabilityRepository = availabilityRepository{}

func (r availabilityRepository) FindOccupancies(
	ctx context.Context, calendarID domain.CalendarID, frame domain.TimeFrame,
) ([]domain.Occupancy, error) {
	// The GiST index on slot_range serves the overlap predicate.
	rows, err := r.tx.Query(ctx, `
		SELECT s.start_at, s.duration_minutes, s.status, (m.id IS NOT NULL) AS holds_meeting
		  FROM time_slots s
		  LEFT JOIN meetings m ON m.slot_id = s.id
		 WHERE s.calendar_id = $1
		   AND s.slot_range && tstzrange($2, $3, '[)')
		 ORDER BY s.start_at, s.id`,
		calendarID.UUID(), frame.Start(), frame.End())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var occupancies []domain.Occupancy
	for rows.Next() {
		var (
			start        time.Time
			minutes      int
			status       string
			holdsMeeting bool
		)
		if err := rows.Scan(&start, &minutes, &status, &holdsMeeting); err != nil {
			return nil, err
		}
		occupancies = append(occupancies, domain.Occupancy{
			TimeRange: domain.NewTimeRange(start, minutes),
			Busy:      status == string(domain.SlotBusy) || holdsMeeting,
		})
	}
	return occupancies, rows.Err()
}
