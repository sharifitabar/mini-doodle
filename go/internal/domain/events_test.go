package domain_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// payloadOf returns the JSON document of the payload of an event.
func payloadOf(t *testing.T, event domain.CalendarEvent) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(event.Payload())
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("payload is not a JSON object: %v", err)
	}
	return out
}

func wantTypes(t *testing.T, events []domain.CalendarEvent, want ...domain.EventType) {
	t.Helper()
	var got []domain.EventType
	for _, e := range events {
		got = append(got, e.Type())
	}
	if len(got) != len(want) {
		t.Fatalf("event types = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event types = %v, want %v", got, want)
		}
	}
}

// drained returns a slot whose creation event the test has already read.
func drained(t *testing.T) *domain.TimeSlot {
	t.Helper()
	slot := newSlot(t)
	slot.DrainEvents()
	return slot
}

func TestNewTimeSlotRecordsASlotCreatedEvent(t *testing.T) {
	slot := newSlot(t)

	events := slot.DrainEvents()

	wantTypes(t, events, domain.EventSlotCreated)
	e := events[0]
	if e.AggregateID() != slot.ID() || e.CalendarID() != calendar || !e.OccurredAt().Equal(now) || e.EventID() == uuid.Nil {
		t.Errorf("envelope = %v, %v, %v, %v", e.AggregateID(), e.CalendarID(), e.OccurredAt(), e.EventID())
	}
	want := map[string]any{"start_at": "2031-01-01T09:00:00Z", "duration_minutes": float64(30), "status": "FREE"}
	if got := payloadOf(t, e); len(got) != 3 || got["start_at"] != want["start_at"] ||
		got["duration_minutes"] != want["duration_minutes"] || got["status"] != want["status"] {
		t.Errorf("payload = %v, want %v", got, want)
	}
}

func TestDrainEventsClearsTheEvents(t *testing.T) {
	slot := newSlot(t)

	if len(slot.DrainEvents()) != 1 {
		t.Fatal("the first call must return the creation event")
	}
	if events := slot.DrainEvents(); len(events) != 0 {
		t.Errorf("the second call returned %d events, want 0", len(events))
	}
}

func TestEveryEventHasItsOwnIdentifier(t *testing.T) {
	slot := newSlot(t)
	slot.ChangeStatus(domain.SlotBusy, now.Add(time.Minute))
	slot.RecordDeletion(now.Add(2 * time.Minute))

	seen := map[uuid.UUID]bool{}
	for _, e := range slot.DrainEvents() {
		if seen[e.EventID()] {
			t.Fatalf("event id %v appears twice", e.EventID())
		}
		seen[e.EventID()] = true
	}
	if len(seen) != 3 {
		t.Errorf("%d events, want 3", len(seen))
	}
}

func TestStatusChangeRecordsOneSlotUpdatedEvent(t *testing.T) {
	slot := drained(t)
	later := now.Add(time.Hour)

	slot.ChangeStatus(domain.SlotBusy, later)
	events := slot.DrainEvents()

	wantTypes(t, events, domain.EventSlotUpdated)
	got := payloadOf(t, events[0])
	if got["status"] != "BUSY" || got["changed"].([]any)[0] != "status" || len(got["changed"].([]any)) != 1 {
		t.Errorf("payload = %v", got)
	}
	if !events[0].OccurredAt().Equal(later) {
		t.Errorf("occurredAt = %v, want the time of the change %v", events[0].OccurredAt(), later)
	}
}

func TestRescheduleListsTheChangedFields(t *testing.T) {
	start := base.Add(2 * time.Hour)
	mins := 45
	cases := []struct {
		name  string
		start *time.Time
		mins  *int
		want  []string
	}{
		{"start only", &start, nil, []string{"start_at"}},
		{"duration only", nil, &mins, []string{"duration_minutes"}},
		{"both", &start, &mins, []string{"start_at", "duration_minutes"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			slot := drained(t)
			if err := slot.Reschedule(c.start, c.mins, now.Add(time.Hour), limits); err != nil {
				t.Fatal(err)
			}

			events := slot.DrainEvents()

			wantTypes(t, events, domain.EventSlotUpdated)
			changed := events[0].(domain.SlotUpdated).Changed()
			if strings.Join(changed, ",") != strings.Join(c.want, ",") {
				t.Errorf("changed = %v, want %v", changed, c.want)
			}
		})
	}
}

// One update that changes the time and the status gives one event, not two (FR-001).
func TestOneUpdateGivesOneEventForAllChangedFields(t *testing.T) {
	slot := drained(t)
	start, mins := base.Add(time.Hour), 90
	at := now.Add(time.Hour)

	if err := slot.Reschedule(&start, &mins, at, limits); err != nil {
		t.Fatal(err)
	}
	slot.ChangeStatus(domain.SlotBusy, at)
	events := slot.DrainEvents()

	wantTypes(t, events, domain.EventSlotUpdated)
	got := payloadOf(t, events[0])
	changed := got["changed"].([]any)
	if len(changed) != 3 || changed[0] != "start_at" || changed[1] != "duration_minutes" || changed[2] != "status" {
		t.Errorf("changed = %v, want [start_at duration_minutes status]", changed)
	}
	if got["status"] != "BUSY" || got["duration_minutes"] != float64(90) || got["start_at"] != "2031-01-01T10:00:00Z" {
		t.Errorf("the payload must hold the new values: %v", got)
	}
}

func TestAChangeThatChangesNothingRecordsNoEvent(t *testing.T) {
	slot := drained(t)
	sameStart, sameMinutes := base, 30

	slot.ChangeStatus(domain.SlotFree, now.Add(time.Hour)) // already FREE
	if err := slot.Reschedule(&sameStart, &sameMinutes, now.Add(time.Hour), limits); err != nil {
		t.Fatal(err)
	}

	if events := slot.DrainEvents(); len(events) != 0 {
		t.Errorf("recorded %d events for an update without a change", len(events))
	}
}

func TestARejectedRescheduleRecordsNoEvent(t *testing.T) {
	slot := drained(t)
	past := now.Add(-time.Hour)

	if err := slot.Reschedule(&past, nil, now, limits); err == nil {
		t.Fatal("want an error")
	}

	if events := slot.DrainEvents(); len(events) != 0 {
		t.Errorf("recorded %d events for a rejected change", len(events))
	}
}

func TestCreationAndUpdateKeepTheirOrder(t *testing.T) {
	slot := newSlot(t)
	slot.ChangeStatus(domain.SlotBusy, now.Add(time.Hour))

	wantTypes(t, slot.DrainEvents(), domain.EventSlotCreated, domain.EventSlotUpdated)
}

func TestBookingRecordsAMeetingBookedEventWithoutPersonalData(t *testing.T) {
	slot := drained(t)
	participants := []domain.Participant{
		participant(t, "Ada Lovelace", "ada@example.com"), participant(t, "", "guest@example.com"),
	}

	meeting, err := slot.Book("  Sprint planning ", "Kick off", participants, now)
	if err != nil {
		t.Fatal(err)
	}
	events := slot.DrainEvents()

	wantTypes(t, events, domain.EventMeetingBooked)
	got := payloadOf(t, events[0])
	if got["meeting_id"] != meeting.ID().String() || got["title"] != "Sprint planning" || got["participant_count"] != float64(2) {
		t.Errorf("payload = %v", got)
	}
	encoded, _ := json.Marshal(events[0].Payload())
	for _, secret := range []string{"Ada", "Lovelace", "ada@example.com", "guest@example.com", "Kick off"} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("the payload must not hold %q: %s", secret, encoded)
		}
	}
	if len(got) != 3 {
		t.Errorf("payload has %d fields, want 3: %v", len(got), got)
	}
}

func TestARejectedBookingRecordsNoEvent(t *testing.T) {
	slot := drained(t)
	if _, err := slot.Book("  ", "", attendees(t), now); err == nil {
		t.Fatal("want an error for a blank title")
	}
	slot.ChangeStatus(domain.SlotBusy, now)
	slot.DrainEvents()
	if _, err := slot.Book("Title", "", attendees(t), now); err == nil {
		t.Fatal("want an error for a BUSY slot")
	}

	if events := slot.DrainEvents(); len(events) != 0 {
		t.Errorf("recorded %d events for rejected bookings", len(events))
	}
}

func TestCancellationRecordsAMeetingCancelledEvent(t *testing.T) {
	slot := drained(t)
	meeting, err := slot.Book("Title", "", attendees(t), now)
	if err != nil {
		t.Fatal(err)
	}
	slot.DrainEvents()

	if _, err := slot.CancelMeeting(now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	events := slot.DrainEvents()

	wantTypes(t, events, domain.EventMeetingCancelled)
	got := payloadOf(t, events[0])
	if got["meeting_id"] != meeting.ID().String() || len(got) != 1 {
		t.Errorf("payload = %v", got)
	}
}

func TestCancellingWithoutAMeetingRecordsNoEvent(t *testing.T) {
	slot := drained(t)

	if _, err := slot.CancelMeeting(now); err == nil {
		t.Fatal("want an error")
	}

	if events := slot.DrainEvents(); len(events) != 0 {
		t.Errorf("recorded %d events", len(events))
	}
}

func TestDeletionRecordsTheLastValuesOfTheSlot(t *testing.T) {
	slot := drained(t)
	slot.ChangeStatus(domain.SlotBusy, now.Add(time.Hour))
	slot.DrainEvents()

	slot.RecordDeletion(now.Add(2 * time.Hour))
	events := slot.DrainEvents()

	wantTypes(t, events, domain.EventSlotDeleted)
	got := payloadOf(t, events[0])
	if got["status"] != "BUSY" || got["duration_minutes"] != float64(30) || got["start_at"] != "2031-01-01T09:00:00Z" || len(got) != 3 {
		t.Errorf("payload = %v", got)
	}
}

func TestARestoredSlotHasNoEvents(t *testing.T) {
	restored := domain.RestoreTimeSlot(
		domain.NewSlotID(), calendar, domain.NewTimeRange(base, 30), domain.SlotFree, now, now)

	if events := restored.DrainEvents(); len(events) != 0 {
		t.Errorf("a slot that the repository restores has %d events", len(events))
	}
}

func TestEventTypesMatchTheSchemaOfSpecification008(t *testing.T) {
	want := map[domain.EventType]string{
		domain.EventSlotCreated: "slot.created", domain.EventSlotUpdated: "slot.updated",
		domain.EventSlotDeleted: "slot.deleted", domain.EventMeetingBooked: "meeting.booked",
		domain.EventMeetingCancelled: "meeting.cancelled",
	}
	for got, text := range want {
		if string(got) != text {
			t.Errorf("%q, want %q", got, text)
		}
	}
	if domain.EventSchemaVersion != 1 || domain.AggregateTypeSlot != "slot" {
		t.Error("the schema version is 1 and the aggregate type is slot")
	}
}
