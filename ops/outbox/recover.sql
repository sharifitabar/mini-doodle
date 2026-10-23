BEGIN;

SELECT id, event_id, aggregate_type, aggregate_id, attempts, last_error, failed_at
FROM outbox_events
WHERE event_id = current_setting('app.outbox_recovery_event_id')::uuid
  AND state = 'FAILED'
FOR UPDATE;

UPDATE outbox_events
SET state = 'PENDING', attempts = 0, last_error = NULL,
    failed_at = NULL, published_at = NULL
WHERE event_id = current_setting('app.outbox_recovery_event_id')::uuid
  AND state = 'FAILED'
RETURNING id, event_id, state, attempts;

COMMIT;
