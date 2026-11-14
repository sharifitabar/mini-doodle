package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// More SQLSTATE codes. See unit_of_work.go for the codes of a concurrent abort.
const (
	sqlStateForeignKeyViolation = "23503"
	sqlStateUniqueViolation     = "23505"
	sqlStateCheckViolation      = "23514"
)

// meetingRepository stores meetings and their participants. The UNIQUE (slot_id) constraint is the
// last guard against a double booking.
type meetingRepository struct {
	tx pgx.Tx
}

var _ application.MeetingRepository = meetingRepository{}

func (r meetingRepository) Insert(ctx context.Context, meeting *domain.Meeting) error {
	batch := &pgx.Batch{}
	batch.Queue(`
		INSERT INTO meetings (id, slot_id, title, description, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		meeting.ID().UUID(), meeting.SlotID().UUID(), meeting.Title(), nullIfEmpty(meeting.Description()),
		meeting.CreatedAt(), meeting.UpdatedAt())
	for position, p := range meeting.Participants() {
		batch.Queue(`
			INSERT INTO meeting_participants (meeting_id, position, name, email)
			VALUES ($1, $2, $3, $4)`,
			meeting.ID().UUID(), int16(position), nullIfEmpty(p.Name()), nullIfEmpty(p.Email()))
	}

	results := r.tx.SendBatch(ctx, batch)
	for i := 0; i < batch.Len(); i++ {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return mapMeetingWriteError(err)
		}
	}
	return mapMeetingWriteError(results.Close())
}

func (r meetingRepository) Delete(ctx context.Context, meeting *domain.Meeting) error {
	// ON DELETE CASCADE removes the participants.
	_, err := r.tx.Exec(ctx, "DELETE FROM meetings WHERE id = $1", meeting.ID().UUID())
	return err
}

// loadMeeting returns the meeting of a slot, or nil when the slot holds none.
func loadMeeting(ctx context.Context, tx pgx.Tx, slotID domain.SlotID) (*domain.Meeting, error) {
	var (
		id                   uuid.UUID
		title                string
		description          *string
		createdAt, updatedAt time.Time
	)
	err := tx.QueryRow(ctx,
		"SELECT id, title, description, created_at, updated_at FROM meetings WHERE slot_id = $1",
		slotID.UUID()).Scan(&id, &title, &description, &createdAt, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	rows, err := tx.Query(ctx,
		"SELECT name, email FROM meeting_participants WHERE meeting_id = $1 ORDER BY position", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var participants []domain.Participant
	for rows.Next() {
		var name, email *string
		if err := rows.Scan(&name, &email); err != nil {
			return nil, err
		}
		participants = append(participants, domain.RestoreParticipant(valueOrEmpty(name), valueOrEmpty(email)))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return domain.RestoreMeeting(
		domain.MeetingID(id), slotID, title, valueOrEmpty(description), participants,
		createdAt.UTC(), updatedAt.UTC(),
	), nil
}

// mapMeetingWriteError turns a violated meeting constraint into a domain error.
func mapMeetingWriteError(err error) error {
	code, ok := sqlState(err)
	if !ok {
		return err
	}
	switch code {
	case sqlStateUniqueViolation:
		return domain.WrapError(domain.KindMeetingConflict, "Slot is not available for booking", err)
	case sqlStateCheckViolation:
		return domain.WrapError(domain.KindInvalidMeeting, "Meeting violates a stored rule", err)
	default:
		return err
	}
}

func nullIfEmpty(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
