package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

const slotColumns = "id, calendar_id, start_at, duration_minutes, status, created_at, updated_at"

// slotRepository stores slots in the time_slots table. The ex_slot_no_overlap constraint rejects
// an overlap that two concurrent transactions create together.
type slotRepository struct {
	tx pgx.Tx
}

var _ application.SlotRepository = slotRepository{}

func (r slotRepository) Insert(ctx context.Context, slot *domain.TimeSlot) error {
	_, err := r.tx.Exec(ctx, `
		INSERT INTO time_slots (id, calendar_id, start_at, duration_minutes, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		slot.ID().UUID(), slot.CalendarID().UUID(), slot.TimeRange().Start(),
		slot.TimeRange().DurationMinutes(), string(slot.Status()), slot.CreatedAt(), slot.UpdatedAt())
	return mapWriteError(err)
}

func (r slotRepository) Get(
	ctx context.Context, id domain.SlotID, calendarID domain.CalendarID, forUpdate bool,
) (*domain.TimeSlot, bool, error) {
	query := "SELECT " + slotColumns + " FROM time_slots WHERE id = $1 AND calendar_id = $2"
	if forUpdate {
		query += " FOR UPDATE"
	}
	slot, err := scanSlot(r.tx.QueryRow(ctx, query, id.UUID(), calendarID.UUID()))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	// With forUpdate the slot row is locked now. The meeting loads after the lock, so a writer
	// sees the slot and its meeting in one state. New write paths must keep this order.
	meeting, err := loadMeeting(ctx, r.tx, slot.ID())
	if err != nil {
		return nil, false, err
	}
	slot.AttachMeeting(meeting)
	return slot, true, nil
}

func (r slotRepository) Update(ctx context.Context, slot *domain.TimeSlot) error {
	_, err := r.tx.Exec(ctx, `
		UPDATE time_slots
		   SET start_at = $1, duration_minutes = $2, status = $3, updated_at = $4
		 WHERE id = $5 AND calendar_id = $6`,
		slot.TimeRange().Start(), slot.TimeRange().DurationMinutes(), string(slot.Status()),
		slot.UpdatedAt(), slot.ID().UUID(), slot.CalendarID().UUID())
	return mapWriteError(err)
}

func (r slotRepository) Delete(ctx context.Context, id domain.SlotID, calendarID domain.CalendarID) error {
	_, err := r.tx.Exec(ctx, "DELETE FROM time_slots WHERE id = $1 AND calendar_id = $2",
		id.UUID(), calendarID.UUID())
	if code, ok := sqlState(err); ok && code == sqlStateForeignKeyViolation {
		// A meeting references the slot (ON DELETE RESTRICT). The service checks first.
		// This is the backstop.
		return domain.WrapError(domain.KindMeetingConflict,
			"Slot has a meeting; cancel it before deleting the slot", err)
	}
	return err
}

func (r slotRepository) Overlaps(
	ctx context.Context, calendarID domain.CalendarID, tr domain.TimeRange, exclude *domain.SlotID,
) (bool, error) {
	excluded := uuid.Nil
	if exclude != nil {
		excluded = exclude.UUID()
	}
	var overlaps bool
	err := r.tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM time_slots
			 WHERE calendar_id = $1
			   AND id <> $2
			   AND slot_range && tstzrange($3, $4, '[)'))`,
		calendarID.UUID(), excluded, tr.Start(), tr.End()).Scan(&overlaps)
	return overlaps, err
}

func (r slotRepository) Search(ctx context.Context, filter application.SlotFilter) ([]*domain.TimeSlot, error) {
	where, args := filterClause(filter)
	query := fmt.Sprintf("SELECT %s FROM time_slots WHERE %s ORDER BY start_at, id LIMIT $%d OFFSET $%d",
		slotColumns, where, len(args)+1, len(args)+2)
	args = append(args, filter.Limit, filter.Offset)

	rows, err := r.tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	slots := make([]*domain.TimeSlot, 0, filter.Limit)
	for rows.Next() {
		slot, err := scanSlot(rows)
		if err != nil {
			return nil, err
		}
		slots = append(slots, slot)
	}
	return slots, rows.Err()
}

func (r slotRepository) Count(ctx context.Context, filter application.SlotFilter) (int, error) {
	where, args := filterClause(filter)
	var total int
	err := r.tx.QueryRow(ctx, "SELECT count(*) FROM time_slots WHERE "+where, args...).Scan(&total)
	return total, err
}

// filterClause builds the WHERE clause and its arguments. A missing from or to bound leaves that
// side of the range open.
func filterClause(filter application.SlotFilter) (string, []any) {
	clauses := []string{"calendar_id = $1"}
	args := []any{filter.CalendarID.UUID()}

	if filter.From != nil || filter.To != nil {
		args = append(args, filter.From, filter.To)
		clauses = append(clauses, fmt.Sprintf("slot_range && tstzrange($%d, $%d, '[)')", len(args)-1, len(args)))
	}
	if filter.Status != nil {
		args = append(args, string(*filter.Status))
		clauses = append(clauses, fmt.Sprintf("status = $%d", len(args)))
	}
	return strings.Join(clauses, " AND "), args
}

func scanSlot(row pgx.Row) (*domain.TimeSlot, error) {
	var (
		id, calendarID      uuid.UUID
		start, created, upd time.Time
		minutes             int
		statusText          string
	)
	if err := row.Scan(&id, &calendarID, &start, &minutes, &statusText, &created, &upd); err != nil {
		return nil, err
	}
	status, ok := domain.ParseSlotStatus(statusText)
	if !ok {
		return nil, fmt.Errorf("slot %s has unknown status %q", id, statusText)
	}
	return domain.RestoreTimeSlot(
		domain.SlotID(id), domain.CalendarID(calendarID),
		domain.NewTimeRange(start, minutes), status, created.UTC(), upd.UTC(),
	), nil
}

// mapWriteError turns an exclusion violation into an overlap error.
func mapWriteError(err error) error {
	if code, ok := sqlState(err); ok && code == sqlStateExclusionViolation {
		return domain.WrapError(domain.KindSlotOverlap, "The slot overlaps another slot in this calendar", err)
	}
	return err
}
