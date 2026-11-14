CREATE INDEX ix_outbox_unresolved_aggregate
    ON outbox_events (aggregate_type, aggregate_id, id)
    WHERE state IN ('PENDING', 'FAILED');
