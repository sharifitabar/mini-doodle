package postgres

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// calendarDirectory finds the calendar of a user.
type calendarDirectory struct {
	tx pgx.Tx
}

var _ application.CalendarDirectory = calendarDirectory{}

func (d calendarDirectory) CalendarFor(ctx context.Context, user domain.UserID) (domain.CalendarID, bool, error) {
	var id uuid.UUID
	err := d.tx.QueryRow(ctx, "SELECT id FROM calendars WHERE user_id = $1", user.UUID()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CalendarID{}, false, nil
	}
	if err != nil {
		return domain.CalendarID{}, false, err
	}
	return domain.CalendarID(id), true, nil
}
