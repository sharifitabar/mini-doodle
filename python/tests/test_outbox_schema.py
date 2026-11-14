"""Q4 parity for specification 008: every stored event matches the outbox JSON Schema."""

import json
from pathlib import Path

import jsonschema
import psycopg

from tests.test_spec008_outbox import book, create_slot

SCHEMA = (
    Path(__file__).resolve().parents[2]
    / "specs"
    / "008-domain-event-outbox"
    / "contracts"
    / "outbox-event.schema.json"
)
SLOTS = "/api/v1/slots"


def _envelopes(db: psycopg.Connection) -> list[dict]:
    rows = db.execute(
        """
        SELECT event_id, event_type, schema_version, aggregate_type, aggregate_id,
               calendar_id, occurred_at, payload
          FROM outbox_events ORDER BY id
        """
    ).fetchall()
    return [
        {
            "event_id": str(event_id),
            "type": event_type,
            "schema_version": schema_version,
            "aggregate_type": aggregate_type,
            "aggregate_id": str(aggregate_id),
            "calendar_id": str(calendar_id),
            "occurred_at": occurred_at.isoformat(),
            "payload": payload,
        }
        for (
            event_id,
            event_type,
            schema_version,
            aggregate_type,
            aggregate_id,
            calendar_id,
            occurred_at,
            payload,
        ) in rows
    ]


def test_every_event_type_matches_the_schema(client, alice, db):
    schema = json.loads(SCHEMA.read_text(encoding="utf-8"))
    slot = create_slot(client, alice)
    url = f"{SLOTS}/{slot['id']}"
    client.patch(url, json={"durationMinutes": 90, "status": "BUSY"}, headers=alice.headers)
    client.patch(url, json={"status": "FREE"}, headers=alice.headers)
    book(client, alice, slot["id"])
    client.delete(f"{SLOTS}/{slot['id']}/meeting", headers=alice.headers)
    other = create_slot(client, alice, days=6)
    client.delete(f"{SLOTS}/{other['id']}", headers=alice.headers)

    envelopes = _envelopes(db)
    assert {e["type"] for e in envelopes} == {
        "slot.created",
        "slot.updated",
        "meeting.booked",
        "meeting.cancelled",
        "slot.deleted",
    }
    validator = jsonschema.Draft202012Validator(schema)
    for envelope in envelopes:
        validator.validate(envelope)
