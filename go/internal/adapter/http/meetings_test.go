package httpadapter_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	httpadapter "github.com/sharifitabar/mini-doodle/go/internal/adapter/http"
	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// fakeMeetings is a hand-written fake of the meeting use cases.
type fakeMeetings struct {
	book   func(application.BookMeeting) (*domain.TimeSlot, error)
	get    func() (*domain.TimeSlot, error)
	cancel func() error
	called bool
}

func (f *fakeMeetings) BookMeeting(_ context.Context, _ domain.UserID, _ domain.SlotID, cmd application.BookMeeting) (*domain.TimeSlot, error) {
	f.called = true
	return f.book(cmd)
}

func (f *fakeMeetings) GetMeeting(context.Context, domain.UserID, domain.SlotID) (*domain.TimeSlot, error) {
	f.called = true
	return f.get()
}

func (f *fakeMeetings) CancelMeeting(context.Context, domain.UserID, domain.SlotID) error {
	f.called = true
	return f.cancel()
}

const meetingPath = "/api/v1/slots/" + slotID + "/meeting"

// slotWithMeeting returns a booked slot. A blank description or participant detail stays absent.
func slotWithMeeting(description string, participants ...domain.Participant) *domain.TimeSlot {
	slot := sampleSlot()
	created := time.Date(2030, 12, 2, 8, 30, 0, 0, time.UTC)
	slot.AttachMeeting(domain.RestoreMeeting(
		domain.MeetingID(uuid.MustParse("33333333-3333-3333-3333-333333333333")), slot.ID(),
		"Sprint planning", description, participants, created, created))
	return slot
}

func serveMeeting(t *testing.T, meetings *fakeMeetings, method, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, meetingPath, strings.NewReader(body))
	req.Host = "example.test"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	httpadapter.NewHandler(fakePinger{}, httpadapter.Services{Meetings: meetings}).ServeHTTP(rec, req)
	return rec
}

func TestBookReturns201WithLocationAndBody(t *testing.T) {
	var got application.BookMeeting
	fake := &fakeMeetings{book: func(cmd application.BookMeeting) (*domain.TimeSlot, error) {
		got = cmd
		return slotWithMeeting("", domain.RestoreParticipant("Ada", "ada@example.com"), domain.RestoreParticipant("", "guest@example.com")), nil
	}}

	rec := serveMeeting(t, fake, http.MethodPost,
		`{"title":"Sprint planning","participants":[{"name":"Ada","email":"ada@example.com"},{"email":"guest@example.com"}]}`,
		asCaller())

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if want := "http://example.test" + meetingPath; rec.Header().Get("Location") != want {
		t.Errorf("Location = %q, want %q", rec.Header().Get("Location"), want)
	}
	if got.Title != "Sprint planning" || len(got.Participants) != 2 || got.Participants[1].Name() != "" {
		t.Errorf("command = %+v", got)
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["slotId"] != slotID || body["title"] != "Sprint planning" ||
		body["startAt"] != "2031-01-01T09:00:00Z" || body["endAt"] != "2031-01-01T09:30:00Z" ||
		body["createdAt"] != "2030-12-02T08:30:00Z" || body["updatedAt"] != "2030-12-02T08:30:00Z" {
		t.Errorf("body = %v", body)
	}
	if value, present := body["description"]; !present || value != nil {
		t.Errorf("description = %v (present %v), want null", value, present)
	}
	participants := body["participants"].([]any)
	if first := participants[0].(map[string]any); first["name"] != "Ada" || first["email"] != "ada@example.com" {
		t.Errorf("first participant = %v", first)
	}
	if second := participants[1].(map[string]any); len(second) != 1 || second["email"] != "guest@example.com" {
		t.Errorf("a participant without a name must omit it, got %v", second)
	}
}

func TestBookReturnsTheDescription(t *testing.T) {
	fake := &fakeMeetings{book: func(application.BookMeeting) (*domain.TimeSlot, error) {
		return slotWithMeeting("Kick off", domain.RestoreParticipant("Ada", "")), nil
	}}
	rec := serveMeeting(t, fake, http.MethodPost, `{"title":"T","description":"Kick off","participants":[{"name":"Ada"}]}`, asCaller())

	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["description"] != "Kick off" {
		t.Errorf("description = %v", body["description"])
	}
}

func TestBookRejectsInvalidBodies(t *testing.T) {
	long := func(n int) string { return strings.Repeat("x", n) }
	cases := map[string]string{
		"not JSON":                  `{`,
		"empty body":                ``,
		"unknown field":             `{"title":"T","participants":[{"name":"A"}],"extra":1}`,
		"unknown participant field": `{"title":"T","participants":[{"name":"A","phone":"1"}]}`,
		"missing title":             `{"participants":[{"name":"A"}]}`,
		"null title":                `{"title":null,"participants":[{"name":"A"}]}`,
		"empty title":               `{"title":"","participants":[{"name":"A"}]}`,
		"title too long":            `{"title":"` + long(201) + `","participants":[{"name":"A"}]}`,
		"description too long":      `{"title":"T","description":"` + long(2001) + `","participants":[{"name":"A"}]}`,
		"missing participants":      `{"title":"T"}`,
		"null participants":         `{"title":"T","participants":null}`,
		"no participants":           `{"title":"T","participants":[]}`,
		"null participant":          `{"title":"T","participants":[null]}`,
		"name too long":             `{"title":"T","participants":[{"name":"` + long(101) + `"}]}`,
		"email too long":            `{"title":"T","participants":[{"email":"` + long(255) + `"}]}`,
		"title not a string":        `{"title":5,"participants":[{"name":"A"}]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakeMeetings{}
			rec := serveMeeting(t, fake, http.MethodPost, body, asCaller())

			wantProblem(t, rec, http.StatusBadRequest, "validation")
			if fake.called {
				t.Error("the use case must not run for an invalid request")
			}
		})
	}
}

func TestBookRejectsTooManyParticipants(t *testing.T) {
	items := strings.TrimSuffix(strings.Repeat(`{"name":"A"},`, 101), ",")
	rec := serveMeeting(t, &fakeMeetings{}, http.MethodPost, `{"title":"T","participants":[`+items+`]}`, asCaller())

	wantProblem(t, rec, http.StatusBadRequest, "validation")
}

func TestBookRejectsParticipantsTheDomainRefuses(t *testing.T) {
	cases := map[string]string{
		"no detail":     `{}`,
		"blank detail":  `{"name":"  ","email":" "}`,
		"invalid email": `{"email":"not-an-email"}`,
	}
	for name, participant := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakeMeetings{}
			rec := serveMeeting(t, fake, http.MethodPost, `{"title":"T","participants":[`+participant+`]}`, asCaller())

			wantProblem(t, rec, http.StatusBadRequest, "invalid-meeting")
			if fake.called {
				t.Error("the use case must not run for a rejected participant")
			}
		})
	}
}

func TestBookPassesABlankTitleToTheDomain(t *testing.T) {
	// A title of spaces meets the length limit of the contract. The domain rejects it.
	fake := &fakeMeetings{book: func(application.BookMeeting) (*domain.TimeSlot, error) {
		return nil, domain.NewError(domain.KindInvalidMeeting, "Meeting title must not be blank")
	}}
	rec := serveMeeting(t, fake, http.MethodPost, `{"title":"   ","participants":[{"name":"A"}]}`, asCaller())

	wantProblem(t, rec, http.StatusBadRequest, "invalid-meeting")
	if !fake.called {
		t.Error("the use case must run")
	}
}

func TestMeetingDomainErrorsBecomeProblems(t *testing.T) {
	cases := []struct {
		kind   domain.Kind
		status int
		slug   string
	}{
		{domain.KindMeetingConflict, 409, "meeting-conflict"},
		{domain.KindMeetingNotFound, 404, "meeting-not-found"},
		{domain.KindSlotNotFound, 404, "slot-not-found"},
		{domain.KindSlotContention, 503, "slot-contention"},
	}
	for _, c := range cases {
		t.Run(c.slug, func(t *testing.T) {
			err := domain.NewError(c.kind, "detail text")
			fake := &fakeMeetings{
				get:    func() (*domain.TimeSlot, error) { return nil, err },
				cancel: func() error { return err },
			}
			wantProblem(t, serveMeeting(t, fake, http.MethodGet, "", asCaller()), c.status, c.slug)

			rec := serveMeeting(t, fake, http.MethodDelete, "", asCaller())
			wantProblem(t, rec, c.status, c.slug)
			if c.kind == domain.KindSlotContention && rec.Header().Get("Retry-After") != "1" {
				t.Errorf("Retry-After = %q, want 1", rec.Header().Get("Retry-After"))
			}
		})
	}
}

func TestGetReturnsTheMeeting(t *testing.T) {
	fake := &fakeMeetings{get: func() (*domain.TimeSlot, error) {
		return slotWithMeeting("", domain.RestoreParticipant("Ada", "")), nil
	}}
	rec := serveMeeting(t, fake, http.MethodGet, "", asCaller())

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"title":"Sprint planning"`) {
		t.Errorf("status = %d, body %s", rec.Code, rec.Body)
	}
}

func TestCancelReturns204(t *testing.T) {
	fake := &fakeMeetings{cancel: func() error { return nil }}
	rec := serveMeeting(t, fake, http.MethodDelete, "", asCaller())

	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("status = %d, body %q", rec.Code, rec.Body)
	}
}

func TestMeetingRoutesNeedACaller(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		fake := &fakeMeetings{}
		wantProblem(t, serveMeeting(t, fake, method, `{}`, nil), http.StatusBadRequest, "validation")
		wantProblem(t, serveMeeting(t, fake, method, `{}`, map[string]string{"X-User-Id": "nope"}),
			http.StatusBadRequest, "invalid-caller")
		if fake.called {
			t.Errorf("%s: the use case must not run without a valid caller", method)
		}
	}
}

func TestMeetingRoutesNeedAValidSlotID(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		req := httptest.NewRequest(method, "/api/v1/slots/nope/meeting", strings.NewReader(`{}`))
		req.Header.Set("X-User-Id", callerID)
		rec := httptest.NewRecorder()
		httpadapter.NewHandler(fakePinger{}, httpadapter.Services{Meetings: &fakeMeetings{}}).ServeHTTP(rec, req)

		wantProblem(t, rec, http.StatusBadRequest, "validation")
	}
}
