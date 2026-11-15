package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/sharifitabar/mini-doodle/go/internal/adapter/postgres"
	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// eventSchemaFile is the JSON schema of a calendar event, from specification 008.
const eventSchemaFile = "../../../specs/008-domain-event-outbox/contracts/outbox-event.schema.json"

// recordingPublisher is the delivery target of the integration tests. It records each attempt and
// can fail on demand. The service and the tests share it.
type recordingPublisher struct {
	mu        sync.Mutex
	attempts  []application.OutboxMessage
	published []application.OutboxMessage
	failIf    func(application.OutboxMessage) error
}

var publisher = &recordingPublisher{}

func (p *recordingPublisher) Publish(_ context.Context, m application.OutboxMessage) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.attempts = append(p.attempts, m)
	if p.failIf != nil {
		if err := p.failIf(m); err != nil {
			return err
		}
	}
	p.published = append(p.published, m)
	return nil
}

// failWhen makes the publisher fail for the events that the function selects. The test restores the
// publisher when it ends.
func (p *recordingPublisher) failWhen(t *testing.T, fn func(application.OutboxMessage) error) {
	t.Helper()
	p.mu.Lock()
	p.failIf = fn
	p.mu.Unlock()
	t.Cleanup(func() {
		p.mu.Lock()
		p.failIf = nil
		p.mu.Unlock()
	})
}

func (p *recordingPublisher) forAggregate(aggregate uuid.UUID) (attempts, published []application.OutboxMessage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, m := range p.attempts {
		if m.AggregateID == aggregate {
			attempts = append(attempts, m)
		}
	}
	for _, m := range p.published {
		if m.AggregateID == aggregate {
			published = append(published, m)
		}
	}
	return attempts, published
}

func (p *recordingPublisher) publishedIDs() map[uuid.UUID]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	counts := map[uuid.UUID]int{}
	for _, m := range p.published {
		counts[m.EventID]++
	}
	return counts
}

// outboxRow is one row of outbox_events.
type outboxRow struct {
	id            int64
	eventID       uuid.UUID
	eventType     string
	schemaVersion int
	aggregateType string
	aggregateID   uuid.UUID
	calendarID    uuid.UUID
	occurredAt    time.Time
	payload       map[string]any
	payloadText   string
	state         string
	attempts      int
	lastError     *string
	publishedAt   *time.Time
	failedAt      *time.Time
}

const outboxColumns = `id, event_id, event_type, schema_version, aggregate_type, aggregate_id,
	calendar_id, occurred_at, payload::text, state, attempts, last_error, published_at, failed_at`

// outboxRows returns the rows that match the condition, in capture order.
func outboxRows(t *testing.T, condition string, args ...any) []outboxRow {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		"SELECT "+outboxColumns+" FROM outbox_events WHERE "+condition+" ORDER BY id", args...)
	if err != nil {
		t.Fatalf("select outbox rows: %v", err)
	}
	defer rows.Close()

	var out []outboxRow
	for rows.Next() {
		var r outboxRow
		var calendar *uuid.UUID
		if err := rows.Scan(&r.id, &r.eventID, &r.eventType, &r.schemaVersion, &r.aggregateType, &r.aggregateID,
			&calendar, &r.occurredAt, &r.payloadText, &r.state, &r.attempts, &r.lastError, &r.publishedAt, &r.failedAt); err != nil {
			t.Fatalf("scan an outbox row: %v", err)
		}
		if calendar != nil {
			r.calendarID = *calendar
		}
		if err := json.Unmarshal([]byte(r.payloadText), &r.payload); err != nil {
			t.Fatalf("the payload is not a JSON object: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func eventsOf(t *testing.T, slotID string) []outboxRow {
	t.Helper()
	return outboxRows(t, "aggregate_id = $1", uuid.MustParse(slotID))
}

func typesOf(rows []outboxRow) []string {
	types := make([]string, 0, len(rows))
	for _, r := range rows {
		types = append(types, r.eventType)
	}
	return types
}

func wantTypes(t *testing.T, rows []outboxRow, want ...string) {
	t.Helper()
	if got := typesOf(rows); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("event types = %v, want %v", got, want)
	}
}

// pollOnce runs one delivery cycle of the service relay.
func pollOnce(t *testing.T) int {
	t.Helper()
	n, err := service.Relay.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce: %v", err)
	}
	return n
}

// drain delivers every eligible event, so a test starts without a backlog from other tests.
func drain(t *testing.T) {
	t.Helper()
	for i := 0; i < 2000; i++ {
		if pollOnce(t) == 0 {
			return
		}
	}
	t.Fatal("the backlog did not drain")
}

// eventDocument builds the document that a delivery adapter receives (the contract of specification 008).
func eventDocument(r outboxRow) map[string]any {
	return map[string]any{
		"event_id": r.eventID.String(), "type": r.eventType, "schema_version": r.schemaVersion,
		"aggregate_type": r.aggregateType, "aggregate_id": r.aggregateID.String(),
		"calendar_id": r.calendarID.String(), "occurred_at": r.occurredAt.UTC().Format(time.RFC3339Nano),
		"payload": r.payload,
	}
}

var (
	eventSchemaOnce sync.Once
	eventSchema     *jsonschema.Schema
	eventSchemaErr  error
)

func validateAgainstSchema(t *testing.T, r outboxRow) {
	t.Helper()
	eventSchemaOnce.Do(func() {
		compiler := jsonschema.NewCompiler()
		compiler.AssertFormat()
		eventSchema, eventSchemaErr = compiler.Compile(eventSchemaFile)
	})
	if eventSchemaErr != nil {
		t.Fatalf("compile %s: %v", eventSchemaFile, eventSchemaErr)
	}
	encoded, err := json.Marshal(eventDocument(r))
	if err != nil {
		t.Fatal(err)
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if err := eventSchema.Validate(instance); err != nil {
		t.Errorf("the %s event does not match the schema: %v\n%s", r.eventType, err, encoded)
	}
}

func calendarOfUser(t *testing.T, user uuid.UUID) uuid.UUID {
	t.Helper()
	var calendar uuid.UUID
	if err := pool.QueryRow(context.Background(), "SELECT id FROM calendars WHERE user_id = $1", user).Scan(&calendar); err != nil {
		t.Fatal(err)
	}
	return calendar
}

func TestEachFlowWritesExactlyOneEventThatMatchesTheSchema(t *testing.T) {
	user := newUser(t)
	calendar := calendarOfUser(t, user)
	slot := createSlot(t, user, 0, 30)
	id := slot["id"].(string)
	path := "/api/v1/slots/" + id

	call(t, http.MethodPatch, path, &user, map[string]any{"durationMinutes": 45, "status": "BUSY"})
	// A slot that holds a meeting cannot change, and a booking needs a FREE slot.
	call(t, http.MethodPatch, path, &user, map[string]any{"status": "FREE"})
	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)
	var meetingID uuid.UUID
	if err := pool.QueryRow(context.Background(), "SELECT id FROM meetings WHERE slot_id = $1", uuid.MustParse(id)).Scan(&meetingID); err != nil {
		t.Fatalf("the meeting must exist: %v", err)
	}
	call(t, http.MethodDelete, meetingPath(slot), &user, nil)
	call(t, http.MethodDelete, path, &user, nil)

	rows := eventsOf(t, id)
	wantTypes(t, rows, "slot.created", "slot.updated", "slot.updated", "meeting.booked", "meeting.cancelled", "slot.deleted")
	for _, r := range rows {
		validateAgainstSchema(t, r)
		if r.schemaVersion != 1 || r.aggregateType != "slot" || r.calendarID != calendar || r.state != "PENDING" || r.attempts != 0 {
			t.Errorf("%s envelope = %+v", r.eventType, r)
		}
		if r.publishedAt != nil || r.failedAt != nil || r.lastError != nil {
			t.Errorf("%s: a new event has no delivery result: %+v", r.eventType, r)
		}
	}

	created := rows[0]
	if !created.occurredAt.Equal(mustTime(t, slot["createdAt"])) {
		t.Errorf("the creation event happened at %v, the slot was created at %v", created.occurredAt, slot["createdAt"])
	}
	if created.payload["start_at"] != slot["startAt"] || created.payload["duration_minutes"] != float64(30) || created.payload["status"] != "FREE" {
		t.Errorf("slot.created payload = %v", created.payload)
	}

	firstUpdate := rows[1]
	if got := fmt.Sprint(firstUpdate.payload["changed"]); got != "[duration_minutes status]" ||
		firstUpdate.payload["duration_minutes"] != float64(45) || firstUpdate.payload["status"] != "BUSY" {
		t.Errorf("one update of two fields must give one event: %v", firstUpdate.payload)
	}
	if got := fmt.Sprint(rows[2].payload["changed"]); got != "[status]" || rows[2].payload["status"] != "FREE" {
		t.Errorf("slot.updated payload = %v", rows[2].payload)
	}

	booked := rows[3]
	if booked.payload["meeting_id"] != meetingID.String() || booked.payload["title"] != "Sprint planning" || booked.payload["participant_count"] != float64(3) {
		t.Errorf("meeting.booked payload = %v", booked.payload)
	}
	for _, secret := range []string{"Ada", "Lovelace", "ada@example.com", "guest@example.com", "Bob", "Kick off"} {
		if strings.Contains(booked.payloadText, secret) {
			t.Errorf("the payload must not hold %q: %s", secret, booked.payloadText)
		}
	}
	if rows[4].payload["meeting_id"] != meetingID.String() || len(rows[4].payload) != 1 {
		t.Errorf("meeting.cancelled payload = %v", rows[4].payload)
	}
	if deleted := rows[5].payload; deleted["status"] != "FREE" || deleted["duration_minutes"] != float64(45) || len(deleted) != 3 {
		t.Errorf("slot.deleted must hold the last values: %v", deleted)
	}
}

func TestOneUpdateOfThreeFieldsWritesOneEvent(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	id := slot["id"].(string)

	call(t, http.MethodPatch, "/api/v1/slots/"+id, &user,
		map[string]any{"startAt": at(120), "durationMinutes": 90, "status": "BUSY"})

	rows := eventsOf(t, id)
	wantTypes(t, rows, "slot.created", "slot.updated")
	if got := fmt.Sprint(rows[1].payload["changed"]); got != "[start_at duration_minutes status]" {
		t.Errorf("changed = %s, want [start_at duration_minutes status]", got)
	}
	validateAgainstSchema(t, rows[1])
}

func TestReadsWriteNoEvents(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	call(t, http.MethodPost, meetingPath(slot), &user, validMeeting)
	calendar := calendarOfUser(t, user)
	count := func() int { return len(outboxRows(t, "calendar_id = $1", calendar)) }
	before := count()

	call(t, http.MethodGet, "/api/v1/slots/"+slot["id"].(string), &user, nil)
	call(t, http.MethodGet, "/api/v1/slots?limit=10", &user, nil)
	call(t, http.MethodGet, meetingPath(slot), &user, nil)
	availability(t, &user, at(-60), at(120))

	if after := count(); after != before {
		t.Errorf("reads wrote %d events", after-before)
	}
}

func TestAnUpdateThatChangesNothingWritesNoEvent(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	id := slot["id"].(string)

	call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"status": "FREE"})
	call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"durationMinutes": 30})
	call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"startAt": at(0), "durationMinutes": 30, "status": "FREE"})

	wantTypes(t, eventsOf(t, id), "slot.created")
}

func TestFailedOperationsWriteNoEvents(t *testing.T) {
	user := newUser(t)
	calendar := calendarOfUser(t, user)
	slot := createSlot(t, user, 0, 60)
	other := createSlot(t, user, 120, 30)
	call(t, http.MethodPost, meetingPath(other), &user, validMeeting)
	before := len(outboxRows(t, "calendar_id = $1", calendar))

	for name, request := range map[string]func() reply{
		"an overlapping create": func() reply {
			return call(t, http.MethodPost, "/api/v1/slots", &user, map[string]any{"startAt": at(30), "durationMinutes": 30})
		},
		"an invalid create": func() reply {
			return call(t, http.MethodPost, "/api/v1/slots", &user, map[string]any{"startAt": at(500), "durationMinutes": 0})
		},
		"an overlapping update": func() reply {
			// The slot covers 0..60. The booked slot covers 120..150. A length of 150 reaches it.
			return call(t, http.MethodPatch, "/api/v1/slots/"+slot["id"].(string), &user, map[string]any{"durationMinutes": 150})
		},
		"a second booking": func() reply { return call(t, http.MethodPost, meetingPath(other), &user, validMeeting) },
		"an invalid booking": func() reply {
			return call(t, http.MethodPost, meetingPath(slot), &user, `{"title":"  ","participants":[{"name":"A"}]}`)
		},
		"an update of a booked slot": func() reply {
			return call(t, http.MethodPatch, "/api/v1/slots/"+other["id"].(string), &user, map[string]any{"status": "FREE"})
		},
		"a delete of a booked slot": func() reply {
			return call(t, http.MethodDelete, "/api/v1/slots/"+other["id"].(string), &user, nil)
		},
		"a cancel without a meeting": func() reply { return call(t, http.MethodDelete, meetingPath(slot), &user, nil) },
		"a delete of an unknown slot": func() reply {
			return call(t, http.MethodDelete, "/api/v1/slots/"+uuid.NewString(), &user, nil)
		},
	} {
		if r := request(); r.status < 400 {
			t.Fatalf("%s: status %d, want an error", name, r.status)
		}
	}

	if after := len(outboxRows(t, "calendar_id = $1", calendar)); after != before {
		t.Errorf("failed operations wrote %d events", after-before)
	}
}

// The event and the state change are one unit (FR-004). When the transaction fails after the event
// is saved, the event disappears with the change.
func TestAnEventRollsBackWithItsStateChange(t *testing.T) {
	user := newUser(t)
	calendar := calendarOfUser(t, user)
	uow := postgres.NewUnitOfWork(pool)
	start := time.Now().UTC().AddDate(1, 0, 0).Truncate(time.Minute)
	slot, err := domain.NewTimeSlot(domain.CalendarID(calendar), domain.NewTimeRange(start, 30), time.Now().UTC(), domain.SlotLimits{MaxDurationMinutes: 1440})
	if err != nil {
		t.Fatal(err)
	}

	save := func(fail bool) error {
		return uow.Do(context.Background(), func(ctx context.Context, tx application.Session) error {
			if err := tx.Slots.Insert(ctx, slot); err != nil {
				return err
			}
			if err := tx.Outbox.Append(ctx, slot.DrainEvents()); err != nil {
				return err
			}
			if fail {
				return errors.New("a later step fails")
			}
			return nil
		})
	}
	counts := func() (slots, events int) {
		return countRows(t, "SELECT count(*) FROM time_slots WHERE id = $1", slot.ID().UUID()),
			countRows(t, "SELECT count(*) FROM outbox_events WHERE aggregate_id = $1", slot.ID().UUID())
	}

	if err := save(true); err == nil {
		t.Fatal("want the error of the failed step")
	}
	if slots, events := counts(); slots != 0 || events != 0 {
		t.Fatalf("after the rollback: %d slots, %d events, want 0 and 0", slots, events)
	}

	// The same slot saves without an error. The events of the failed try are gone, because the
	// aggregate of the test already drained them, so the commit writes the slot only.
	slot2, err := domain.NewTimeSlot(domain.CalendarID(calendar), domain.NewTimeRange(start, 30), time.Now().UTC(), domain.SlotLimits{MaxDurationMinutes: 1440})
	if err != nil {
		t.Fatal(err)
	}
	slot = slot2
	if err := save(false); err != nil {
		t.Fatal(err)
	}
	if slots, events := counts(); slots != 1 || events != 1 {
		t.Errorf("after the commit: %d slots, %d events, want 1 and 1", slots, events)
	}
}

func TestEventIdentifiersAreUnique(t *testing.T) {
	user := newUser(t)
	slot := createSlot(t, user, 0, 30)
	id := slot["id"].(string)
	call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"status": "BUSY"})
	call(t, http.MethodPatch, "/api/v1/slots/"+id, &user, map[string]any{"status": "FREE"})
	call(t, http.MethodDelete, "/api/v1/slots/"+id, &user, nil)

	seen := map[uuid.UUID]bool{}
	for _, r := range eventsOf(t, id) {
		if seen[r.eventID] {
			t.Errorf("event id %v appears twice", r.eventID)
		}
		seen[r.eventID] = true
	}
	if len(seen) != 4 {
		t.Errorf("%d events, want 4", len(seen))
	}
}
