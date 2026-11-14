package domain_test

import (
	"testing"
	"time"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

func attendees(t *testing.T) []domain.Participant {
	t.Helper()
	return []domain.Participant{participant(t, "Ada", "ada@example.com")}
}

func TestBookMakesTheSlotBusy(t *testing.T) {
	slot := newSlot(t)
	later := now.Add(time.Hour)

	meeting, err := slot.Book("Sprint planning", "", attendees(t), later)
	if err != nil {
		t.Fatalf("Book: %v", err)
	}

	if slot.Status() != domain.SlotBusy || !slot.UpdatedAt().Equal(later) {
		t.Errorf("status = %s, updatedAt = %v", slot.Status(), slot.UpdatedAt())
	}
	if slot.Meeting() != meeting || meeting.SlotID() != slot.ID() {
		t.Error("the slot must hold the new meeting")
	}
}

func TestBookRejectsASlotThatIsNotFree(t *testing.T) {
	busy := newSlot(t)
	busy.ChangeStatus(domain.SlotBusy, now)
	_, err := busy.Book("Title", "", attendees(t), now)
	wantKind(t, err, domain.KindMeetingConflict)

	booked := newSlot(t)
	if _, err := booked.Book("First", "", attendees(t), now); err != nil {
		t.Fatal(err)
	}
	_, err = booked.Book("Second", "", attendees(t), now)
	wantKind(t, err, domain.KindMeetingConflict)
	if booked.Meeting().Title() != "First" {
		t.Error("a rejected booking must keep the first meeting")
	}
}

func TestBookRejectsASlotThatStartedAlready(t *testing.T) {
	slot := newSlot(t)

	_, err := slot.Book("Title", "", attendees(t), base.Add(time.Minute))

	wantKind(t, err, domain.KindInvalidSlot)
	if slot.Status() != domain.SlotFree || slot.Meeting() != nil {
		t.Error("a rejected booking must not change the slot")
	}
}

func TestBookRejectsAnInvalidMeetingWithoutChangingTheSlot(t *testing.T) {
	slot := newSlot(t)

	_, err := slot.Book("  ", "", attendees(t), now)

	wantKind(t, err, domain.KindInvalidMeeting)
	if slot.Status() != domain.SlotFree || slot.Meeting() != nil || !slot.UpdatedAt().Equal(now) {
		t.Errorf("a rejected booking must not change the slot: %s, %v, %v", slot.Status(), slot.Meeting(), slot.UpdatedAt())
	}
}

func TestCancelMeetingFreesTheSlot(t *testing.T) {
	slot := newSlot(t)
	booked, err := slot.Book("Title", "", attendees(t), now)
	if err != nil {
		t.Fatal(err)
	}
	later := now.Add(2 * time.Hour)

	cancelled, err := slot.CancelMeeting(later)
	if err != nil {
		t.Fatalf("CancelMeeting: %v", err)
	}

	if cancelled != booked || slot.Meeting() != nil || slot.Status() != domain.SlotFree || !slot.UpdatedAt().Equal(later) {
		t.Errorf("cancelled = %v, meeting = %v, status = %s, updatedAt = %v",
			cancelled, slot.Meeting(), slot.Status(), slot.UpdatedAt())
	}
	if _, err := slot.Book("Again", "", attendees(t), later); err != nil {
		t.Errorf("a freed slot must accept a new booking: %v", err)
	}
}

func TestCancelMeetingNeedsAMeeting(t *testing.T) {
	_, err := newSlot(t).CancelMeeting(now)

	wantKind(t, err, domain.KindMeetingNotFound)
}

func TestRequireMeeting(t *testing.T) {
	slot := newSlot(t)
	_, err := slot.RequireMeeting()
	wantKind(t, err, domain.KindMeetingNotFound)

	booked, err := slot.Book("Title", "", attendees(t), now)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := slot.RequireMeeting(); err != nil || got != booked {
		t.Errorf("RequireMeeting = %v, %v", got, err)
	}
}

func TestASlotWithAMeetingIsNeitherEditableNorDeletable(t *testing.T) {
	slot := newSlot(t)
	if err := slot.EnsureEditable(); err != nil {
		t.Errorf("a slot without a meeting is editable: %v", err)
	}
	if err := slot.EnsureDeletable(); err != nil {
		t.Errorf("a slot without a meeting is deletable: %v", err)
	}

	if _, err := slot.Book("Title", "", attendees(t), now); err != nil {
		t.Fatal(err)
	}
	wantKind(t, slot.EnsureEditable(), domain.KindMeetingConflict)
	wantKind(t, slot.EnsureDeletable(), domain.KindMeetingConflict)
}
