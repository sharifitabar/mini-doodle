package integration_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/sharifitabar/mini-doodle/go/internal/adapter/observability"
	"github.com/sharifitabar/mini-doodle/go/internal/adapter/outbox"
	"github.com/sharifitabar/mini-doodle/go/internal/application"
)

// newRelay builds a relay of its own with the default settings of the service. A test changes the
// configuration through the argument.
func newRelay(t *testing.T, target application.EventPublisher, change func(*outbox.Config), logger *slog.Logger) *outbox.Relay {
	t.Helper()
	cfg := outbox.Config{
		PollInterval:    20 * time.Millisecond,
		CleanupInterval: time.Hour,
		BatchSize:       testSettings.OutboxBatchSize,
		MaxAttempts:     testSettings.OutboxMaxAttempts,
		Retention:       testSettings.OutboxRetention,
	}
	if change != nil {
		change(&cfg)
	}
	return outbox.NewRelay(pool, target, observability.New(), cfg, logger)
}

// logEntry is one entry that captureLog collected.
type logEntry struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

type captureLog struct {
	mu      *sync.Mutex
	entries *[]logEntry
	attrs   []slog.Attr
}

func newCaptureLog() (*captureLog, func() []logEntry) {
	c := &captureLog{mu: &sync.Mutex{}, entries: &[]logEntry{}}
	return c, func() []logEntry {
		c.mu.Lock()
		defer c.mu.Unlock()
		return append([]logEntry(nil), *c.entries...)
	}
}

func (c *captureLog) Enabled(context.Context, slog.Level) bool { return true }

func (c *captureLog) Handle(_ context.Context, r slog.Record) error {
	attrs := map[string]string{}
	for _, a := range c.attrs {
		attrs[a.Key] = a.Value.String()
	}
	r.Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value.String(); return true })
	c.mu.Lock()
	defer c.mu.Unlock()
	*c.entries = append(*c.entries, logEntry{level: r.Level, msg: r.Message, attrs: attrs})
	return nil
}

func (c *captureLog) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &captureLog{mu: c.mu, entries: c.entries, attrs: append(append([]slog.Attr(nil), c.attrs...), attrs...)}
}

func (c *captureLog) WithGroup(string) slog.Handler { return c }

// slotWithEvents creates a slot and changes it, so that it has the given number of events (1 to 3).
func slotWithEvents(t *testing.T, user uuid.UUID, startMinutes, events int) (slot map[string]any, id uuid.UUID) {
	t.Helper()
	slot = createSlot(t, user, startMinutes, 30)
	id = uuid.MustParse(slot["id"].(string))
	if events >= 2 {
		call(t, http.MethodPatch, "/api/v1/slots/"+id.String(), &user, map[string]any{"durationMinutes": 45})
	}
	if events >= 3 {
		call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)
	}
	return slot, id
}

func rowByType(t *testing.T, rows []outboxRow, position int) outboxRow {
	t.Helper()
	if position >= len(rows) {
		t.Fatalf("only %d rows, want a row at position %d", len(rows), position)
	}
	return rows[position]
}

func TestTheRelayDeliversOneEventForEachSlotInEachPollInCaptureOrder(t *testing.T) {
	drain(t)
	user := newUser(t)
	_, id := slotWithEvents(t, user, 0, 3)

	for want := 1; want <= 3; want++ {
		pollOnce(t)
		if _, published := publisher.forAggregate(id); len(published) != want {
			t.Fatalf("after poll %d: %d events delivered, want %d (one event for each slot in each poll)", want, len(published), want)
		}
	}
	pollOnce(t)

	_, published := publisher.forAggregate(id)
	got := make([]string, 0, 3)
	for _, m := range published {
		got = append(got, m.EventType)
	}
	if strings.Join(got, ",") != "slot.created,slot.updated,meeting.booked" {
		t.Errorf("delivery order = %v", got)
	}
	for _, r := range outboxRows(t, "aggregate_id = $1", id) {
		if r.state != "PUBLISHED" || r.publishedAt == nil || r.attempts != 0 || r.failedAt != nil {
			t.Errorf("%s: %+v, want PUBLISHED with a published time", r.eventType, r)
		}
	}
	if len(published) != 3 {
		t.Errorf("a fourth poll delivered more events: %d", len(published))
	}
}

func TestAFailedDeliveryIsCountedAndRetriedUntilTheLimit(t *testing.T) {
	drain(t)
	user := newUser(t)
	_, id := slotWithEvents(t, user, 0, 2)
	first := rowByType(t, outboxRows(t, "aggregate_id = $1", id), 0)
	publisher.failWhen(t, func(m application.OutboxMessage) error {
		if m.EventID == first.eventID {
			return errors.New("the target is down")
		}
		return nil
	})

	for attempt := 1; attempt <= 4; attempt++ {
		pollOnce(t)
		row := outboxRows(t, "event_id = $1", first.eventID)[0]
		if row.state != "PENDING" || row.attempts != attempt || row.failedAt != nil ||
			row.lastError == nil || *row.lastError != "the target is down" {
			t.Fatalf("after failure %d: %+v, want PENDING with %d attempts and the error text", attempt, row, attempt)
		}
	}

	pollOnce(t) // the fifth failure
	row := outboxRows(t, "event_id = $1", first.eventID)[0]
	if row.state != "FAILED" || row.attempts != 5 || row.failedAt == nil {
		t.Fatalf("after the fifth failure: %+v, want FAILED with 5 attempts and a failed time", row)
	}

	for i := 0; i < 3; i++ {
		pollOnce(t)
	}
	attempts, _ := publisher.forAggregate(id)
	var forFirst, forSecond int
	for _, m := range attempts {
		if m.EventID == first.eventID {
			forFirst++
		} else {
			forSecond++
		}
	}
	if forFirst != 5 {
		t.Errorf("%d delivery attempts of the failed event, want 5 (it must not be tried again)", forFirst)
	}
	if forSecond != 0 {
		t.Errorf("%d delivery attempts of the later event, want 0 (the failed event blocks it)", forSecond)
	}
}

func TestAFailedEventBlocksOnlyItsOwnSlot(t *testing.T) {
	drain(t)
	user := newUser(t)
	_, blocked := slotWithEvents(t, user, 0, 2)
	_, free := slotWithEvents(t, user, 120, 2)
	firstOfBlocked := rowByType(t, outboxRows(t, "aggregate_id = $1", blocked), 0)
	publisher.failWhen(t, func(m application.OutboxMessage) error {
		if m.EventID == firstOfBlocked.eventID {
			return errors.New("rejected")
		}
		return nil
	})

	for i := 0; i < 8; i++ {
		pollOnce(t)
	}

	for _, r := range outboxRows(t, "aggregate_id = $1", free) {
		if r.state != "PUBLISHED" {
			t.Errorf("the other slot: %s is %s, want PUBLISHED", r.eventType, r.state)
		}
	}
	rows := outboxRows(t, "aggregate_id = $1", blocked)
	if rows[0].state != "FAILED" || rows[1].state != "PENDING" || rows[1].attempts != 0 {
		t.Errorf("blocked slot: %s/%d and %s/%d, want FAILED and an untouched PENDING successor",
			rows[0].state, rows[0].attempts, rows[1].state, rows[1].attempts)
	}

	// A restart does not release the blocker: a new relay reads the same rows.
	restarted := newRelay(t, publisher, nil, nil)
	if _, err := restarted.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if again := outboxRows(t, "aggregate_id = $1", blocked); again[1].state != "PENDING" || again[1].attempts != 0 {
		t.Errorf("after a restart the successor is %s with %d attempts, want PENDING and 0", again[1].state, again[1].attempts)
	}
}

// Specification 009, FR-004: blocked events must not use the batch. Three slots are blocked by a
// failed event. A fourth slot is free. A batch of 2 must still reach the free slot.
func TestBlockedEventsDoNotUseTheBatch(t *testing.T) {
	drain(t)
	user := newUser(t)
	for i := 0; i < 3; i++ {
		_, id := slotWithEvents(t, user, i*60, 2)
		first := rowByType(t, outboxRows(t, "aggregate_id = $1", id), 0)
		if _, err := pool.Exec(context.Background(),
			"UPDATE outbox_events SET state = 'FAILED', attempts = 5, failed_at = now() WHERE id = $1", first.id); err != nil {
			t.Fatal(err)
		}
	}
	_, free := slotWithEvents(t, user, 600, 1)
	small := newRelay(t, publisher, func(c *outbox.Config) { c.BatchSize = 2 }, nil)

	if _, err := small.PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	if _, published := publisher.forAggregate(free); len(published) != 1 {
		t.Errorf("the free slot got %d events, want 1: blocked events used the batch", len(published))
	}
}

func TestPendingEventsAreDeliveredAfterARestart(t *testing.T) {
	drain(t)
	user := newUser(t)
	_, id := slotWithEvents(t, user, 0, 2)
	local := &recordingPublisher{}
	restarted := newRelay(t, local, nil, nil) // a new relay instance, as after a restart

	for i := 0; i < 2; i++ {
		if _, err := restarted.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	_, published := local.forAggregate(id)
	if len(published) != 2 || published[0].EventType != "slot.created" || published[1].EventType != "slot.updated" {
		t.Errorf("delivered after the restart: %v", published)
	}
}

// Two relay instances read the same table. SKIP LOCKED must give each event to one of them.
func TestTwoRelaysNeverDeliverTheSameEventTwice(t *testing.T) {
	drain(t)
	user := newUser(t)
	var ids []uuid.UUID
	for i := 0; i < 40; i++ {
		_, id := slotWithEvents(t, user, i*60, 2)
		ids = append(ids, id)
	}

	var wg sync.WaitGroup
	for r := 0; r < 2; r++ {
		relay := newRelay(t, publisher, nil, nil)
		wg.Add(1)
		go func() {
			defer wg.Done()
			idle := 0
			for idle < 5 {
				n, err := relay.PollOnce(context.Background())
				if err != nil {
					t.Errorf("PollOnce: %v", err)
					return
				}
				if n == 0 {
					idle++
					time.Sleep(10 * time.Millisecond)
				} else {
					idle = 0
				}
			}
		}()
	}
	wg.Wait()
	drain(t)

	delivered := publisher.publishedIDs()
	for _, id := range ids {
		for _, r := range outboxRows(t, "aggregate_id = $1", id) {
			if r.state != "PUBLISHED" {
				t.Errorf("%s of %v is %s", r.eventType, id, r.state)
			}
			if n := delivered[r.eventID]; n != 1 {
				t.Errorf("event %v was delivered %d times, want 1", r.eventID, n)
			}
		}
	}
}

func TestRunDeliversInTheBackgroundAndStopsWithTheContext(t *testing.T) {
	drain(t)
	user := newUser(t)
	local := &recordingPublisher{}
	relay := newRelay(t, local, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { relay.Run(ctx); close(done) }()
	defer cancel()

	_, id := slotWithEvents(t, user, 0, 2)

	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, published := local.forAggregate(id); len(published) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the relay did not deliver the events in the background")
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the context ended")
	}
}

// blockingPublisher holds every delivery until the test releases it.
type blockingPublisher struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingPublisher) Publish(ctx context.Context, _ application.OutboxMessage) error {
	b.once.Do(func() { close(b.started) })
	select {
	case <-b.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Success criterion SC-003: a request completes before its delivery starts, and no request waits
// for a delivery.
func TestARequestDoesNotWaitForADelivery(t *testing.T) {
	drain(t)
	user := newUser(t)
	blocking := &blockingPublisher{started: make(chan struct{}), release: make(chan struct{})}
	relay := newRelay(t, blocking, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { relay.Run(ctx); close(done) }()
	defer func() {
		close(blocking.release)
		cancel()
		<-done
	}()

	_, _ = slotWithEvents(t, user, 0, 1)
	select {
	case <-blocking.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the relay did not start a delivery")
	}

	// The relay is now inside a delivery that does not return. Requests must still complete.
	start := time.Now()
	slot := createSlot(t, user, 600, 30)
	call(t, http.MethodPatch, "/api/v1/slots/"+slot["id"].(string), &user, map[string]any{"durationMinutes": 45})
	call(t, http.MethodGet, "/api/v1/slots?limit=5", &user, nil)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("requests took %v while a delivery was blocked", elapsed)
	}
}

func TestMetricsFollowTheDelivery(t *testing.T) {
	drain(t)
	user := newUser(t)
	before, _ := scrape(t)
	_, id := slotWithEvents(t, user, 0, 2)
	updated := rowByType(t, outboxRows(t, "aggregate_id = $1", id), 1)

	pollOnce(t) // delivers slot.created
	failOnce := true
	publisher.failWhen(t, func(m application.OutboxMessage) error {
		if m.EventID == updated.eventID && failOnce {
			failOnce = false
			return errors.New("first try fails")
		}
		return nil
	})
	pollOnce(t) // slot.updated fails once
	mid, _ := scrape(t)
	pollOnce(t) // slot.updated succeeds
	after, _ := scrape(t)

	if got := total(mid, "minidoodle_outbox_failed_total") - total(before, "minidoodle_outbox_failed_total"); got != 1 {
		t.Errorf("failed attempts changed by %v, want 1", got)
	}
	if got := total(after, "minidoodle_outbox_published_total") - total(before, "minidoodle_outbox_published_total"); got != 2 {
		t.Errorf("published events changed by %v, want 2", got)
	}
	if got, want := total(after, "minidoodle_outbox_pending"), float64(countRows(t, "SELECT count(*) FROM outbox_events WHERE state = 'PENDING'")); got != want {
		t.Errorf("the pending gauge = %v, the table holds %v pending events", got, want)
	}
	if got := total(mid, "minidoodle_outbox_pending"); got < 1 {
		t.Errorf("the pending gauge = %v while a failed delivery waits, want at least 1", got)
	}
}

func TestTheRelayWritesTheLogOfTheDeliveryContract(t *testing.T) {
	drain(t)
	user := newUser(t)
	handler, entries := newCaptureLog()
	logger := slog.New(handler)
	relay := newRelay(t, outbox.NewLogPublisher(logger), nil, logger)
	_, id := slotWithEvents(t, user, 0, 3)

	for i := 0; i < 3; i++ {
		if _, err := relay.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	rows := outboxRows(t, "aggregate_id = $1", id)
	seen := map[string]int{}
	for _, e := range entries() {
		if e.attrs["logger"] != outbox.LoggerName {
			t.Errorf("an entry has logger %q: %s", e.attrs["logger"], e.msg)
		}
		if e.level == slog.LevelInfo && strings.HasPrefix(e.msg, "event=event.published ") {
			for _, r := range rows {
				if strings.Contains(e.msg, "event_id="+r.eventID.String()+" ") {
					seen[r.eventID.String()]++
				}
			}
			if strings.Contains(e.msg, "Sprint planning") || strings.Contains(e.msg, "payload") {
				t.Errorf("an information entry shows the payload: %s", e.msg)
			}
		}
	}
	for _, r := range rows {
		if seen[r.eventID.String()] != 1 {
			t.Errorf("%s has %d information entries, want exactly 1", r.eventType, seen[r.eventID.String()])
		}
		wantPrefix := fmt.Sprintf("event=event.published event_id=%s type=%s schema_version=1 aggregate_type=slot aggregate_id=%s calendar_id=%s occurred_at=",
			r.eventID, r.eventType, r.aggregateID, r.calendarID)
		found := false
		for _, e := range entries() {
			found = found || strings.HasPrefix(e.msg, wantPrefix)
		}
		if !found {
			t.Errorf("no entry starts with %q", wantPrefix)
		}
	}
	var payloads int
	for _, e := range entries() {
		if e.level == slog.LevelDebug && strings.HasPrefix(e.msg, "event=event.payload ") {
			payloads++
		}
	}
	if payloads != 3 {
		t.Errorf("%d payload entries at the debug level, want 3", payloads)
	}
}

type failingPublisher struct{ err error }

func (f failingPublisher) Publish(context.Context, application.OutboxMessage) error { return f.err }

func TestAFailedAttemptWritesAWarningWithTheAttemptNumber(t *testing.T) {
	drain(t)
	user := newUser(t)
	handler, entries := newCaptureLog()
	relay := newRelay(t, failingPublisher{err: errors.New("boom")}, nil, slog.New(handler))
	_, id := slotWithEvents(t, user, 0, 1)
	row := outboxRows(t, "aggregate_id = $1", id)[0]

	for i := 0; i < 2; i++ {
		if _, err := relay.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	var warnings []logEntry
	for _, e := range entries() {
		if e.level == slog.LevelWarn {
			warnings = append(warnings, e)
		}
	}
	if len(warnings) != 2 {
		t.Fatalf("%d warnings, want 2", len(warnings))
	}
	for i, w := range warnings {
		want := fmt.Sprintf("event=outbox.delivery_failed event_id=%s attempt=%d error=boom", row.eventID, i+1)
		if w.msg != want || w.attrs["logger"] != outbox.LoggerName {
			t.Errorf("warning %d = %q (logger %q), want %q", i+1, w.msg, w.attrs["logger"], want)
		}
	}
}

// A publisher that panics must not stop the relay. The attempt counts as failed.
func TestAPanicOfThePublisherCountsAsAFailedAttempt(t *testing.T) {
	drain(t)
	user := newUser(t)
	relay := newRelay(t, panicPublisher{}, nil, nil)
	_, id := slotWithEvents(t, user, 0, 1)

	if _, err := relay.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce must survive a panic: %v", err)
	}

	row := outboxRows(t, "aggregate_id = $1", id)[0]
	if row.state != "PENDING" || row.attempts != 1 || row.lastError == nil || !strings.Contains(*row.lastError, "panicked") {
		t.Errorf("row = %+v, want one failed attempt with a panic message", row)
	}
}

type panicPublisher struct{}

func (panicPublisher) Publish(context.Context, application.OutboxMessage) error { panic("kaboom") }
