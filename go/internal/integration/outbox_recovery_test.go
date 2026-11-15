package integration_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/sharifitabar/mini-doodle/go/internal/adapter/outbox"
	"github.com/sharifitabar/mini-doodle/go/internal/application"
)

// The SQL files of the operator runbook (docs/operations/outbox-recovery.md), relative to this package.
const (
	recoverSQLFile     = "../../../ops/outbox/recover.sql"
	diagnosticsSQLFile = "../../../ops/outbox/diagnostics.sql"
)

// recoverEvent runs the recovery procedure for one event, as the runbook says: set the event id,
// then run the SQL file.
func recoverEvent(t *testing.T, eventID uuid.UUID) {
	t.Helper()
	script, err := os.ReadFile(recoverSQLFile)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, "SET app.outbox_recovery_event_id = '"+eventID.String()+"'"); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = conn.Exec(ctx, "RESET app.outbox_recovery_event_id") }()
	if _, err := conn.Exec(ctx, string(script)); err != nil {
		t.Fatalf("recover.sql: %v", err)
	}
}

// failedEvent returns a slot with two events whose first event reached FAILED, and that event.
func failedEvent(t *testing.T) (id uuid.UUID, failed outboxRow) {
	t.Helper()
	drain(t)
	user := newUser(t)
	_, id = slotWithEvents(t, user, 0, 2)
	failed = rowByType(t, outboxRows(t, "aggregate_id = $1", id), 0)
	publisher.failWhen(t, func(m application.OutboxMessage) error {
		if m.EventID == failed.eventID {
			return errors.New("the target rejects the event")
		}
		return nil
	})
	for i := 0; i < 7; i++ {
		pollOnce(t)
	}
	if got := outboxRows(t, "event_id = $1", failed.eventID)[0]; got.state != "FAILED" || got.attempts != 5 {
		t.Fatalf("the event must be FAILED after 5 attempts: %+v", got)
	}
	return id, failed
}

func healPublisher(t *testing.T) {
	t.Helper()
	publisher.failWhen(t, func(application.OutboxMessage) error { return nil })
}

func TestRecoveryStartsANewCycleAndKeepsTheEvent(t *testing.T) {
	id, failed := failedEvent(t)
	before, _ := scrape(t)

	recoverEvent(t, failed.eventID)

	row := outboxRows(t, "event_id = $1", failed.eventID)[0]
	if row.state != "PENDING" || row.attempts != 0 || row.lastError != nil || row.failedAt != nil || row.publishedAt != nil {
		t.Errorf("after recovery: %+v, want PENDING with the delivery data cleared", row)
	}
	if row.id != failed.id || row.eventID != failed.eventID || row.payloadText != failed.payloadText ||
		!row.occurredAt.Equal(failed.occurredAt) || row.eventType != failed.eventType {
		t.Errorf("recovery must keep the sequence, the identity, and the content:\n before %+v\n after  %+v", failed, row)
	}

	healPublisher(t)
	pollOnce(t)
	rows := outboxRows(t, "aggregate_id = $1", id)
	if rows[0].state != "PUBLISHED" || rows[1].state != "PENDING" || rows[1].attempts != 0 {
		t.Errorf("one poll after recovery: %s and %s, want the original PUBLISHED and its successor still PENDING",
			rows[0].state, rows[1].state)
	}
	pollOnce(t)
	if rows := outboxRows(t, "aggregate_id = $1", id); rows[1].state != "PUBLISHED" {
		t.Errorf("a later poll must deliver the successor, got %s", rows[1].state)
	}

	after, _ := scrape(t)
	if total(after, "minidoodle_outbox_failed_total") < total(before, "minidoodle_outbox_failed_total") {
		t.Error("recovery must not decrease the cumulative failed counter")
	}
	if total(after, "minidoodle_outbox_published_total") < total(before, "minidoodle_outbox_published_total")+2 {
		t.Error("the published counter must count the two deliveries after recovery")
	}
}

// Each recovery starts a new cycle of attempts (FR-010 of specification 009).
func TestRecoveryGivesAFullNewCycleOfAttempts(t *testing.T) {
	_, failed := failedEvent(t) // the publisher still rejects this event

	recoverEvent(t, failed.eventID)
	for attempt := 1; attempt <= 4; attempt++ {
		pollOnce(t)
		if row := outboxRows(t, "event_id = $1", failed.eventID)[0]; row.state != "PENDING" || row.attempts != attempt {
			t.Fatalf("attempt %d of the new cycle: %+v, want PENDING with %d attempts", attempt, row, attempt)
		}
	}
	pollOnce(t)

	if row := outboxRows(t, "event_id = $1", failed.eventID)[0]; row.state != "FAILED" || row.attempts != 5 {
		t.Errorf("after the fifth attempt of the new cycle: %+v, want FAILED", row)
	}
}

func TestRecoveryChangesNothingForAnEventThatIsNotFailed(t *testing.T) {
	drain(t)
	user := newUser(t)
	_, id := slotWithEvents(t, user, 0, 2)
	pending := outboxRows(t, "aggregate_id = $1", id)
	publisher.failWhen(t, func(m application.OutboxMessage) error { return errors.New("down") })
	pollOnce(t) // one failed attempt: the first event is PENDING with 1 attempt
	attemptedBefore := outboxRows(t, "event_id = $1", pending[0].eventID)[0]
	published := outboxRows(t, "event_id = $1", pending[1].eventID)[0]

	recoverEvent(t, pending[0].eventID) // not FAILED
	recoverEvent(t, pending[1].eventID) // not FAILED
	recoverEvent(t, uuid.New())         // unknown

	after := outboxRows(t, "event_id = $1", pending[0].eventID)[0]
	if after.attempts != attemptedBefore.attempts || after.state != "PENDING" || after.lastError == nil {
		t.Errorf("a pending event must stay as it is: before %+v, after %+v", attemptedBefore, after)
	}
	if again := outboxRows(t, "event_id = $1", pending[1].eventID)[0]; again.attempts != published.attempts || again.state != published.state {
		t.Errorf("a successor must stay as it is: %+v", again)
	}
}

func TestDiagnosticsShowTheBlockedEventAndItsBlocker(t *testing.T) {
	id, failed := failedEvent(t)
	successor := outboxRows(t, "aggregate_id = $1", id)[1]
	script, err := os.ReadFile(diagnosticsSQLFile)
	if err != nil {
		t.Fatal(err)
	}
	var statements []string
	for _, s := range strings.Split(string(script), ";") {
		if strings.TrimSpace(s) != "" {
			statements = append(statements, s)
		}
	}
	if len(statements) != 2 {
		t.Fatalf("diagnostics.sql has %d statements, want 2", len(statements))
	}

	counts, err := pool.Query(context.Background(), statements[0])
	if err != nil {
		t.Fatal(err)
	}
	sawFailed := false
	for counts.Next() {
		var state string
		var n int
		if err := counts.Scan(&state, &n); err != nil {
			t.Fatal(err)
		}
		sawFailed = sawFailed || (state == "FAILED" && n >= 1)
	}
	counts.Close()
	if !sawFailed {
		t.Error("the first result must count the FAILED event")
	}

	rows, err := pool.Query(context.Background(), statements[1])
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var (
			rowID                           int64
			eventID, aggregateID, blockerID uuid.UUID
			aggregateType, blockerState     string
			attempts                        int
			lastError                       *string
			failedAt                        *time.Time
		)
		if err := rows.Scan(&rowID, &eventID, &aggregateType, &aggregateID, &blockerID, &blockerState, &attempts, &lastError, &failedAt); err != nil {
			t.Fatal(err)
		}
		if eventID == successor.eventID {
			found = true
			if blockerID != failed.eventID || blockerState != "FAILED" || attempts != 5 || lastError == nil ||
				*lastError != "the target rejects the event" || failedAt == nil {
				t.Errorf("blocker = %v %s %d %v %v", blockerID, blockerState, attempts, lastError, failedAt)
			}
		}
	}
	if !found {
		t.Error("the second result must list the blocked successor with its earliest blocker")
	}
}

// insertEvent adds a row of the given state for a slot that no use case knows. The aggregate is new,
// so the row does not block or change any other event.
func insertEvent(t *testing.T, state string, publishedAgo, createdAgo time.Duration) uuid.UUID {
	t.Helper()
	eventID := uuid.New()
	var published, failed *time.Time
	switch state {
	case "PUBLISHED":
		p := time.Now().Add(-publishedAgo)
		published = &p
	case "FAILED":
		f := time.Now().Add(-publishedAgo)
		failed = &f
	}
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO outbox_events (event_id, event_type, schema_version, aggregate_type, aggregate_id, calendar_id,
		                           occurred_at, payload, state, attempts, published_at, failed_at, created_at)
		VALUES ($1, 'slot.created', 1, 'slot', $2, $3, now(),
		        '{"start_at":"2030-01-01T00:00:00Z","duration_minutes":30,"status":"FREE"}'::jsonb, $4, 0, $5, $6, $7)`,
		eventID, uuid.New(), uuid.New(), state, published, failed, time.Now().Add(-createdAgo)); err != nil {
		t.Fatalf("insert a %s event: %v", state, err)
	}
	return eventID
}

func exists(t *testing.T, eventID uuid.UUID) bool {
	t.Helper()
	return len(outboxRows(t, "event_id = $1", eventID)) == 1
}

func TestCleanupRemovesOldPublishedEventsOnly(t *testing.T) {
	drain(t)
	// Rows of older tests that this test does not own must not be old enough to matter.
	handler, entries := newCaptureLog()
	relay := newRelay(t, publisher, nil, slog.New(handler))
	oldPublished := insertEvent(t, "PUBLISHED", 8*24*time.Hour, 9*24*time.Hour)
	recentPublished := insertEvent(t, "PUBLISHED", 24*time.Hour, 2*24*time.Hour)
	oldFailed := insertEvent(t, "FAILED", 30*24*time.Hour, 31*24*time.Hour)
	oldPending := insertEvent(t, "PENDING", 0, 30*24*time.Hour)

	removed, err := relay.CleanupOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if removed != 1 {
		t.Errorf("removed %d events, want 1", removed)
	}
	if exists(t, oldPublished) {
		t.Error("a published event older than 7 days must be removed")
	}
	for name, id := range map[string]uuid.UUID{"recent published": recentPublished, "old failed": oldFailed, "old pending": oldPending} {
		if !exists(t, id) {
			t.Errorf("the %s event must stay", name)
		}
	}
	var logged []string
	for _, e := range entries() {
		if e.level == slog.LevelDebug {
			logged = append(logged, e.msg)
			if e.attrs["logger"] != outbox.LoggerName {
				t.Errorf("logger = %q", e.attrs["logger"])
			}
		}
	}
	if len(logged) != 1 || logged[0] != "event=outbox.cleanup removed=1" {
		t.Errorf("debug entries = %v, want [event=outbox.cleanup removed=1]", logged)
	}
}

func TestCleanupWritesNoEntryWhenItRemovesNothing(t *testing.T) {
	drain(t)
	handler, entries := newCaptureLog()
	relay := newRelay(t, publisher, nil, slog.New(handler))
	recent := insertEvent(t, "PUBLISHED", time.Hour, time.Hour)

	removed, err := relay.CleanupOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if removed != 0 || !exists(t, recent) || len(entries()) != 0 {
		t.Errorf("removed %d, recent exists %v, entries %v", removed, exists(t, recent), entries())
	}
}

func TestCleanupIsBoundedForEachRun(t *testing.T) {
	drain(t)
	relay := newRelay(t, publisher, nil, nil)
	if _, err := relay.CleanupOnce(context.Background()); err != nil { // clear rows that other tests left behind
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO outbox_events (event_id, event_type, schema_version, aggregate_type, aggregate_id, calendar_id,
		                           occurred_at, payload, state, attempts, published_at)
		SELECT gen_random_uuid(), 'slot.created', 1, 'slot', gen_random_uuid(), gen_random_uuid(), now(),
		       '{"start_at":"2030-01-01T00:00:00Z","duration_minutes":30,"status":"FREE"}'::jsonb,
		       'PUBLISHED', 0, now() - interval '10 days'
		  FROM generate_series(1, 1001)`); err != nil {
		t.Fatal(err)
	}

	first, err := relay.CleanupOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := relay.CleanupOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if first != 1000 || second != 1 {
		t.Errorf("the runs removed %d and %d events, want 1000 and 1", first, second)
	}
}

func TestCleanupUsesTheRetentionOfTheRelay(t *testing.T) {
	drain(t)
	relay := newRelay(t, publisher, func(c *outbox.Config) { c.Retention = time.Hour }, nil)
	old := insertEvent(t, "PUBLISHED", 2*time.Hour, 3*time.Hour)
	fresh := insertEvent(t, "PUBLISHED", 30*time.Minute, time.Hour)

	if _, err := relay.CleanupOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	if exists(t, old) || !exists(t, fresh) {
		t.Errorf("old exists %v, fresh exists %v, want false and true", exists(t, old), exists(t, fresh))
	}
}
