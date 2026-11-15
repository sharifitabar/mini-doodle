package outbox

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
)

// record is one log entry that captureHandler collected.
type record struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

// captureHandler collects log entries, so a test can check them.
type captureHandler struct {
	mu      *sync.Mutex
	records *[]record
	attrs   []slog.Attr
}

func newCapture() (*captureHandler, func() []record) {
	handler := &captureHandler{mu: &sync.Mutex{}, records: &[]record{}}
	return handler, func() []record {
		handler.mu.Lock()
		defer handler.mu.Unlock()
		return append([]record(nil), *handler.records...)
	}
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := map[string]string{}
	for _, a := range h.attrs {
		attrs[a.Key] = a.Value.String()
	}
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.String()
		return true
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	*h.records = append(*h.records, record{level: r.Level, msg: r.Message, attrs: attrs})
	return nil
}

func (h *captureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &captureHandler{mu: h.mu, records: h.records, attrs: append(append([]slog.Attr(nil), h.attrs...), attrs...)}
}

func (h *captureHandler) WithGroup(string) slog.Handler { return h }

func sampleMessage() application.OutboxMessage {
	return application.OutboxMessage{
		RowID:         7,
		EventID:       uuid.MustParse("0f8fad5b-d9cb-469f-a165-70867728950e"),
		EventType:     "meeting.booked",
		SchemaVersion: 1,
		AggregateType: "slot",
		AggregateID:   uuid.MustParse("1c2d3e4f-0000-4000-8000-000000000001"),
		CalendarID:    uuid.MustParse("9a7b0000-0000-4000-8000-000000000002"),
		OccurredAt:    time.Date(2026, 10, 21, 9, 14, 3, 120000000, time.FixedZone("plus-two", 2*3600)),
		// PostgreSQL returns a jsonb document with spaces after the colon and the comma.
		Payload: []byte(`{"title": "Secret planning", "meeting_id": "m-1", "participant_count": 2}`),
	}
}

func TestPublishWritesTheEnvelopeAtInfoLevel(t *testing.T) {
	handler, records := newCapture()

	if err := NewLogPublisher(slog.New(handler)).Publish(context.Background(), sampleMessage()); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	var info []record
	for _, r := range records() {
		if r.level == slog.LevelInfo {
			info = append(info, r)
		}
	}
	if len(info) != 1 {
		t.Fatalf("%d entries at the information level, want 1: %v", len(info), records())
	}
	want := "event=event.published event_id=0f8fad5b-d9cb-469f-a165-70867728950e type=meeting.booked schema_version=1 " +
		"aggregate_type=slot aggregate_id=1c2d3e4f-0000-4000-8000-000000000001 " +
		"calendar_id=9a7b0000-0000-4000-8000-000000000002 occurred_at=2026-10-21T07:14:03.12Z"
	if info[0].msg != want {
		t.Errorf("entry:\n got  %s\n want %s", info[0].msg, want)
	}
	if info[0].attrs["logger"] != "com.minidoodle.outbox" {
		t.Errorf("logger = %q, want com.minidoodle.outbox", info[0].attrs["logger"])
	}
}

// The payload holds the title of a meeting. It must not reach the information level (FR-010).
func TestPublishKeepsTheTitleOutOfTheInformationEntry(t *testing.T) {
	handler, records := newCapture()
	_ = NewLogPublisher(slog.New(handler)).Publish(context.Background(), sampleMessage())

	for _, r := range records() {
		if r.level == slog.LevelInfo && (strings.Contains(r.msg, "Secret planning") || strings.Contains(r.msg, "payload")) {
			t.Errorf("the information entry shows the payload: %s", r.msg)
		}
	}
}

func TestPublishWritesThePayloadAtDebugLevel(t *testing.T) {
	handler, records := newCapture()
	_ = NewLogPublisher(slog.New(handler)).Publish(context.Background(), sampleMessage())

	var debug []record
	for _, r := range records() {
		if r.level == slog.LevelDebug {
			debug = append(debug, r)
		}
	}
	if len(debug) != 1 {
		t.Fatalf("%d entries at the debug level, want 1", len(debug))
	}
	want := `event=event.payload event_id=0f8fad5b-d9cb-469f-a165-70867728950e ` +
		`payload={"title":"Secret planning","meeting_id":"m-1","participant_count":2}`
	if debug[0].msg != want {
		t.Errorf("entry:\n got  %s\n want %s", debug[0].msg, want)
	}
}

func TestPublishWritesExactlyTwoEntries(t *testing.T) {
	handler, records := newCapture()
	_ = NewLogPublisher(slog.New(handler)).Publish(context.Background(), sampleMessage())

	if n := len(records()); n != 2 {
		t.Errorf("%d entries, want 2 (the envelope and the payload)", n)
	}
}

func TestCompactJSONKeepsAnInvalidDocument(t *testing.T) {
	if got := compactJSON([]byte(`{"a": 1`)); got != `{"a": 1` {
		t.Errorf("compactJSON = %q, want the input", got)
	}
	if got := compactJSON([]byte(`{ "a" : [ 1, 2 ] }`)); got != `{"a":[1,2]}` {
		t.Errorf("compactJSON = %q", got)
	}
}

func TestRelayValidate(t *testing.T) {
	valid := Config{PollInterval: time.Second, CleanupInterval: time.Hour, BatchSize: 50, MaxAttempts: 5, Retention: time.Hour}
	publisher := NewLogPublisher(nil)

	if err := NewRelay(nil, publisher, nil, valid, nil).Validate(); err != nil {
		t.Errorf("a valid relay: %v", err)
	}

	bad := map[string]*Relay{
		"no publisher":      NewRelay(nil, nil, nil, valid, nil),
		"no batch":          NewRelay(nil, publisher, nil, Config{PollInterval: time.Second, CleanupInterval: time.Hour, MaxAttempts: 5, Retention: time.Hour}, nil),
		"no attempts":       NewRelay(nil, publisher, nil, Config{PollInterval: time.Second, CleanupInterval: time.Hour, BatchSize: 1, Retention: time.Hour}, nil),
		"no poll interval":  NewRelay(nil, publisher, nil, Config{CleanupInterval: time.Hour, BatchSize: 1, MaxAttempts: 5, Retention: time.Hour}, nil),
		"no retention time": NewRelay(nil, publisher, nil, Config{PollInterval: time.Second, CleanupInterval: time.Hour, BatchSize: 1, MaxAttempts: 5}, nil),
	}
	for name, relay := range bad {
		if err := relay.Validate(); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
