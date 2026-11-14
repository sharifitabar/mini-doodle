package integration_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func mustTime(t *testing.T, value any) time.Time {
	t.Helper()
	text, ok := value.(string)
	if !ok {
		t.Fatalf("%v is not a string", value)
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatalf("%q is not an RFC 3339 time: %v", text, err)
	}
	return parsed
}

func wantProblem(t *testing.T, r reply, status int, slug string) {
	t.Helper()
	if r.status != status {
		t.Fatalf("status = %d, want %d (body %s)", r.status, status, r.body)
	}
	if ct := r.header.Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q", ct)
	}
	if got := r.object(t)["type"]; got != "https://minidoodle.example/problems/"+slug {
		t.Errorf("problem type = %v, want %s", got, slug)
	}
}

func TestSlotLifecycle(t *testing.T) {
	user := newUser(t)
	created := createSlot(t, user, 0, 30)
	id := created["id"].(string)

	if created["status"] != "FREE" || created["durationMinutes"] != float64(30) {
		t.Errorf("created slot = %v", created)
	}
	if !mustTime(t, created["startAt"]).Equal(base) || !mustTime(t, created["endAt"]).Equal(base.Add(30*time.Minute)) {
		t.Errorf("created range = %v .. %v", created["startAt"], created["endAt"])
	}

	got := call(t, http.MethodGet, "/api/v1/slots/"+id, &user, nil)
	if got.status != http.StatusOK || got.object(t)["id"] != id {
		t.Fatalf("get: status %d, body %s", got.status, got.body)
	}

	busy := call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"status": "BUSY"})
	if busy.status != http.StatusOK || busy.object(t)["status"] != "BUSY" {
		t.Fatalf("patch status: %d %s", busy.status, busy.body)
	}
	if !mustTime(t, busy.object(t)["updatedAt"]).After(mustTime(t, created["createdAt"])) {
		t.Errorf("updatedAt must move forward: %v -> %v", created["createdAt"], busy.object(t)["updatedAt"])
	}

	longer := call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"durationMinutes": 45})
	if longer.status != http.StatusOK || !mustTime(t, longer.object(t)["endAt"]).Equal(base.Add(45*time.Minute)) {
		t.Fatalf("patch duration: %d %s", longer.status, longer.body)
	}

	moved := call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"startAt": at(600)})
	if moved.status != http.StatusOK || !mustTime(t, moved.object(t)["startAt"]).Equal(base.Add(10*time.Hour)) {
		t.Fatalf("patch startAt: %d %s", moved.status, moved.body)
	}

	if r := call(t, http.MethodDelete, "/api/v1/slots/"+id, &user, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d %s", r.status, r.body)
	}
	wantProblem(t, call(t, http.MethodGet, "/api/v1/slots/"+id, &user, nil), http.StatusNotFound, "slot-not-found")
}

func TestCreateReturnsLocation(t *testing.T) {
	user := newUser(t)
	r := call(t, http.MethodPost, "/api/v1/slots", &user, map[string]any{"startAt": at(0), "durationMinutes": 30})

	id := r.object(t)["id"].(string)
	if want := server.URL + "/api/v1/slots/" + id; r.header.Get("Location") != want {
		t.Errorf("Location = %q, want %q", r.header.Get("Location"), want)
	}
}

func TestCreateNormalizesOffsetToUTC(t *testing.T) {
	user := newUser(t)
	start := base.In(time.FixedZone("plus-0530", 5*3600+1800)).Format(time.RFC3339)
	r := call(t, http.MethodPost, "/api/v1/slots", &user, map[string]any{"startAt": start, "durationMinutes": 30})

	if r.status != http.StatusCreated {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if got := r.object(t)["startAt"]; got != base.Format(time.RFC3339) {
		t.Errorf("startAt = %v, want %s", got, base.Format(time.RFC3339))
	}
}

func TestCreateRejectsPastStartAndBadDurations(t *testing.T) {
	user := newUser(t)
	cases := map[string]map[string]any{
		"past start":        {"startAt": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), "durationMinutes": 30},
		"duration zero":     {"startAt": at(0), "durationMinutes": 0},
		"duration too long": {"startAt": at(0), "durationMinutes": 1441},
	}
	wantSlug := map[string]string{"past start": "invalid-slot", "duration zero": "validation", "duration too long": "validation"}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			wantProblem(t, call(t, http.MethodPost, "/api/v1/slots", &user, body), http.StatusBadRequest, wantSlug[name])
		})
	}
}

func TestOverlappingSlotIsRejected(t *testing.T) {
	user := newUser(t)
	createSlot(t, user, 0, 60)

	for name, start := range map[string]int{"same start": 0, "starts inside": 30, "ends inside": -30} {
		t.Run(name, func(t *testing.T) {
			r := call(t, http.MethodPost, "/api/v1/slots", &user, map[string]any{"startAt": at(start), "durationMinutes": 60})
			wantProblem(t, r, http.StatusConflict, "slot-overlap")
		})
	}

	// Adjacent slots do not overlap.
	createSlot(t, user, 60, 30)
	createSlot(t, user, -30, 30)
}

func TestUpdateOverlapIsRejectedAndKeepsTheSlot(t *testing.T) {
	user := newUser(t)
	createSlot(t, user, 0, 60)
	second := createSlot(t, user, 120, 30)
	id := second["id"].(string)

	r := call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"startAt": at(30)})
	wantProblem(t, r, http.StatusConflict, "slot-overlap")
	// Start and duration change together: -60..30 overlaps the first slot (0..60).
	r = call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"startAt": at(-60), "durationMinutes": 90})
	wantProblem(t, r, http.StatusConflict, "slot-overlap")

	got := call(t, http.MethodGet, "/api/v1/slots/"+id, &user, nil).object(t)
	if !mustTime(t, got["startAt"]).Equal(base.Add(2*time.Hour)) || got["durationMinutes"] != float64(30) {
		t.Errorf("a rejected update must keep the slot, got %v", got)
	}
}

func TestSlotMayChangeInsideItsOwnRange(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 60)
	id := slot["id"].(string)

	for _, minutes := range []int{30, 90, 60} {
		r := call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"durationMinutes": minutes})
		if r.status != http.StatusOK {
			t.Fatalf("duration %d: %d %s", minutes, r.status, r.body)
		}
	}
}

func TestSameStatusKeepsUpdatedAt(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	id := slot["id"].(string)

	r := call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"status": "FREE"})
	if r.status != http.StatusOK || r.object(t)["updatedAt"] != slot["updatedAt"] {
		t.Errorf("status %d, updatedAt %v, want unchanged %v", r.status, r.object(t)["updatedAt"], slot["updatedAt"])
	}
}

func TestEmptyUpdateIsRejected(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)

	r := call(t, http.MethodPatch, "/api/v1/slots/"+slot["id"].(string), &user, `{}`)
	wantProblem(t, r, http.StatusBadRequest, "invalid-slot")
}

func TestListFiltersAndPages(t *testing.T) {
	user := newUser(t)
	var ids []string
	for i := 0; i < 5; i++ {
		ids = append(ids, createSlot(t, user, i*60, 30)["id"].(string))
	}
	call(t, http.MethodPatch, "/api/v1/slots/"+ids[1], &user, map[string]any{"status": "BUSY"})

	list := func(query string) map[string]any {
		t.Helper()
		r := call(t, http.MethodGet, "/api/v1/slots"+query, &user, nil)
		if r.status != http.StatusOK {
			t.Fatalf("list %q: %d %s", query, r.status, r.body)
		}
		return r.object(t)
	}
	idsOf := func(page map[string]any) []string {
		var out []string
		for _, item := range page["items"].([]any) {
			out = append(out, item.(map[string]any)["id"].(string))
		}
		return out
	}
	equal := func(got, want []string) bool { return fmt.Sprint(got) == fmt.Sprint(want) }

	all := list("")
	if all["total"] != float64(5) || all["limit"] != float64(50) || all["offset"] != float64(0) || !equal(idsOf(all), ids) {
		t.Errorf("all = %v", all)
	}

	page := list("?limit=2&offset=2")
	if page["total"] != float64(5) || !equal(idsOf(page), ids[2:4]) {
		t.Errorf("page = %v", page)
	}

	busy := list("?status=BUSY")
	if busy["total"] != float64(1) || !equal(idsOf(busy), ids[1:2]) {
		t.Errorf("busy = %v", busy)
	}

	// The slot at 0 covers 0..30. A window that starts at 30 does not include it.
	if got := list("?from=" + at(30)); got["total"] != float64(4) {
		t.Errorf("from 30: total = %v, want 4", got["total"])
	}
	// A window that ends at 60 excludes the slot that starts at 60.
	if got := list("?to=" + at(60)); got["total"] != float64(1) || !equal(idsOf(got), ids[:1]) {
		t.Errorf("to 60: %v", got)
	}
	if got := list("?from=" + at(60) + "&to=" + at(180)); got["total"] != float64(2) {
		t.Errorf("window 60..180: total = %v, want 2", got["total"])
	}

	empty := list("?offset=100")
	if empty["total"] != float64(5) || len(empty["items"].([]any)) != 0 {
		t.Errorf("offset past the end = %v", empty)
	}

	wantProblem(t, call(t, http.MethodGet, "/api/v1/slots?from="+at(60)+"&to="+at(60), &user, nil),
		http.StatusBadRequest, "invalid-time-frame")
}

func TestCallerRules(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	id := slot["id"].(string)

	t.Run("no header", func(t *testing.T) {
		wantProblem(t, call(t, http.MethodGet, "/api/v1/slots", nil, nil), http.StatusBadRequest, "validation")
	})

	t.Run("unknown user", func(t *testing.T) {
		ghost := uuid.New()
		wantProblem(t, call(t, http.MethodGet, "/api/v1/slots", &ghost, nil), http.StatusForbidden, "forbidden")
		wantProblem(t, call(t, http.MethodGet, "/api/v1/slots/"+id, &ghost, nil), http.StatusForbidden, "forbidden")
		r := call(t, http.MethodPost, "/api/v1/slots", &ghost, map[string]any{"startAt": at(0), "durationMinutes": 30})
		wantProblem(t, r, http.StatusForbidden, "forbidden")
	})

	t.Run("another user's slot does not exist", func(t *testing.T) {
		other := newUser(t)
		wantProblem(t, call(t, http.MethodGet, "/api/v1/slots/"+id, &other, nil), http.StatusNotFound, "slot-not-found")
		wantProblem(t, call(t, http.MethodPatch, "/api/v1/slots/"+id, &other, map[string]any{"status": "BUSY"}),
			http.StatusNotFound, "slot-not-found")
		wantProblem(t, call(t, http.MethodDelete, "/api/v1/slots/"+id, &other, nil), http.StatusNotFound, "slot-not-found")

		// The other user can use the same time without a conflict, because the calendars differ.
		createSlot(t, other, 0, 30)
	})

	t.Run("unknown slot", func(t *testing.T) {
		wantProblem(t, call(t, http.MethodGet, "/api/v1/slots/"+uuid.NewString(), &user, nil),
			http.StatusNotFound, "slot-not-found")
	})
}

// send posts a request and returns only the status. It is safe to call from a goroutine.
func send(method, path string, user uuid.UUID, body string) (int, error) {
	req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("X-User-Id", user.String())
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// runParallel runs n requests at the same time and returns their statuses.
func runParallel(t *testing.T, n int, request func(i int) (int, error)) []int {
	t.Helper()
	statuses := make([]int, n)
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			statuses[i], errs[i] = request(i)
		}()
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
	}
	return statuses
}

func count(statuses []int, status int) int {
	n := 0
	for _, s := range statuses {
		if s == status {
			n++
		}
	}
	return n
}

func TestConcurrentCreatesOfOneRangeCreateOneSlot(t *testing.T) {
	user := newUser(t)
	body := fmt.Sprintf(`{"startAt":%q,"durationMinutes":30}`, at(0))

	statuses := runParallel(t, 20, func(int) (int, error) { return send(http.MethodPost, "/api/v1/slots", user, body) })

	if count(statuses, http.StatusCreated) != 1 {
		t.Errorf("created %d slots, want 1: %v", count(statuses, http.StatusCreated), statuses)
	}
	for _, s := range statuses {
		// A loser gets the overlap answer, or the contention answer when the database aborts it.
		if s != http.StatusCreated && s != http.StatusConflict && s != http.StatusServiceUnavailable {
			t.Errorf("unexpected status %d in %v", s, statuses)
		}
	}
	page := call(t, http.MethodGet, "/api/v1/slots", &user, nil).object(t)
	if page["total"] != float64(1) {
		t.Errorf("total = %v, want 1", page["total"])
	}
}

func TestConcurrentCreatesOfDistinctRangesAllSucceed(t *testing.T) {
	user := newUser(t)

	statuses := runParallel(t, 20, func(i int) (int, error) {
		body := fmt.Sprintf(`{"startAt":%q,"durationMinutes":30}`, at(i*60))
		return send(http.MethodPost, "/api/v1/slots", user, body)
	})

	if count(statuses, http.StatusCreated) != 20 {
		t.Errorf("statuses = %v, want 20 created", statuses)
	}
	if page := call(t, http.MethodGet, "/api/v1/slots?limit=100", &user, nil).object(t); page["total"] != float64(20) {
		t.Errorf("total = %v, want 20", page["total"])
	}
}

func TestConcurrentUpdatesOfOneSlotAreSerialized(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	path := "/api/v1/slots/" + slot["id"].(string)

	statuses := runParallel(t, 20, func(i int) (int, error) {
		status := "BUSY"
		if i%2 == 0 {
			status = "FREE"
		}
		return send(http.MethodPatch, path, user, fmt.Sprintf(`{"status":%q}`, status))
	})

	if count(statuses, http.StatusOK) != 20 {
		t.Errorf("statuses = %v, want 20 OK", statuses)
	}
}

func TestConcurrentDeletesDeleteOnce(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	path := "/api/v1/slots/" + slot["id"].(string)

	statuses := runParallel(t, 10, func(int) (int, error) { return send(http.MethodDelete, path, user, "") })

	if count(statuses, http.StatusNoContent) != 1 || count(statuses, http.StatusNotFound) != 9 {
		t.Errorf("statuses = %v, want one 204 and nine 404", statuses)
	}
}
