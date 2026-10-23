SELECT state, count(*) FROM outbox_events GROUP BY state ORDER BY state;

SELECT current.id, current.event_id, current.aggregate_type, current.aggregate_id,
       blocker.event_id AS blocker_event_id, blocker.state AS blocker_state,
       blocker.attempts, blocker.last_error, blocker.failed_at
FROM outbox_events AS current
JOIN LATERAL (
    SELECT earlier.* FROM outbox_events AS earlier
    WHERE earlier.aggregate_type = current.aggregate_type
      AND earlier.aggregate_id = current.aggregate_id
      AND earlier.id < current.id
      AND earlier.state IN ('PENDING', 'FAILED')
    ORDER BY earlier.id LIMIT 1
) AS blocker ON true
WHERE current.state = 'PENDING'
ORDER BY current.id;
