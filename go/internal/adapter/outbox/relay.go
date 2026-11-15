package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
)

// eligibleSQL selects the events that the relay may deliver. An event is eligible only when no
// earlier event of its time slot is still PENDING or FAILED. So each time slot keeps its capture
// order, a failed event blocks the later events of its slot only, and one poll selects at most one
// event for each slot (specification 009). The limit applies to eligible events, so blocked events
// do not use the batch. The literal states let PostgreSQL use the partial index of V5.
const eligibleSQL = `
SELECT e.id, e.event_id, e.event_type, e.schema_version, e.aggregate_type, e.aggregate_id,
       e.calendar_id, e.occurred_at, e.payload, e.attempts
  FROM outbox_events e
 WHERE e.state = 'PENDING'
   AND NOT EXISTS (
         SELECT 1 FROM outbox_events earlier
          WHERE earlier.aggregate_type = e.aggregate_type
            AND earlier.aggregate_id = e.aggregate_id
            AND earlier.id < e.id
            AND earlier.state IN ('PENDING', 'FAILED'))
 ORDER BY e.id
 LIMIT $1
   FOR UPDATE SKIP LOCKED`

const (
	publishedSQL = `UPDATE outbox_events SET state = 'PUBLISHED', published_at = now() WHERE id = $1 AND state = 'PENDING'`

	// A failed attempt counts, and the row becomes FAILED at the limit.
	failedSQL = `
UPDATE outbox_events
   SET attempts = attempts + 1,
       last_error = $1,
       state = CASE WHEN attempts + 1 >= $2 THEN 'FAILED' ELSE 'PENDING' END,
       failed_at = CASE WHEN attempts + 1 >= $2 THEN now() ELSE failed_at END
 WHERE id = $3`

	pendingSQL = `SELECT count(*) FROM outbox_events WHERE state = 'PENDING'`

	// The cleanup is bounded, so one run does not lock a large part of the table.
	cleanupSQL = `
DELETE FROM outbox_events
 WHERE id IN (
       SELECT id FROM outbox_events
        WHERE state = 'PUBLISHED' AND published_at < $1
        ORDER BY id LIMIT 1000)`
)

// pollTimeout bounds one delivery cycle. A cycle that has started finishes even when the service
// stops, so a stop does not roll back events that the publisher has already received.
const pollTimeout = 30 * time.Second

// Config holds the settings of the relay.
type Config struct {
	PollInterval    time.Duration // the delay between the end of a cycle and the start of the next
	CleanupInterval time.Duration // the delay between two cleanup runs
	BatchSize       int           // the most eligible events that one cycle reads
	MaxAttempts     int           // the failed attempts after which an event stays FAILED
	Retention       time.Duration // the time that published events stay
}

// Relay delivers the pending events in a background action. One delivery cycle is one transaction.
// Delivery is at least once: a stop between the publisher and the commit sends the event again.
type Relay struct {
	pool      *pgxpool.Pool
	publisher application.EventPublisher
	metrics   application.OutboxMetrics
	cfg       Config
	logger    *slog.Logger
}

// NewRelay returns a relay. A nil logger selects the default logger.
func NewRelay(
	pool *pgxpool.Pool, publisher application.EventPublisher, metrics application.OutboxMetrics, cfg Config, logger *slog.Logger,
) *Relay {
	return &Relay{pool: pool, publisher: publisher, metrics: metrics, cfg: cfg, logger: newLogger(logger)}
}

// PollOnce runs one delivery cycle and returns the number of events that it read. The counters
// change after the commit, so they count only what the database kept.
func (r *Relay) PollOnce(ctx context.Context) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin the delivery cycle: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	messages, err := r.nextEligible(ctx, tx)
	if err != nil {
		return 0, err
	}
	var published, failed int
	for _, message := range messages {
		delivered, err := r.deliver(ctx, tx, message)
		if err != nil {
			return 0, err
		}
		if delivered {
			published++
		} else {
			failed++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit the delivery cycle: %w", err)
	}

	for i := 0; i < published; i++ {
		r.metrics.Published()
	}
	for i := 0; i < failed; i++ {
		r.metrics.Failed()
	}
	return len(messages), r.updatePending(ctx)
}

func (r *Relay) nextEligible(ctx context.Context, tx pgx.Tx) ([]application.OutboxMessage, error) {
	rows, err := tx.Query(ctx, eligibleSQL, r.cfg.BatchSize)
	if err != nil {
		return nil, fmt.Errorf("select the eligible events: %w", err)
	}
	defer rows.Close()

	var messages []application.OutboxMessage
	for rows.Next() {
		var (
			m          application.OutboxMessage
			calendarID *uuid.UUID
			eventID    uuid.UUID
			aggregate  uuid.UUID
		)
		if err := rows.Scan(&m.RowID, &eventID, &m.EventType, &m.SchemaVersion, &m.AggregateType,
			&aggregate, &calendarID, &m.OccurredAt, &m.Payload, &m.Attempts); err != nil {
			return nil, fmt.Errorf("read an event: %w", err)
		}
		m.EventID, m.AggregateID, m.OccurredAt = eventID, aggregate, m.OccurredAt.UTC()
		if calendarID != nil {
			m.CalendarID = *calendarID
		}
		messages = append(messages, m)
	}
	return messages, rows.Err()
}

// deliver sends one event and records the result. It reports whether the publisher accepted the
// event. An error means the database failed, and the cycle must stop.
func (r *Relay) deliver(ctx context.Context, tx pgx.Tx, message application.OutboxMessage) (bool, error) {
	if err := r.publish(ctx, message); err != nil {
		attempt := message.Attempts + 1
		if _, dbErr := tx.Exec(ctx, failedSQL, err.Error(), r.cfg.MaxAttempts, message.RowID); dbErr != nil {
			return false, fmt.Errorf("record a failed attempt: %w", dbErr)
		}
		r.logger.WarnContext(ctx, fmt.Sprintf(
			"event=outbox.delivery_failed event_id=%s attempt=%d error=%s", message.EventID, attempt, err))
		return false, nil
	}
	if _, err := tx.Exec(ctx, publishedSQL, message.RowID); err != nil {
		return false, fmt.Errorf("mark an event published: %w", err)
	}
	return true, nil
}

// publish calls the publisher. A panic of the publisher counts as a failed attempt.
func (r *Relay) publish(ctx context.Context, message application.OutboxMessage) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("the publisher panicked: %v", recovered)
		}
	}()
	return r.publisher.Publish(ctx, message)
}

func (r *Relay) updatePending(ctx context.Context) error {
	var count int
	if err := r.pool.QueryRow(ctx, pendingSQL).Scan(&count); err != nil {
		return fmt.Errorf("count the pending events: %w", err)
	}
	r.metrics.Pending(count)
	return nil
}

// CleanupOnce removes the published events that are older than the retention time, at most 1000
// in one run. It keeps pending and failed events. It returns the number of removed events.
func (r *Relay) CleanupOnce(ctx context.Context) (int, error) {
	threshold := time.Now().Add(-r.cfg.Retention)
	tag, err := r.pool.Exec(ctx, cleanupSQL, threshold)
	if err != nil {
		return 0, fmt.Errorf("remove the old events: %w", err)
	}
	removed := int(tag.RowsAffected())
	if removed > 0 {
		r.logger.DebugContext(ctx, fmt.Sprintf("event=outbox.cleanup removed=%d", removed))
	}
	return removed, nil
}

// Run delivers events and removes old events until the context ends. It waits for a cycle that has
// started. A failed cycle is logged, and the next cycle runs after the poll interval.
func (r *Relay) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		r.every(ctx, r.cfg.PollInterval, func(c context.Context) {
			if _, err := r.PollOnce(c); err != nil {
				r.logger.ErrorContext(c, "event=outbox.poll_failed", "error", err)
			}
		})
	}()
	go func() {
		defer wg.Done()
		r.every(ctx, r.cfg.CleanupInterval, func(c context.Context) {
			if _, err := r.CleanupOnce(c); err != nil {
				r.logger.ErrorContext(c, "event=outbox.cleanup_failed", "error", err)
			}
		})
	}()
	wg.Wait()
}

// every runs fn now and then after each delay, until the context ends. The delay starts when fn
// returns, so two runs never overlap. fn gets a context that the stop of the service does not end.
func (r *Relay) every(ctx context.Context, delay time.Duration, fn func(context.Context)) {
	for {
		if ctx.Err() != nil {
			return
		}
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pollTimeout)
		fn(runCtx)
		cancel()

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

var errNoPublisher = errors.New("the relay needs a publisher")

// Validate reports a configuration that the relay cannot run.
func (r *Relay) Validate() error {
	switch {
	case r.publisher == nil:
		return errNoPublisher
	case r.cfg.BatchSize < 1 || r.cfg.MaxAttempts < 1:
		return errors.New("the batch size and the attempt limit must be 1 or more")
	case r.cfg.PollInterval <= 0 || r.cfg.CleanupInterval <= 0 || r.cfg.Retention <= 0:
		return errors.New("the intervals and the retention time must be greater than zero")
	}
	return nil
}
