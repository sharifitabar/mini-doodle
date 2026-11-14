package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

var (
	now      = time.Date(2030, 12, 1, 8, 0, 0, 0, time.UTC)
	limits   = domain.SlotLimits{MaxDurationMinutes: 1440}
	calendar = domain.CalendarID(uuid.MustParse("11111111-1111-1111-1111-111111111112"))
)

func newSlot(t *testing.T) *domain.TimeSlot {
	t.Helper()
	slot, err := domain.NewTimeSlot(calendar, domain.NewTimeRange(base, 30), now, limits)
	if err != nil {
		t.Fatalf("NewTimeSlot: %v", err)
	}
	return slot
}

func wantKind(t *testing.T, err error, want domain.Kind) {
	t.Helper()
	got, ok := domain.KindOf(err)
	if !ok || got != want {
		t.Fatalf("error kind = %v (domain error %v), want %v; err = %v", got, ok, want, err)
	}
}

func TestNewTimeSlotStartsFree(t *testing.T) {
	slot := newSlot(t)

	if slot.Status() != domain.SlotFree {
		t.Errorf("status = %s, want FREE", slot.Status())
	}
	if !slot.CreatedAt().Equal(now) || !slot.UpdatedAt().Equal(now) {
		t.Errorf("createdAt = %v, updatedAt = %v, want %v", slot.CreatedAt(), slot.UpdatedAt(), now)
	}
	if slot.CalendarID() != calendar {
		t.Errorf("calendar = %v", slot.CalendarID())
	}
}

func TestNewTimeSlotRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name  string
		start time.Time
		mins  int
	}{
		{"zero duration", base, 0},
		{"negative duration", base, -5},
		{"duration above limit", base, 1441},
		{"start in the past", now.Add(-time.Minute), 30},
		{"start equals now", now, 30},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := domain.NewTimeSlot(calendar, domain.NewTimeRange(c.start, c.mins), now, limits)
			wantKind(t, err, domain.KindInvalidSlot)
		})
	}
}

func TestNewTimeSlotAcceptsLimitDuration(t *testing.T) {
	for _, mins := range []int{1, 1440} {
		if _, err := domain.NewTimeSlot(calendar, domain.NewTimeRange(base, mins), now, limits); err != nil {
			t.Errorf("duration %d: %v", mins, err)
		}
	}
}

func TestChangeStatus(t *testing.T) {
	slot := newSlot(t)
	later := now.Add(time.Hour)

	slot.ChangeStatus(domain.SlotBusy, later)
	if slot.Status() != domain.SlotBusy || !slot.UpdatedAt().Equal(later) {
		t.Errorf("status = %s, updatedAt = %v", slot.Status(), slot.UpdatedAt())
	}

	slot.ChangeStatus(domain.SlotBusy, later.Add(time.Hour))
	if !slot.UpdatedAt().Equal(later) {
		t.Errorf("same status must keep updatedAt, got %v", slot.UpdatedAt())
	}
}

func TestRescheduleChangesStartAndDuration(t *testing.T) {
	slot := newSlot(t)
	later := now.Add(time.Hour)
	start := base.Add(2 * time.Hour)
	mins := 45

	if err := slot.Reschedule(&start, &mins, later, limits); err != nil {
		t.Fatalf("Reschedule: %v", err)
	}
	if !slot.TimeRange().Start().Equal(start) || slot.TimeRange().DurationMinutes() != 45 {
		t.Errorf("range = %+v", slot.TimeRange())
	}
	if !slot.UpdatedAt().Equal(later) {
		t.Errorf("updatedAt = %v, want %v", slot.UpdatedAt(), later)
	}
}

func TestRescheduleKeepsOmittedValues(t *testing.T) {
	slot := newSlot(t)
	mins := 90

	if err := slot.Reschedule(nil, &mins, now.Add(time.Hour), limits); err != nil {
		t.Fatalf("Reschedule: %v", err)
	}
	if !slot.TimeRange().Start().Equal(base) {
		t.Errorf("start changed to %v", slot.TimeRange().Start())
	}
}

func TestRescheduleWithEqualValuesChangesNothing(t *testing.T) {
	slot := newSlot(t)
	start, mins := base, 30

	if err := slot.Reschedule(&start, &mins, now.Add(time.Hour), limits); err != nil {
		t.Fatalf("Reschedule: %v", err)
	}
	if !slot.UpdatedAt().Equal(now) {
		t.Errorf("updatedAt = %v, want unchanged %v", slot.UpdatedAt(), now)
	}
}

func TestRescheduleRejectsInvalidValues(t *testing.T) {
	past := now.Add(-time.Hour)
	tooLong := 1441
	slot := newSlot(t)

	wantKind(t, slot.Reschedule(&past, nil, now, limits), domain.KindInvalidSlot)
	wantKind(t, slot.Reschedule(nil, &tooLong, now, limits), domain.KindInvalidSlot)
	if !slot.TimeRange().Start().Equal(base) || slot.TimeRange().DurationMinutes() != 30 {
		t.Errorf("a rejected change must keep the range, got %+v", slot.TimeRange())
	}
}

func TestParseSlotStatus(t *testing.T) {
	for _, in := range []string{"FREE", "BUSY"} {
		if _, ok := domain.ParseSlotStatus(in); !ok {
			t.Errorf("%s must parse", in)
		}
	}
	for _, in := range []string{"", "free", "OTHER"} {
		if _, ok := domain.ParseSlotStatus(in); ok {
			t.Errorf("%q must not parse", in)
		}
	}
}

func TestKindOfFindsWrappedDomainError(t *testing.T) {
	cause := errors.New("boom")
	err := domain.WrapError(domain.KindSlotContention, "retry", cause)

	if !errors.Is(err, cause) {
		t.Error("the cause must stay reachable")
	}
	wantKind(t, err, domain.KindSlotContention)
	if _, ok := domain.KindOf(cause); ok {
		t.Error("a plain error has no kind")
	}
}
