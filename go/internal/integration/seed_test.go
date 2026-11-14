package integration_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/sharifitabar/mini-doodle/go/internal/adapter/postgres"
)

func TestSeedDemoDataIsIdempotentAndCreatesNoSlot(t *testing.T) {
	requireDocker(t)
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		if err := postgres.SeedDemoData(ctx, pool); err != nil {
			t.Fatalf("seed run %d: %v", i+1, err)
		}
	}

	var users, calendars, slots int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE id = $1", postgres.DemoUserID).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM calendars WHERE id = $1 AND user_id = $2",
		postgres.DemoCalendarID, postgres.DemoUserID).Scan(&calendars); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM time_slots WHERE calendar_id = $1",
		postgres.DemoCalendarID).Scan(&slots); err != nil {
		t.Fatal(err)
	}
	if users != 1 || calendars != 1 || slots != 0 {
		t.Errorf("users = %d, calendars = %d, slots = %d, want 1, 1, 0", users, calendars, slots)
	}

	demo := postgres.DemoUserID
	r := call(t, http.MethodGet, "/api/v1/slots", &demo, nil)
	if r.status != http.StatusOK || r.object(t)["total"] != float64(0) {
		t.Errorf("demo user list: %d %s", r.status, r.body)
	}
}
