package httpadapter_test

import (
	"context"
	"encoding/json"
	"errors"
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

const (
	callerID = "11111111-1111-1111-1111-111111111111"
	slotID   = "22222222-2222-2222-2222-222222222222"
)

// fakeSlots is a hand-written fake of the use cases. Each field replaces one use case.
type fakeSlots struct {
	create func(domain.UserID, time.Time, int) (*domain.TimeSlot, error)
	get    func() (*domain.TimeSlot, error)
	list   func(application.ListQuery) (application.SlotPage, error)
	update func(application.SlotUpdate) (*domain.TimeSlot, error)
	remove func() error
}

func (f fakeSlots) CreateSlot(_ context.Context, c domain.UserID, s time.Time, m int) (*domain.TimeSlot, error) {
	return f.create(c, s, m)
}

func (f fakeSlots) GetSlot(context.Context, domain.UserID, domain.SlotID) (*domain.TimeSlot, error) {
	return f.get()
}

func (f fakeSlots) ListSlots(_ context.Context, _ domain.UserID, q application.ListQuery) (application.SlotPage, error) {
	return f.list(q)
}

func (f fakeSlots) UpdateSlot(_ context.Context, _ domain.UserID, _ domain.SlotID, c application.SlotUpdate) (*domain.TimeSlot, error) {
	return f.update(c)
}

func (f fakeSlots) DeleteSlot(context.Context, domain.UserID, domain.SlotID) error { return f.remove() }

func sampleSlot() *domain.TimeSlot {
	start := time.Date(2031, 1, 1, 9, 0, 0, 0, time.UTC)
	created := time.Date(2030, 12, 1, 8, 0, 0, 123456000, time.UTC)
	return domain.RestoreTimeSlot(
		domain.SlotID(uuid.MustParse(slotID)), domain.CalendarID{}, domain.NewTimeRange(start, 30),
		domain.SlotFree, created, created)
}

func serve(t *testing.T, slots fakeSlots, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "example.test"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	httpadapter.NewHandler(fakePinger{}, httpadapter.Services{Slots: slots}).ServeHTTP(rec, req)
	return rec
}

func asCaller() map[string]string { return map[string]string{"X-User-Id": callerID} }

func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json (body %s)", ct, rec.Body)
	}
	var p map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("problem body is not JSON: %v", err)
	}
	return p
}

func wantProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, slug string) map[string]any {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (body %s)", rec.Code, status, rec.Body)
	}
	p := decodeProblem(t, rec)
	if p["type"] != "https://minidoodle.example/problems/"+slug {
		t.Errorf("type = %v, want %s", p["type"], slug)
	}
	if int(p["status"].(float64)) != status {
		t.Errorf("body status = %v, want %d", p["status"], status)
	}
	return p
}

func TestCallerHeaderIsRequired(t *testing.T) {
	rec := serve(t, fakeSlots{}, http.MethodGet, "/api/v1/slots", "", nil)

	p := wantProblem(t, rec, http.StatusBadRequest, "validation")
	if p["detail"] != "Missing required header: X-User-Id" {
		t.Errorf("detail = %v", p["detail"])
	}
}

func TestCallerHeaderMustBeUUID(t *testing.T) {
	rec := serve(t, fakeSlots{}, http.MethodGet, "/api/v1/slots", "", map[string]string{"X-User-Id": "not-a-uuid"})

	wantProblem(t, rec, http.StatusBadRequest, "invalid-caller")
}

func TestDomainErrorsBecomeProblems(t *testing.T) {
	cases := []struct {
		kind   domain.Kind
		status int
		slug   string
	}{
		{domain.KindInvalidSlot, 400, "invalid-slot"},
		{domain.KindInvalidTimeFrame, 400, "invalid-time-frame"},
		{domain.KindInvalidCaller, 400, "invalid-caller"},
		{domain.KindForbidden, 403, "forbidden"},
		{domain.KindSlotNotFound, 404, "slot-not-found"},
		{domain.KindSlotOverlap, 409, "slot-overlap"},
		{domain.KindSlotContention, 503, "slot-contention"},
	}
	for _, c := range cases {
		t.Run(c.slug, func(t *testing.T) {
			slots := fakeSlots{get: func() (*domain.TimeSlot, error) {
				return nil, domain.NewError(c.kind, "detail text")
			}}
			rec := serve(t, slots, http.MethodGet, "/api/v1/slots/"+slotID, "", asCaller())

			p := wantProblem(t, rec, c.status, c.slug)
			if p["detail"] != "detail text" || p["instance"] != "/api/v1/slots/"+slotID {
				t.Errorf("problem = %v", p)
			}
		})
	}
}

func TestContentionAnswersWithRetryAfter(t *testing.T) {
	slots := fakeSlots{update: func(application.SlotUpdate) (*domain.TimeSlot, error) {
		return nil, domain.NewError(domain.KindSlotContention, "retry")
	}}
	rec := serve(t, slots, http.MethodPatch, "/api/v1/slots/"+slotID, `{"status":"BUSY"}`, asCaller())

	wantProblem(t, rec, http.StatusServiceUnavailable, "slot-contention")
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After = %q, want 1", got)
	}
}

func TestOtherErrorsAreHiddenBehindA500(t *testing.T) {
	slots := fakeSlots{get: func() (*domain.TimeSlot, error) { return nil, errors.New("password=secret") }}
	rec := serve(t, slots, http.MethodGet, "/api/v1/slots/"+slotID, "", asCaller())

	p := wantProblem(t, rec, http.StatusInternalServerError, "internal")
	if strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("the response leaks the error: %v", p)
	}
}

func TestCreateReturns201WithLocation(t *testing.T) {
	var gotStart time.Time
	var gotMinutes int
	slots := fakeSlots{create: func(_ domain.UserID, s time.Time, m int) (*domain.TimeSlot, error) {
		gotStart, gotMinutes = s, m
		return sampleSlot(), nil
	}}
	rec := serve(t, slots, http.MethodPost, "/api/v1/slots",
		`{"startAt":"2031-01-01T10:00:00+01:00","durationMinutes":30}`, asCaller())

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if want := "http://example.test/api/v1/slots/" + slotID; rec.Header().Get("Location") != want {
		t.Errorf("Location = %q, want %q", rec.Header().Get("Location"), want)
	}
	if !gotStart.Equal(time.Date(2031, 1, 1, 9, 0, 0, 0, time.UTC)) || gotMinutes != 30 {
		t.Errorf("use case got %v, %d", gotStart, gotMinutes)
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"id": slotID, "startAt": "2031-01-01T09:00:00Z", "endAt": "2031-01-01T09:30:00Z",
		"durationMinutes": float64(30), "status": "FREE",
		"createdAt": "2030-12-01T08:00:00.123456Z", "updatedAt": "2030-12-01T08:00:00.123456Z",
	}
	for key, value := range want {
		if body[key] != value {
			t.Errorf("%s = %v, want %v", key, body[key], value)
		}
	}
	if len(body) != len(want) {
		t.Errorf("body has %d fields, want %d: %v", len(body), len(want), body)
	}
}

func TestCreateRejectsInvalidBodies(t *testing.T) {
	cases := map[string]string{
		"not JSON":             `{`,
		"empty body":           ``,
		"unknown field":        `{"startAt":"2031-01-01T09:00:00Z","durationMinutes":30,"extra":1}`,
		"trailing data":        `{"startAt":"2031-01-01T09:00:00Z","durationMinutes":30} {}`,
		"missing startAt":      `{"durationMinutes":30}`,
		"null startAt":         `{"startAt":null,"durationMinutes":30}`,
		"start without offset": `{"startAt":"2031-01-01T09:00:00","durationMinutes":30}`,
		"start not a string":   `{"startAt":5,"durationMinutes":30}`,
		"missing duration":     `{"startAt":"2031-01-01T09:00:00Z"}`,
		"duration zero":        `{"startAt":"2031-01-01T09:00:00Z","durationMinutes":0}`,
		"duration too long":    `{"startAt":"2031-01-01T09:00:00Z","durationMinutes":1441}`,
		"duration fraction":    `{"startAt":"2031-01-01T09:00:00Z","durationMinutes":30.5}`,
		"duration text":        `{"startAt":"2031-01-01T09:00:00Z","durationMinutes":"30"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := serve(t, fakeSlots{}, http.MethodPost, "/api/v1/slots", body, asCaller())
			wantProblem(t, rec, http.StatusBadRequest, "validation")
		})
	}
}

func TestUpdateRequiresAChange(t *testing.T) {
	rec := serve(t, fakeSlots{}, http.MethodPatch, "/api/v1/slots/"+slotID, `{}`, asCaller())

	wantProblem(t, rec, http.StatusBadRequest, "invalid-slot")
}

func TestUpdateRejectsInvalidBodies(t *testing.T) {
	cases := map[string]string{
		"unknown status":    `{"status":"MAYBE"}`,
		"lower-case status": `{"status":"busy"}`,
		"duration zero":     `{"durationMinutes":0}`,
		"duration too long": `{"durationMinutes":1441}`,
		"unknown field":     `{"title":"x"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rec := serve(t, fakeSlots{}, http.MethodPatch, "/api/v1/slots/"+slotID, body, asCaller())
			wantProblem(t, rec, http.StatusBadRequest, "validation")
		})
	}
}

func TestUpdatePassesTheChangeToTheUseCase(t *testing.T) {
	var got application.SlotUpdate
	slots := fakeSlots{update: func(c application.SlotUpdate) (*domain.TimeSlot, error) {
		got = c
		return sampleSlot(), nil
	}}
	rec := serve(t, slots, http.MethodPatch, "/api/v1/slots/"+slotID,
		`{"startAt":"2031-01-02T09:00:00Z","durationMinutes":45,"status":"BUSY"}`, asCaller())

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got.Start == nil || got.DurationMinutes == nil || got.Status == nil ||
		!got.Start.Equal(time.Date(2031, 1, 2, 9, 0, 0, 0, time.UTC)) ||
		*got.DurationMinutes != 45 || *got.Status != domain.SlotBusy {
		t.Errorf("change = %+v", got)
	}
}

func TestSlotIDMustBeAUUID(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		rec := serve(t, fakeSlots{}, method, "/api/v1/slots/nope", `{"status":"BUSY"}`, asCaller())
		wantProblem(t, rec, http.StatusBadRequest, "validation")
	}
}

func TestDeleteReturns204(t *testing.T) {
	rec := serve(t, fakeSlots{remove: func() error { return nil }}, http.MethodDelete, "/api/v1/slots/"+slotID, "", asCaller())

	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("status = %d, body %q", rec.Code, rec.Body)
	}
}

func TestListParsesTheQuery(t *testing.T) {
	var got application.ListQuery
	slots := fakeSlots{list: func(q application.ListQuery) (application.SlotPage, error) {
		got = q
		return application.SlotPage{Items: nil, Total: 0}, nil
	}}
	rec := serve(t, slots, http.MethodGet,
		"/api/v1/slots?from=2031-01-01T00:00:00Z&to=2031-01-02T00:00:00Z&status=BUSY&limit=10&offset=5", "", asCaller())

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got.From == nil || got.To == nil || got.Status == nil || *got.Status != domain.SlotBusy ||
		got.Limit != 10 || got.Offset != 5 {
		t.Errorf("query = %+v", got)
	}
	if want := `{"items":[],"limit":10,"offset":5,"total":0}`; strings.TrimSpace(rec.Body.String()) != want {
		t.Errorf("body = %s, want %s", rec.Body, want)
	}
}

func TestListUsesDefaults(t *testing.T) {
	var got application.ListQuery
	slots := fakeSlots{list: func(q application.ListQuery) (application.SlotPage, error) {
		got = q
		return application.SlotPage{}, nil
	}}
	serve(t, slots, http.MethodGet, "/api/v1/slots", "", asCaller())

	if got.Limit != 50 || got.Offset != 0 || got.From != nil || got.To != nil || got.Status != nil {
		t.Errorf("query = %+v", got)
	}
}

func TestListRejectsInvalidParameters(t *testing.T) {
	for _, query := range []string{
		"limit=0", "limit=101", "limit=abc", "offset=-1", "offset=x",
		"status=MAYBE", "from=yesterday", "to=2031-01-01", "from=2031-01-01T09:00:00",
	} {
		t.Run(query, func(t *testing.T) {
			rec := serve(t, fakeSlots{}, http.MethodGet, "/api/v1/slots?"+query, "", asCaller())
			wantProblem(t, rec, http.StatusBadRequest, "validation")
		})
	}
}
