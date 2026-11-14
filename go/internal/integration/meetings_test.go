package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

const validMeeting = `{"title":"  Sprint planning ","description":" Kick off ","participants":[{"name":"Ada Lovelace","email":"ada@example.com"},{"email":"guest@example.com"},{"name":"Bob"}]}`

func meetingPath(slot map[string]any) string {
	return "/api/v1/slots/" + slot["id"].(string) + "/meeting"
}

func slotStatus(t *testing.T, user uuid.UUID, slot map[string]any) string {
	t.Helper()
	r := call(t, http.MethodGet, "/api/v1/slots/"+slot["id"].(string), &user, nil)
	if r.status != http.StatusOK {
		t.Fatalf("get slot: %d %s", r.status, r.body)
	}
	return r.object(t)["status"].(string)
}

func countRows(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func TestMeetingLifecycle(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)

	booked := call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)
	if booked.status != http.StatusCreated {
		t.Fatalf("book: %d %s", booked.status, booked.body)
	}
	if want := server.URL + meetingPath(slot); booked.header.Get("Location") != want {
		t.Errorf("Location = %q, want %q", booked.header.Get("Location"), want)
	}
	meeting := booked.object(t)
	if meeting["slotId"] != slot["id"] || meeting["title"] != "Sprint planning" || meeting["description"] != "Kick off" {
		t.Errorf("meeting = %v", meeting)
	}
	if meeting["startAt"] != slot["startAt"] || meeting["endAt"] != slot["endAt"] {
		t.Errorf("the meeting must carry the time of its slot: %v", meeting)
	}
	want := []map[string]any{
		{"name": "Ada Lovelace", "email": "ada@example.com"}, {"email": "guest@example.com"}, {"name": "Bob"},
	}
	participants := meeting["participants"].([]any)
	if len(participants) != len(want) {
		t.Fatalf("participants = %v", participants)
	}
	for i, p := range participants {
		if fmt.Sprint(p) != fmt.Sprint(want[i]) {
			t.Errorf("participant %d = %v, want %v (order and omitted fields matter)", i, p, want[i])
		}
	}

	if got := slotStatus(t, user, slot); got != "BUSY" {
		t.Errorf("slot status after booking = %s, want BUSY", got)
	}

	got := call(t, http.MethodGet, meetingPath(slot), &user, nil)
	if got.status != http.StatusOK || fmt.Sprint(got.object(t)) != fmt.Sprint(meeting) {
		t.Errorf("get: %d %s", got.status, got.body)
	}

	if r := call(t, http.MethodDelete, meetingPath(slot), &user, nil); r.status != http.StatusNoContent {
		t.Fatalf("cancel: %d %s", r.status, r.body)
	}
	if got := slotStatus(t, user, slot); got != "FREE" {
		t.Errorf("slot status after cancel = %s, want FREE", got)
	}
	wantProblem(t, call(t, http.MethodGet, meetingPath(slot), &user, nil), http.StatusNotFound, "meeting-not-found")
	if n := countRows(t, "SELECT count(*) FROM meeting_participants WHERE meeting_id = $1", meeting["slotId"]); n != 0 {
		t.Errorf("%d participant rows remain", n)
	}

	if r := call(t, http.MethodPost, meetingPath(slot), &user, validMeeting); r.status != http.StatusCreated {
		t.Errorf("rebook after cancel: %d %s", r.status, r.body)
	}
}

func TestMeetingWithoutDescriptionReturnsNull(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)

	r := call(t, http.MethodPost, meetingPath(slot), &user, `{"title":"T","description":"   ","participants":[{"name":"A"}]}`)
	if r.status != http.StatusCreated {
		t.Fatalf("book: %d %s", r.status, r.body)
	}
	if value, present := r.object(t)["description"]; !present || value != nil {
		t.Errorf("description = %v (present %v), want null", value, present)
	}
}

func TestBookingIsRejected(t *testing.T) {
	user := newUser(t)

	t.Run("a slot that is already booked", func(t *testing.T) {
		slot := createSlot(t, user, 0, 30)
		call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)
		wantProblem(t, call(t, http.MethodPost, meetingPath(slot), &user, validMeeting),
			http.StatusConflict, "meeting-conflict")
		if got := call(t, http.MethodGet, meetingPath(slot), &user, nil).object(t)["title"]; got != "Sprint planning" {
			t.Errorf("the first meeting must stay, got %v", got)
		}
	})

	t.Run("a slot that is marked BUSY", func(t *testing.T) {
		slot := createSlot(t, user, 60, 30)
		call(t, http.MethodPatch, "/api/v1/slots/"+slot["id"].(string), &user, map[string]any{"status": "BUSY"})
		wantProblem(t, call(t, http.MethodPost, meetingPath(slot), &user, validMeeting),
			http.StatusConflict, "meeting-conflict")
	})

	t.Run("a blank title", func(t *testing.T) {
		slot := createSlot(t, user, 120, 30)
		r := call(t, http.MethodPost, meetingPath(slot), &user, `{"title":"   ","participants":[{"name":"A"}]}`)
		wantProblem(t, r, http.StatusBadRequest, "invalid-meeting")
		if got := slotStatus(t, user, slot); got != "FREE" {
			t.Errorf("a rejected booking must leave the slot FREE, got %s", got)
		}
	})

	t.Run("participants the domain refuses", func(t *testing.T) {
		slot := createSlot(t, user, 180, 30)
		for _, participant := range []string{`{}`, `{"name":" "}`, `{"email":"nope"}`} {
			r := call(t, http.MethodPost, meetingPath(slot), &user, `{"title":"T","participants":[`+participant+`]}`)
			wantProblem(t, r, http.StatusBadRequest, "invalid-meeting")
		}
	})

	t.Run("a request the contract refuses", func(t *testing.T) {
		slot := createSlot(t, user, 240, 30)
		for _, body := range []string{`{"participants":[{"name":"A"}]}`, `{"title":"T","participants":[]}`, `{`} {
			wantProblem(t, call(t, http.MethodPost, meetingPath(slot), &user, body), http.StatusBadRequest, "validation")
		}
	})

	t.Run("a slot that started already", func(t *testing.T) {
		var calendar uuid.UUID
		if err := pool.QueryRow(context.Background(), "SELECT id FROM calendars WHERE user_id = $1", user).Scan(&calendar); err != nil {
			t.Fatal(err)
		}
		past := uuid.New()
		if _, err := pool.Exec(context.Background(),
			"INSERT INTO time_slots (id, calendar_id, start_at, duration_minutes) VALUES ($1, $2, $3, 30)",
			past, calendar, time.Now().Add(-24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		r := call(t, http.MethodPost, "/api/v1/slots/"+past.String()+"/meeting", &user, validMeeting)
		wantProblem(t, r, http.StatusBadRequest, "invalid-slot")
	})
}

func TestMeetingCallerRules(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)

	ghost := uuid.New()
	other := newUser(t)
	for _, c := range []struct {
		method string
		body   any
	}{{http.MethodPost, validMeeting}, {http.MethodGet, nil}, {http.MethodDelete, nil}} {
		t.Run(c.method, func(t *testing.T) {
			wantProblem(t, call(t, c.method, meetingPath(slot), &ghost, c.body), http.StatusForbidden, "forbidden")
			wantProblem(t, call(t, c.method, meetingPath(slot), &other, c.body), http.StatusNotFound, "slot-not-found")
			unknown := "/api/v1/slots/" + uuid.NewString() + "/meeting"
			wantProblem(t, call(t, c.method, unknown, &user, c.body), http.StatusNotFound, "slot-not-found")
		})
	}
}

func TestMeetingCancelNeedsAMeeting(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)

	wantProblem(t, call(t, http.MethodDelete, meetingPath(slot), &user, nil), http.StatusNotFound, "meeting-not-found")
	wantProblem(t, call(t, http.MethodGet, meetingPath(slot), &user, nil), http.StatusNotFound, "meeting-not-found")
}

func TestSlotWithAMeetingCannotChangeOrBeDeleted(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	id := slot["id"].(string)
	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)

	for name, change := range map[string]map[string]any{
		"status":   {"status": "FREE"},
		"duration": {"durationMinutes": 60},
		"start":    {"startAt": at(600)},
	} {
		t.Run(name, func(t *testing.T) {
			wantProblem(t, call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, change),
				http.StatusConflict, "meeting-conflict")
		})
	}
	wantProblem(t, call(t, http.MethodDelete, "/api/v1/slots/"+id, &user, nil), http.StatusConflict, "meeting-conflict")

	got := call(t, http.MethodGet, "/api/v1/slots/"+id, &user, nil).object(t)
	if got["status"] != "BUSY" || got["startAt"] != slot["startAt"] || got["durationMinutes"] != float64(30) {
		t.Errorf("a rejected change must keep the slot, got %v", got)
	}

	// After the cancellation the slot accepts changes again.
	call(t, http.MethodDelete, meetingPath(slot), &user, nil)
	if r := call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"durationMinutes": 60}); r.status != http.StatusOK {
		t.Errorf("update after cancel: %d %s", r.status, r.body)
	}
	if r := call(t, http.MethodDelete, "/api/v1/slots/"+id, &user, nil); r.status != http.StatusNoContent {
		t.Errorf("delete after cancel: %d %s", r.status, r.body)
	}
}

func TestSlotListIsNotAffectedByMeetings(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)

	page := call(t, http.MethodGet, "/api/v1/slots?status=BUSY", &user, nil).object(t)
	if page["total"] != float64(1) {
		t.Errorf("page = %v", page)
	}
}

func TestConcurrentBookingsBookOnce(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)

	statuses := runParallel(t, 20, func(int) (int, error) {
		return send(http.MethodPost, meetingPath(slot), user, validMeeting)
	})

	if count(statuses, http.StatusCreated) != 1 {
		t.Errorf("booked %d times, want 1: %v", count(statuses, http.StatusCreated), statuses)
	}
	for _, s := range statuses {
		if s != http.StatusCreated && s != http.StatusConflict && s != http.StatusServiceUnavailable {
			t.Errorf("unexpected status %d in %v", s, statuses)
		}
	}
	if n := countRows(t, "SELECT count(*) FROM meetings WHERE slot_id = $1", slot["id"]); n != 1 {
		t.Errorf("%d meeting rows, want 1", n)
	}
	if n := countRows(t, `SELECT count(*) FROM meeting_participants p JOIN meetings m ON m.id = p.meeting_id WHERE m.slot_id = $1`, slot["id"]); n != 3 {
		t.Errorf("%d participant rows, want 3", n)
	}
}

func TestConcurrentCancelsCancelOnce(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)

	statuses := runParallel(t, 10, func(int) (int, error) { return send(http.MethodDelete, meetingPath(slot), user, "") })

	if count(statuses, http.StatusNoContent) != 1 || count(statuses, http.StatusNotFound) != 9 {
		t.Errorf("statuses = %v, want one 204 and nine 404", statuses)
	}
	if got := slotStatus(t, user, slot); got != "FREE" {
		t.Errorf("slot status = %s, want FREE", got)
	}
}

// A booking and a deletion of one slot run together. The row lock makes one of them win, and the
// loser sees the result: a booked slot cannot be deleted, and a deleted slot cannot be booked.
func TestBookingAndDeletionOfOneSlotDoNotBreakConsistency(t *testing.T) {
	user := newUser(t)

	for round := 0; round < 10; round++ {
		slot := createSlot(t, user, round*60, 30)
		id := slot["id"].(string)
		statuses := runParallel(t, 2, func(i int) (int, error) {
			if i == 0 {
				return send(http.MethodPost, meetingPath(slot), user, validMeeting)
			}
			return send(http.MethodDelete, "/api/v1/slots/"+id, user, "")
		})
		book, del := statuses[0], statuses[1]

		bookedFirst := book == http.StatusCreated && del == http.StatusConflict
		deletedFirst := book == http.StatusNotFound && del == http.StatusNoContent
		if !bookedFirst && !deletedFirst {
			t.Fatalf("round %d: book %d, delete %d: neither order is consistent", round, book, del)
		}
		slots := countRows(t, "SELECT count(*) FROM time_slots WHERE id = $1", id)
		meetings := countRows(t, "SELECT count(*) FROM meetings WHERE slot_id = $1", id)
		if bookedFirst && (slots != 1 || meetings != 1) || deletedFirst && (slots != 0 || meetings != 0) {
			t.Errorf("round %d: slots = %d, meetings = %d after book %d, delete %d", round, slots, meetings, book, del)
		}
	}
}

// A booking and a change of the same slot run together. The booking always succeeds. The change
// succeeds only when it runs first.
func TestBookingAndUpdateOfOneSlotDoNotBreakConsistency(t *testing.T) {
	user := newUser(t)

	for round := 0; round < 10; round++ {
		slot := createSlot(t, user, round*60, 30)
		id := slot["id"].(string)
		statuses := runParallel(t, 2, func(i int) (int, error) {
			if i == 0 {
				return send(http.MethodPost, meetingPath(slot), user, validMeeting)
			}
			return send(http.MethodPatch, "/api/v1/slots/"+id, user, `{"durationMinutes":45}`)
		})
		book, update := statuses[0], statuses[1]

		if book != http.StatusCreated || (update != http.StatusOK && update != http.StatusConflict) {
			t.Fatalf("round %d: book %d, update %d", round, book, update)
		}
		if got := slotStatus(t, user, slot); got != "BUSY" {
			t.Errorf("round %d: slot status = %s, want BUSY", round, got)
		}
		if n := countRows(t, "SELECT count(*) FROM meetings WHERE slot_id = $1", id); n != 1 {
			t.Errorf("round %d: %d meetings, want 1", round, n)
		}
	}
}
