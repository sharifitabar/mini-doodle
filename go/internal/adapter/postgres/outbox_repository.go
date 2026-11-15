package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// outboxRepository writes event records to outbox_events. It uses the transaction of the use case,
// so an event exists only when its state change commits.
type outboxRepository struct {
	tx pgx.Tx
}

var _ application.EventOutbox = outboxRepository{}

func (r outboxRepository) Append(ctx context.Context, events []domain.CalendarEvent) error {
	if len(events) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, event := range events {
		payload, err := json.Marshal(event.Payload())
		if err != nil {
			return fmt.Errorf("serialize the payload of %s: %w", event.Type(), err)
		}
		batch.Queue(`
			INSERT INTO outbox_events
				(event_id, event_type, schema_version, aggregate_type, aggregate_id,
				 calendar_id, occurred_at, payload)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb)`,
			event.EventID(), string(event.Type()), domain.EventSchemaVersion, domain.AggregateTypeSlot,
			event.AggregateID().UUID(), event.CalendarID().UUID(), event.OccurredAt(), string(payload))
	}

	results := r.tx.SendBatch(ctx, batch)
	for i := 0; i < batch.Len(); i++ {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return err
		}
	}
	return results.Close()
}
