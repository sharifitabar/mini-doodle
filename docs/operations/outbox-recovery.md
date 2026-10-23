# Outbox recovery

## Delivery rules

Each poll selects at most one eligible event for each Time Slot.
An earlier `PENDING` or `FAILED` event prevents delivery of later events of that Time Slot.
Events of other Time Slots stay eligible. The database applies the batch limit only to eligible events.
These rules apply to one application instance.

The pending gauge includes blocked pending events. The failed counter counts failed delivery attempts, not rows with state `FAILED`.
Recovery does not decrease the cumulative counters. The next scheduled poll updates the pending gauge.
A failed event can prevent delivery for its Time Slot without a time limit.

## Diagnosis

1. Set `DATABASE_URL` to the PostgreSQL connection URI for the application database.
2. Run the diagnostic SQL from the repository root.

```sh
psql "$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f ops/outbox/diagnostics.sql
```

The first result gives row counts by state. The second result gives blocked pending events and their earliest blockers.
The diagnostic output can contain failure details. Use the access controls for application operation records.

## Recovery procedure

1. Identify the earliest failed event for the affected Time Slot.
2. Correct the delivery failure cause.
3. Set `EVENT_ID` to the failed event UUID.
4. Run the recovery SQL with a log file for the previous failure details.

```sh
psql "$DATABASE_URL" -X -v ON_ERROR_STOP=1 --log-file=outbox-recovery.log \
  -c "SET app.outbox_recovery_event_id = '$EVENT_ID'" \
  -f ops/outbox/recover.sql
```

5. Keep the log file in the operation record.
6. Examine the next delivery results and the diagnostic output.

Use a UUID value for `EVENT_ID`. The SQL locks the failed row and displays its previous failure details before the update.
The update keeps the event sequence, ID, payload, envelope, and creation time.
It resets `attempts` to zero and clears `last_error`, `failed_at`, and `published_at`.
The default configuration permits five new attempts. The attempt count applies to this cycle, not the event lifetime.
An unknown event or an event without state `FAILED` gives `UPDATE 0` and no change.
The application has no separate recovery-history table.

After recovery, a later poll can deliver the original event. Only a subsequent poll can deliver its successor.
Delivery is still at least once. Use the event ID to identify duplicate deliveries.

See [specification 009](../../specs/009-ordered-outbox-delivery/spec.md) and [ADR 0003](../adr/0003-ordered-outbox-delivery.md).
