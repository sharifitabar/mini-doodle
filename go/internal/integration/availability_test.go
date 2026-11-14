package integration_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
)

// availabilityContractFile is the OpenAPI contract of specification 003, relative to this package.
const availabilityContractFile = "../../../specs/003-availability-query/contracts/openapi.yaml"

// availability queries the frame [from, to). It escapes the times, because an offset has a plus sign.
func availability(t *testing.T, user *uuid.UUID, from, to string) reply {
	t.Helper()
	query := url.Values{"from": {from}, "to": {to}}.Encode()
	return call(t, http.MethodGet, "/api/v1/availability?"+query, user, nil)
}

type interval struct {
	startAt, endAt string
	kind           string
}

func intervalsOf(t *testing.T, r reply) []interval {
	t.Helper()
	if r.status != http.StatusOK {
		t.Fatalf("availability: %d %s", r.status, r.body)
	}
	var out []interval
	for _, item := range r.object(t)["intervals"].([]any) {
		m := item.(map[string]any)
		out = append(out, interval{m["startAt"].(string), m["endAt"].(string), m["kind"].(string)})
	}
	return out
}

func wantIntervals(t *testing.T, got []interval, want []interval) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("intervals:\n got  %v\n want %v", got, want)
	}
}

func TestAvailabilityOfAnEmptyCalendarIsOneUnallocatedInterval(t *testing.T) {
	user := newUser(t)

	r := availability(t, &user, at(0), at(600))

	body := r.object(t)
	if body["from"] != at(0) || body["to"] != at(600) {
		t.Errorf("the frame must be echoed: %v .. %v", body["from"], body["to"])
	}
	wantIntervals(t, intervalsOf(t, r), []interval{{at(0), at(600), "UNALLOCATED"}})
}

func TestAvailabilityMergesClipsAndOrders(t *testing.T) {
	user := newUser(t)
	createSlot(t, user, 60, 60)  // FREE 60..120
	createSlot(t, user, 120, 60) // FREE 120..180, touches the first, so they merge
	busy := createSlot(t, user, 240, 30)
	call(t, http.MethodPatch, "/api/v1/slots/"+busy["id"].(string), &user, map[string]any{"status": "BUSY"})
	createSlot(t, user, -120, 150) // FREE -120..30, clipped to the frame start
	createSlot(t, user, 540, 120)  // FREE 540..660, clipped to the frame end

	got := intervalsOf(t, availability(t, &user, at(0), at(600)))

	wantIntervals(t, got, []interval{
		{at(0), at(30), "FREE"},
		{at(30), at(60), "UNALLOCATED"},
		{at(60), at(180), "FREE"},
		{at(180), at(240), "UNALLOCATED"},
		{at(240), at(270), "BUSY"},
		{at(270), at(540), "UNALLOCATED"},
		{at(540), at(600), "FREE"},
	})
}

func TestAvailabilityKeepsFreeAndBusyTimeSeparate(t *testing.T) {
	user := newUser(t)
	createSlot(t, user, 0, 60)
	busy := createSlot(t, user, 60, 60)
	call(t, http.MethodPatch, "/api/v1/slots/"+busy["id"].(string), &user, map[string]any{"status": "BUSY"})

	got := intervalsOf(t, availability(t, &user, at(0), at(120)))

	wantIntervals(t, got, []interval{{at(0), at(60), "FREE"}, {at(60), at(120), "BUSY"}})
}

func TestAvailabilityTreatsAMeetingAsBusyAndSeesCancellations(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 60)
	free := []interval{{at(0), at(60), "FREE"}}
	busy := []interval{{at(0), at(60), "BUSY"}}

	wantIntervals(t, intervalsOf(t, availability(t, &user, at(0), at(60))), free)

	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)
	wantIntervals(t, intervalsOf(t, availability(t, &user, at(0), at(60))), busy)

	call(t, http.MethodDelete, meetingPath(slot), &user, nil)
	wantIntervals(t, intervalsOf(t, availability(t, &user, at(0), at(60))), free)
}

func TestAvailabilityDoesNotShowOtherUsersSlots(t *testing.T) {
	alice, bob := newUser(t), newUser(t)
	createSlot(t, bob, 0, 60)

	got := intervalsOf(t, availability(t, &alice, at(0), at(120)))

	wantIntervals(t, got, []interval{{at(0), at(120), "UNALLOCATED"}})
}

func TestAvailabilityFrameIsHalfOpen(t *testing.T) {
	user := newUser(t)
	createSlot(t, user, 60, 60)

	// A slot that starts at the end of the frame is outside it. A slot that ends at the start is too.
	wantIntervals(t, intervalsOf(t, availability(t, &user, at(0), at(60))), []interval{{at(0), at(60), "UNALLOCATED"}})
	wantIntervals(t, intervalsOf(t, availability(t, &user, at(120), at(180))), []interval{{at(120), at(180), "UNALLOCATED"}})
}

func TestAvailabilityNormalizesTheFrameToUTC(t *testing.T) {
	user := newUser(t)
	zone := time.FixedZone("plus-0200", 2*3600)
	from := base.In(zone).Format(time.RFC3339)
	to := base.Add(time.Hour).In(zone).Format(time.RFC3339)

	body := availability(t, &user, from, to).object(t)

	if body["from"] != at(0) || body["to"] != at(60) {
		t.Errorf("frame = %v .. %v, want %s .. %s", body["from"], body["to"], at(0), at(60))
	}
}

func TestAvailabilityOfManyAdjacentSlotsIsOneWindow(t *testing.T) {
	user := newUser(t)
	for i := 0; i < 100; i++ {
		createSlot(t, user, i*15, 15)
	}

	got := intervalsOf(t, availability(t, &user, at(0), at(1500)))

	wantIntervals(t, got, []interval{{at(0), at(1500), "FREE"}})
}

func TestAvailabilityWritesNothing(t *testing.T) {
	user := newUser(t)
	createSlot(t, user, 0, 60)
	snapshot := func() string {
		return fmt.Sprint(
			countRows(t, "SELECT count(*) FROM time_slots"),
			countRows(t, "SELECT coalesce(sum(duration_minutes), 0) FROM time_slots"),
			countRows(t, "SELECT count(*) FROM meetings"),
		)
	}
	before := snapshot()

	availability(t, &user, at(-60), at(120))

	if after := snapshot(); after != before {
		t.Errorf("the query changed the data: %s -> %s", before, after)
	}
}

func TestAvailabilityFrameRules(t *testing.T) {
	user := newUser(t)
	day := 24 * 60

	t.Run("equal bounds", func(t *testing.T) {
		wantProblem(t, availability(t, &user, at(0), at(0)), http.StatusBadRequest, "invalid-time-frame")
	})
	t.Run("inverted bounds", func(t *testing.T) {
		wantProblem(t, availability(t, &user, at(60), at(0)), http.StatusBadRequest, "invalid-time-frame")
	})
	t.Run("longer than 31 days", func(t *testing.T) {
		wantProblem(t, availability(t, &user, at(0), at(31*day+1)), http.StatusBadRequest, "invalid-time-frame")
	})
	t.Run("exactly 31 days", func(t *testing.T) {
		if r := availability(t, &user, at(0), at(31*day)); r.status != http.StatusOK {
			t.Errorf("status = %d: %s", r.status, r.body)
		}
	})
	t.Run("missing bound", func(t *testing.T) {
		r := call(t, http.MethodGet, "/api/v1/availability?from="+url.QueryEscape(at(0)), &user, nil)
		wantProblem(t, r, http.StatusBadRequest, "validation")
	})
	t.Run("bad bound", func(t *testing.T) {
		wantProblem(t, availability(t, &user, "yesterday", at(0)), http.StatusBadRequest, "validation")
	})
}

func TestAvailabilityCallerRules(t *testing.T) {
	requireDocker(t)
	ghost := uuid.New()

	t.Run("unknown caller", func(t *testing.T) {
		wantProblem(t, availability(t, &ghost, at(0), at(60)), http.StatusForbidden, "forbidden")
	})
	t.Run("the frame is checked before the caller", func(t *testing.T) {
		wantProblem(t, availability(t, &ghost, at(60), at(0)), http.StatusBadRequest, "invalid-time-frame")
	})
	t.Run("no header", func(t *testing.T) {
		wantProblem(t, availability(t, nil, at(0), at(60)), http.StatusBadRequest, "validation")
	})
}

func TestConcurrentAvailabilityReadsSeeConsistentData(t *testing.T) {
	user := newUser(t)
	createSlot(t, user, 0, 60)
	path := "/api/v1/availability?from=" + url.QueryEscape(at(0)) + "&to=" + url.QueryEscape(at(600))

	statuses := runParallel(t, 30, func(i int) (int, error) {
		if i%3 == 0 {
			return send(http.MethodPost, "/api/v1/slots", user, fmt.Sprintf(`{"startAt":%q,"durationMinutes":30}`, at(120+i*30)))
		}
		return send(http.MethodGet, path, user, "")
	})

	for i, s := range statuses {
		want := http.StatusOK
		if i%3 == 0 {
			want = http.StatusCreated
		}
		if s != want {
			t.Errorf("request %d: status %d, want %d", i, s, want)
		}
	}
}

func TestAvailabilityResponsesMatchTheContract(t *testing.T) {
	doc := loadContractFile(t, availabilityContractFile)
	user := newUser(t)
	ghost := uuid.New()
	createSlot(t, user, 0, 60)
	const template = "/api/v1/availability"

	matchContract(t, doc, template, http.MethodGet, availability(t, &user, at(-60), at(120)), http.StatusOK, "Availability")
	matchContract(t, doc, template, http.MethodGet, availability(t, &user, at(0), at(0)), http.StatusBadRequest, "Problem")
	matchContract(t, doc, template, http.MethodGet, availability(t, &user, "nope", at(0)), http.StatusBadRequest, "Problem")
	matchContract(t, doc, template, http.MethodGet, availability(t, nil, at(0), at(60)), http.StatusBadRequest, "Problem")
	matchContract(t, doc, template, http.MethodGet, availability(t, &ghost, at(0), at(60)), http.StatusForbidden, "Problem")
}
