package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/sharifitabar/mini-doodle/go/internal/adapter/postgres"
	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// Two transactions lock two slot rows in opposite order. PostgreSQL aborts one of them with a
// deadlock (SQLSTATE 40P01). The unit of work must roll that transaction back and report
// contention, and the other transaction must commit. This is the contract of ADR 0001.
func TestDeadlockBecomesContentionError(t *testing.T) {
	user := newUser(t)
	idA := domain.SlotID(uuid.MustParse(createSlot(t, user, 0, 30)["id"].(string)))
	idB := domain.SlotID(uuid.MustParse(createSlot(t, user, 60, 30)["id"].(string)))

	var calendar uuid.UUID
	if err := pool.QueryRow(context.Background(), "SELECT id FROM calendars WHERE user_id = $1", user).Scan(&calendar); err != nil {
		t.Fatal(err)
	}
	calendarID := domain.CalendarID(calendar)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	uow := postgres.NewUnitOfWork(pool)
	locked := make(chan struct{}, 2)
	proceed := make(chan struct{})
	lockInOrder := func(first, second domain.SlotID) error {
		return uow.Do(ctx, func(ctx context.Context, s application.Session) error {
			if _, _, err := s.Slots.Get(ctx, first, calendarID, true); err != nil {
				return err
			}
			locked <- struct{}{}
			<-proceed
			_, _, err := s.Slots.Get(ctx, second, calendarID, true)
			return err
		})
	}

	results := make(chan error, 2)
	go func() { results <- lockInOrder(idA, idB) }()
	go func() { results <- lockInOrder(idB, idA) }()
	<-locked
	<-locked
	close(proceed)

	first, second := <-results, <-results
	failed, succeeded := first, second
	if first == nil {
		failed, succeeded = second, first
	}

	if succeeded != nil {
		t.Errorf("one transaction must commit, got %v", succeeded)
	}
	kind, isDomain := domain.KindOf(failed)
	if !isDomain || kind != domain.KindSlotContention {
		t.Fatalf("the aborted transaction must report contention, got %v", failed)
	}
	var pgErr *pgconn.PgError
	if !errors.As(failed, &pgErr) || pgErr.Code != "40P01" {
		t.Errorf("the cause must be a deadlock (40P01), got %v", failed)
	}

	// The service still answers after the deadlock.
	if r := call(t, "GET", "/api/v1/slots", &user, nil); r.status != 200 {
		t.Errorf("list after the deadlock: %d %s", r.status, r.body)
	}
}
