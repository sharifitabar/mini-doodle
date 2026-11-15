package application

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// EventOutbox saves calendar events in the transaction of the change that caused them. The event
// and the change commit or roll back together (specification 008, FR-004).
type EventOutbox interface {
	// Append saves the events in capture order. It saves nothing for an empty list.
	Append(ctx context.Context, events []domain.CalendarEvent) error
}

// OutboxMessage is a saved event that waits for delivery.
type OutboxMessage struct {
	RowID         int64 // the capture order
	EventID       uuid.UUID
	EventType     string
	SchemaVersion int
	AggregateType string
	AggregateID   uuid.UUID
	CalendarID    uuid.UUID
	OccurredAt    time.Time
	Payload       []byte // the JSON document of the changed facts
	Attempts      int    // the failed attempts of the current cycle
}

// EventPublisher sends a saved event to the delivery target. The first target is the log.
// A returned error counts as a failed delivery attempt.
type EventPublisher interface {
	Publish(ctx context.Context, message OutboxMessage) error
}

// OutboxMetrics records the state of the outbox.
type OutboxMetrics interface {
	// Published counts one delivered event.
	Published()
	// Failed counts one failed delivery attempt.
	Failed()
	// Pending sets the number of events that wait for delivery, including blocked events.
	Pending(count int)
}
