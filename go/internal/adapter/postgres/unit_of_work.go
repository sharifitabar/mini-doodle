package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// SQLSTATE codes of a transaction that PostgreSQL aborts because of a concurrent transaction.
const (
	sqlStateDeadlock             = "40P01"
	sqlStateSerializationFailure = "40001"
	sqlStateExclusionViolation   = "23P01"
)

const rollbackTimeout = 5 * time.Second

// UnitOfWork runs each use case in one transaction on one pooled connection.
type UnitOfWork struct {
	pool *pgxpool.Pool
}

// NewUnitOfWork returns a unit of work that uses the pool.
func NewUnitOfWork(pool *pgxpool.Pool) *UnitOfWork {
	return &UnitOfWork{pool: pool}
}

// Do runs fn in a read-write transaction.
func (u *UnitOfWork) Do(ctx context.Context, fn func(ctx context.Context, s application.Session) error) error {
	return u.run(ctx, pgx.TxOptions{}, fn)
}

// View runs fn in a read-only transaction with a repeatable-read snapshot. A read of one
// aggregate and its children then sees one consistent state.
func (u *UnitOfWork) View(ctx context.Context, fn func(ctx context.Context, s application.Session) error) error {
	return u.run(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

// run starts the transaction. A deadlock or a serialization failure becomes a contention error.
// The transaction rolls back before the error leaves this function. It is not retried here:
// after a deadlock PostgreSQL aborts the transaction, so a retry inside it could never succeed.
func (u *UnitOfWork) run(
	ctx context.Context, opts pgx.TxOptions, fn func(ctx context.Context, s application.Session) error,
) error {
	tx, err := u.pool.BeginTx(ctx, opts)
	if err != nil {
		return mapContention(fmt.Errorf("begin transaction: %w", err))
	}

	session := application.Session{
		Slots:        slotRepository{tx: tx},
		Meetings:     meetingRepository{tx: tx},
		Availability: availabilityRepository{tx: tx},
		Calendars:    calendarDirectory{tx: tx},
		Outbox:       outboxRepository{tx: tx},
	}
	if err := fn(ctx, session); err != nil {
		rollback(ctx, tx)
		return mapContention(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapContention(fmt.Errorf("commit transaction: %w", err))
	}
	return nil
}

// rollback ends the transaction even when the request context is already canceled.
func rollback(ctx context.Context, tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
	defer cancel()
	_ = tx.Rollback(ctx)
}

// mapContention turns a PostgreSQL deadlock or serialization failure into a contention error.
// It returns every other error unchanged, and it keeps domain errors as they are.
func mapContention(err error) error {
	if _, isDomain := domain.KindOf(err); isDomain {
		return err
	}
	if code, ok := sqlState(err); ok && (code == sqlStateDeadlock || code == sqlStateSerializationFailure) {
		return domain.WrapError(domain.KindSlotContention,
			"Slot write conflicted with a concurrent write; send the request again", err)
	}
	return err
}

func sqlState(err error) (string, bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code, true
	}
	return "", false
}
