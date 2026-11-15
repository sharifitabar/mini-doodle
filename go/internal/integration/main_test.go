// Package integration_test runs the service against a real PostgreSQL started by Testcontainers.
// It uses the same wiring as the service binary. All tests share one container. Each test
// creates its own user, so the tests do not see each other's slots.
package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/sharifitabar/mini-doodle/go/internal/adapter/postgres"
	"github.com/sharifitabar/mini-doodle/go/internal/app"
	"github.com/sharifitabar/mini-doodle/go/internal/config"
)

var (
	pool         *pgxpool.Pool
	server       *httptest.Server
	service      *app.App
	testSettings config.Settings
)

func TestMain(m *testing.M) {
	flag.Parse() // testing.Short needs the parsed flags
	if testing.Short() {
		// The tests skip themselves in short mode because they need Docker.
		os.Exit(m.Run())
	}
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()

	container, err := tcpostgres.Run(ctx, "postgres:16",
		tcpostgres.WithDatabase("minidoodle_go"),
		tcpostgres.WithUsername("minidoodle"),
		tcpostgres.WithPassword("minidoodle"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").WithOccurrence(2)),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, "start PostgreSQL:", err)
		return 1
	}
	defer func() { _ = testcontainers.TerminateContainer(container) }()

	conn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintln(os.Stderr, "connection string:", err)
		return 1
	}
	if _, err := postgres.Migrate(ctx, conn); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		return 1
	}
	pool, err = postgres.NewPool(ctx, conn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pool:", err)
		return 1
	}
	defer pool.Close()

	// The defaults of the service: the limits of the Java service and the default outbox settings.
	testSettings, err = config.Load(func(string) string { return "" })
	if err != nil {
		fmt.Fprintln(os.Stderr, "settings:", err)
		return 1
	}
	service = app.New(pool, testSettings, publisher)
	server = httptest.NewServer(service.Handler)
	defer server.Close()

	return m.Run()
}

// requireDocker skips a test in short mode.
func requireDocker(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker")
	}
}

// newUser creates a user with a calendar and returns the user id.
func newUser(t *testing.T) uuid.UUID {
	t.Helper()
	requireDocker(t)
	ctx := context.Background()
	user, calendar := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, "INSERT INTO users (id, display_name) VALUES ($1, 'Test User')", user); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO calendars (id, user_id) VALUES ($1, $2)", calendar, user); err != nil {
		t.Fatalf("insert calendar: %v", err)
	}
	return user
}

// reply is one HTTP response with its body.
type reply struct {
	status int
	header http.Header
	body   []byte
}

// json decodes the body into a map. It fails the test when the body is not a JSON object.
func (r reply) object(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(r.body, &out); err != nil {
		t.Fatalf("body is not a JSON object: %v\n%s", err, r.body)
	}
	return out
}

// call sends one request as the user. A nil user sends no X-User-Id header.
func call(t *testing.T, method, path string, user *uuid.UUID, body any) reply {
	t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = bytes.NewBufferString(b)
	default:
		encoded, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, server.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if user != nil {
		req.Header.Set("X-User-Id", user.String())
	}
	if reader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{status: resp.StatusCode, header: resp.Header, body: data}
}

// base is the first day of the test schedule. It lies in the future of the real clock.
var base = time.Now().UTC().AddDate(1, 0, 0).Truncate(24 * time.Hour).Add(9 * time.Hour)

// at returns the instant that lies the given number of minutes after base, as RFC 3339 text.
func at(minutes int) string {
	return base.Add(time.Duration(minutes) * time.Minute).Format(time.RFC3339)
}

// createSlot creates a slot and fails the test when the service does not answer 201.
func createSlot(t *testing.T, user uuid.UUID, startMinutes, durationMinutes int) map[string]any {
	t.Helper()
	r := call(t, http.MethodPost, "/api/v1/slots", &user,
		map[string]any{"startAt": at(startMinutes), "durationMinutes": durationMinutes})
	if r.status != http.StatusCreated {
		t.Fatalf("create slot: status %d, body %s", r.status, r.body)
	}
	return r.object(t)
}
