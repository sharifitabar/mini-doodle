"""The first delivery target: the application log. Format follows
`specs/008-domain-event-outbox/contracts/delivery-log.md`."""

from __future__ import annotations

import json
import logging

from minidoodle.adapters.outbound.outbox.relay import LOGGER_NAME, OutboxMessage

log = logging.getLogger(LOGGER_NAME)


class LogEventPublisher:
    def publish(self, message: OutboxMessage) -> None:
        # The envelope only at info level. The payload holds the meeting title, so it goes to debug.
        log.info(
            "event=event.published event_id=%s type=%s schema_version=%d aggregate_type=%s "
            "aggregate_id=%s calendar_id=%s occurred_at=%s",
            message.event_id,
            message.event_type,
            message.schema_version,
            message.aggregate_type,
            message.aggregate_id,
            message.calendar_id,
            message.occurred_at.isoformat(),
        )
        log.debug(
            "event=event.payload event_id=%s payload=%s",
            message.event_id,
            json.dumps(message.payload, separators=(",", ":"), sort_keys=False),
        )
