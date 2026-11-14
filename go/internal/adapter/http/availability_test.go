package httpadapter_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	httpadapter "github.com/sharifitabar/mini-doodle/go/internal/adapter/http"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// fakeAvailability is a hand-written fake of the availability use case.
type fakeAvailability struct {
	answer func(from, to time.Time) (domain.TimeFrame, []domain.Interval, error)
	called bool
}

func (f *fakeAvailability) GetAvailability(_ context.Context, _ domain.UserID, from, to time.Time) (domain.TimeFrame, []domain.Interval, error) {
	f.called = true
	return f.answer(from, to)
}

func serveAvailability(t *testing.T, fake *fakeAvailability, query string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/availability?"+query, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	httpadapter.NewHandler(fakePinger{}, httpadapter.Services{Availability: fake}).ServeHTTP(rec, req)
	return rec
}

// framed answers with the frame of the request and the given intervals.
func framed(intervals ...domain.Interval) func(from, to time.Time) (domain.TimeFrame, []domain.Interval, error) {
	return func(from, to time.Time) (domain.TimeFrame, []domain.Interval, error) {
		frame, err := domain.NewTimeFrame(from, to)
		return frame, intervals, err
	}
}

func TestAvailabilityReturnsTheIntervals(t *testing.T) {
	start := time.Date(2036, 3, 1, 0, 0, 0, 0, time.UTC)
	fake := &fakeAvailability{answer: framed(
		domain.Interval{Start: start, End: start.Add(9 * time.Hour), Kind: domain.IntervalUnallocated},
		domain.Interval{Start: start.Add(9 * time.Hour), End: start.Add(24 * time.Hour), Kind: domain.IntervalFree},
	)}

	rec := serveAvailability(t, fake, "from=2036-03-01T00:00:00Z&to=2036-03-02T00:00:00Z", asCaller())

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	want := `{"from":"2036-03-01T00:00:00Z","to":"2036-03-02T00:00:00Z","intervals":[` +
		`{"startAt":"2036-03-01T00:00:00Z","endAt":"2036-03-01T09:00:00Z","kind":"UNALLOCATED"},` +
		`{"startAt":"2036-03-01T09:00:00Z","endAt":"2036-03-02T00:00:00Z","kind":"FREE"}]}`
	if got := rec.Body.String(); got != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}
}

func TestAvailabilityNormalizesTheFrameToUTC(t *testing.T) {
	var gotFrom, gotTo time.Time
	fake := &fakeAvailability{answer: func(from, to time.Time) (domain.TimeFrame, []domain.Interval, error) {
		gotFrom, gotTo = from, to
		frame, err := domain.NewTimeFrame(from, to)
		return frame, nil, err
	}}

	rec := serveAvailability(t, fake, "from=2036-03-01T02:00:00%2B02:00&to=2036-03-01T05:00:00%2B02:00", asCaller())

	if !gotFrom.Equal(time.Date(2036, 3, 1, 0, 0, 0, 0, time.UTC)) || !gotTo.Equal(time.Date(2036, 3, 1, 3, 0, 0, 0, time.UTC)) {
		t.Errorf("use case got %v .. %v", gotFrom, gotTo)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["from"] != "2036-03-01T00:00:00Z" || body["to"] != "2036-03-01T03:00:00Z" {
		t.Errorf("the frame must be in UTC, got %v .. %v", body["from"], body["to"])
	}
}

func TestAvailabilityAnswersAnEmptyListNotNull(t *testing.T) {
	rec := serveAvailability(t, &fakeAvailability{answer: framed()}, "from=2036-03-01T00:00:00Z&to=2036-03-02T00:00:00Z", asCaller())

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if list, ok := body["intervals"].([]any); !ok || len(list) != 0 {
		t.Errorf("intervals = %v, want an empty list", body["intervals"])
	}
}

func TestAvailabilityRejectsAMissingOrBadBound(t *testing.T) {
	cases := map[string]string{
		"missing from":   "to=2036-03-02T00:00:00Z",
		"missing to":     "from=2036-03-01T00:00:00Z",
		"no bounds":      "",
		"empty from":     "from=&to=2036-03-02T00:00:00Z",
		"not a time":     "from=yesterday&to=2036-03-02T00:00:00Z",
		"date only":      "from=2036-03-01&to=2036-03-02T00:00:00Z",
		"no offset":      "from=2036-03-01T00:00:00&to=2036-03-02T00:00:00Z",
		"bad to":         "from=2036-03-01T00:00:00Z&to=later",
		"offset as text": "from=2036-03-01T00:00:00Z&to=2036-03-02T00:00:00%20Z",
	}
	for name, query := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakeAvailability{answer: framed()}
			rec := serveAvailability(t, fake, query, asCaller())

			wantProblem(t, rec, http.StatusBadRequest, "validation")
			if fake.called {
				t.Error("the use case must not run for an invalid request")
			}
		})
	}
}

func TestAvailabilityNamesTheMissingParameter(t *testing.T) {
	rec := serveAvailability(t, &fakeAvailability{}, "to=2036-03-02T00:00:00Z", asCaller())

	if p := decodeProblem(t, rec); p["detail"] != "Missing required parameter: from" {
		t.Errorf("detail = %v", p["detail"])
	}
}

func TestAvailabilityNeedsACaller(t *testing.T) {
	query := "from=2036-03-01T00:00:00Z&to=2036-03-02T00:00:00Z"

	fake := &fakeAvailability{answer: framed()}
	wantProblem(t, serveAvailability(t, fake, query, nil), http.StatusBadRequest, "validation")
	wantProblem(t, serveAvailability(t, fake, query, map[string]string{"X-User-Id": "nope"}), http.StatusBadRequest, "invalid-caller")
	if fake.called {
		t.Error("the use case must not run without a valid caller")
	}
}

func TestAvailabilityMapsDomainErrors(t *testing.T) {
	cases := []struct {
		kind   domain.Kind
		status int
		slug   string
	}{
		{domain.KindInvalidTimeFrame, 400, "invalid-time-frame"},
		{domain.KindForbidden, 403, "forbidden"},
	}
	for _, c := range cases {
		t.Run(c.slug, func(t *testing.T) {
			fake := &fakeAvailability{answer: func(time.Time, time.Time) (domain.TimeFrame, []domain.Interval, error) {
				return domain.TimeFrame{}, nil, domain.NewError(c.kind, "detail text")
			}}
			rec := serveAvailability(t, fake, "from=2036-03-01T00:00:00Z&to=2036-03-02T00:00:00Z", asCaller())

			if p := wantProblem(t, rec, c.status, c.slug); p["detail"] != "detail text" {
				t.Errorf("problem = %v", p)
			}
		})
	}
}
