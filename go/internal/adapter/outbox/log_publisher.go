// Package outbox delivers the saved calendar events. The relay reads the pending rows of the
// outbox_events table and sends each one to a publisher. The first publisher writes the log.
package outbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
)

// LoggerName is the name of the logger of the outbox. It is the same name as in the Java service.
const LoggerName = "com.minidoodle.outbox"

// newLogger returns a logger that marks each entry with the logger name of the outbox.
func newLogger(base *slog.Logger) *slog.Logger {
	if base == nil {
		base = slog.Default()
	}
	return base.With("logger", LoggerName)
}

// LogPublisher is the first delivery target: the application log. The format follows the delivery
// log contract of specification 008.
type LogPublisher struct {
	logger *slog.Logger
}

var _ application.EventPublisher = (*LogPublisher)(nil)

// NewLogPublisher returns a publisher that writes to the logger. A nil logger selects the default
// logger.
func NewLogPublisher(logger *slog.Logger) *LogPublisher {
	return &LogPublisher{logger: newLogger(logger)}
}

// Publish writes one entry at the information level with the envelope only. The payload holds the
// title of a meeting, so it goes to the debug level in a second entry.
func (p *LogPublisher) Publish(ctx context.Context, m application.OutboxMessage) error {
	p.logger.InfoContext(ctx, fmt.Sprintf(
		"event=event.published event_id=%s type=%s schema_version=%d aggregate_type=%s aggregate_id=%s calendar_id=%s occurred_at=%s",
		m.EventID, m.EventType, m.SchemaVersion, m.AggregateType, m.AggregateID, m.CalendarID,
		m.OccurredAt.UTC().Format(time.RFC3339Nano)))

	p.logger.DebugContext(ctx, fmt.Sprintf("event=event.payload event_id=%s payload=%s", m.EventID, compactJSON(m.Payload)))
	return nil
}

// compactJSON removes the white space that PostgreSQL adds to a jsonb document.
func compactJSON(document []byte) string {
	var out bytes.Buffer
	if err := json.Compact(&out, document); err != nil {
		return string(document)
	}
	return out.String()
}
