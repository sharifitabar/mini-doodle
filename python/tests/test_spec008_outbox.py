"""Acceptance scenarios for specification 008: the transactional outbox and log delivery."""

import logging
import time
import uuid
from datetime import UTC, datetime, timedelta

import psycopg
from fastapi.testclient import TestClient

from minidoodle.config import Settings
from minidoodle.main import create_app
from tests.conftest import future

SLOTS = "/api/v1/slots"
LOG = "com.minidoodle.outbox"


def create_slot(client, caller, days=2, minutes=60):
    response = client.post(
        SLOTS, json={"startAt": future(days), "durationMinutes": minutes}, headers=caller.headers
    )
    assert response.status_code == 201, response.text
    return response.json()


def metric(client, name: str) -> float:
    """Reads one sample from the scrape endpoint. The app is shared across tests, so tests use deltas."""
    for line in client.get("/actuator/prometheus").text.splitlines():
        if line.startswith(name + " "):
            return float(line.split()[1])
    raise AssertionError(f"{name} not exposed")


def drain(relay) -> None:
    while relay.poll_once():
        pass


def events(db: psycopg.Connection) -> list[tuple]:
    return db.execute(
        "SELECT event_type, aggregate_id, payload, state FROM outbox_events ORDER BY id"
    ).fetchall()


def book(client, caller, slot_id, title="Sprint planning", participants=None):
    body = {
        "title": title,
        "participants": participants
        or [{"name": "Ada Lovelace", "email": "ada@example.com"}, {"email": "g@example.com"}],
    }
    return client.post(f"{SLOTS}/{slot_id}/meeting", json=body, headers=caller.headers)


# User Story 1: capture in the same unit as the state change


def test_creating_a_slot_writes_one_slot_created_event(client, alice, db):
    slot = create_slot(client, alice)
    rows = events(db)
    assert [r[0] for r in rows] == ["slot.created"]
    assert str(rows[0][1]) == slot["id"]
    assert rows[0][2]["status"] == "FREE" and rows[0][2]["duration_minutes"] == 60


def test_booking_writes_one_meeting_booked_event_without_participant_details(client, alice, db):
    slot = create_slot(client, alice)
    assert book(client, alice, slot["id"]).status_code == 201
    booked = [r for r in events(db) if r[0] == "meeting.booked"]
    assert len(booked) == 1
    payload = booked[0][2]
    assert payload["title"] == "Sprint planning"
    assert payload["participant_count"] == 2
    assert "meeting_id" in payload
    serialized = str(payload)
    assert "Ada Lovelace" not in serialized and "ada@example.com" not in serialized


def test_failed_booking_writes_no_event(client, alice, db):
    slot = create_slot(client, alice)
    book(client, alice, slot["id"])
    before = len(events(db))
    assert book(client, alice, slot["id"], title="Second").status_code == 409
    assert len(events(db)) == before


def test_update_that_changes_no_value_writes_no_event(client, alice, db):
    slot = create_slot(client, alice)
    before = len(events(db))
    client.patch(
        f"{SLOTS}/{slot['id']}", json={"durationMinutes": 60, "status": "FREE"}, headers=alice.headers
    )
    assert len(events(db)) == before


def test_update_records_the_changed_fields(client, alice, db):
    slot = create_slot(client, alice)
    client.patch(
        f"{SLOTS}/{slot['id']}", json={"durationMinutes": 90, "status": "BUSY"}, headers=alice.headers
    )
    updated = [r for r in events(db) if r[0] == "slot.updated"]
    assert len(updated) == 1
    assert sorted(updated[0][2]["changed"]) == ["duration_minutes", "status"]
    assert updated[0][2]["duration_minutes"] == 90 and updated[0][2]["status"] == "BUSY"


def test_cancelling_writes_meeting_cancelled_event(client, alice, db):
    slot = create_slot(client, alice)
    book(client, alice, slot["id"])
    client.delete(f"{SLOTS}/{slot['id']}/meeting", headers=alice.headers)
    cancelled = [r for r in events(db) if r[0] == "meeting.cancelled"]
    assert len(cancelled) == 1 and str(cancelled[0][1]) == slot["id"]


def test_deleting_a_slot_writes_slot_deleted_event(client, alice, db):
    slot = create_slot(client, alice)
    client.delete(f"{SLOTS}/{slot['id']}", headers=alice.headers)
    assert [r[0] for r in events(db)][-1] == "slot.deleted"


def test_deleting_a_slot_with_a_meeting_writes_no_event(client, alice, db):
    slot = create_slot(client, alice)
    book(client, alice, slot["id"])
    before = len(events(db))
    assert client.delete(f"{SLOTS}/{slot['id']}", headers=alice.headers).status_code == 409
    assert len(events(db)) == before


def test_reads_write_no_events(client, alice, db):
    slot = create_slot(client, alice)
    book(client, alice, slot["id"])
    before = len(events(db))
    client.get(f"{SLOTS}/{slot['id']}", headers=alice.headers)
    client.get(SLOTS, headers=alice.headers)
    client.get(f"{SLOTS}/{slot['id']}/meeting", headers=alice.headers)
    client.get("/api/v1/availability", params={"from": future(1), "to": future(3)}, headers=alice.headers)
    assert len(events(db)) == before


def test_rejected_overlap_writes_no_event(client, alice, db):
    create_slot(client, alice, days=2)
    before = len(events(db))
    response = client.post(
        SLOTS, json={"startAt": future(2, 15), "durationMinutes": 60}, headers=alice.headers
    )
    assert response.status_code == 409
    assert len(events(db)) == before


def test_request_does_not_wait_for_delivery(client, alice, monkeypatch):
    relay = client.app.state.outbox_relay

    class Broken:
        def publish(self, message):
            raise RuntimeError("target down")

    monkeypatch.setattr(relay, "_publisher", Broken())
    assert create_slot(client, alice)  # the request succeeds although delivery fails


# User Story 2: delivery to the log


def test_one_delivery_cycle_writes_one_info_entry_per_event(client, alice, db, caplog):
    create_slot(client, alice)
    caplog.set_level(logging.DEBUG, logger=LOG)
    relay = client.app.state.outbox_relay
    assert relay.poll_once() == 1
    published = [r for r in caplog.records if r.name == LOG and "event=event.published" in r.getMessage()]
    assert len(published) == 1
    assert published[0].levelno == logging.INFO
    text = published[0].getMessage()
    for field in (
        "event_id=",
        "type=slot.created",
        "schema_version=1",
        "aggregate_type=slot",
        "aggregate_id=",
        "calendar_id=",
        "occurred_at=",
    ):
        assert field in text
    assert [r[0] for r in db.execute("SELECT state FROM outbox_events").fetchall()] == ["PUBLISHED"]


def test_info_entries_omit_the_title_and_debug_carries_the_payload(client, alice, caplog):
    slot = create_slot(client, alice)
    book(client, alice, slot["id"], title="Quarterly review")
    caplog.set_level(logging.DEBUG, logger=LOG)
    drain(client.app.state.outbox_relay)
    info = " ".join(r.getMessage() for r in caplog.records if r.levelno == logging.INFO)
    debug = " ".join(
        r.getMessage()
        for r in caplog.records
        if r.levelno == logging.DEBUG and "event.payload" in r.getMessage()
    )
    assert "Quarterly review" not in info
    assert "Quarterly review" in debug
    assert "Ada Lovelace" not in debug and "ada@example.com" not in debug


def test_failed_delivery_increments_attempts_and_stays_pending(client, alice, db, monkeypatch, caplog):
    create_slot(client, alice)
    relay = client.app.state.outbox_relay

    class Failing:
        def publish(self, message):
            raise RuntimeError("boom")

    monkeypatch.setattr(relay, "_publisher", Failing())
    relay.poll_once()
    state, attempts, last_error = db.execute(
        "SELECT state, attempts, last_error FROM outbox_events"
    ).fetchone()
    assert (state, attempts, last_error) == ("PENDING", 1, "boom")
    assert any(
        "event=outbox.delivery_failed" in r.getMessage() and "attempt=1" in r.getMessage()
        for r in caplog.records
    )


def test_five_failures_set_failed_and_no_more_attempts(client, alice, db, monkeypatch):
    create_slot(client, alice)
    relay = client.app.state.outbox_relay
    calls = []

    class Failing:
        def publish(self, message):
            calls.append(message.event_id)
            raise RuntimeError("boom")

    monkeypatch.setattr(relay, "_publisher", Failing())
    for _ in range(5):
        relay.poll_once()
    state, attempts = db.execute("SELECT state, attempts FROM outbox_events").fetchone()
    assert (state, attempts) == ("FAILED", 5)
    relay.poll_once()
    assert len(calls) == 5


def test_events_of_one_slot_are_delivered_in_capture_order(client, alice, db, caplog):
    slot = create_slot(client, alice)
    client.patch(f"{SLOTS}/{slot['id']}", json={"durationMinutes": 90}, headers=alice.headers)
    client.patch(f"{SLOTS}/{slot['id']}", json={"status": "BUSY"}, headers=alice.headers)
    caplog.set_level(logging.INFO, logger=LOG)
    relay = client.app.state.outbox_relay
    while relay.poll_once():
        pass
    order = [
        r.getMessage().split("type=")[1].split()[0]
        for r in caplog.records
        if "event=event.published" in r.getMessage()
    ]
    assert order == ["slot.created", "slot.updated", "slot.updated"]


def test_uncommitted_events_are_not_delivered_until_committed(client, alice, db, settings: Settings):
    relay = client.app.state.outbox_relay
    with psycopg.connect(settings.conninfo) as writer:
        writer.execute(
            """
            INSERT INTO outbox_events (event_id, event_type, schema_version, aggregate_type,
                                       aggregate_id, calendar_id, occurred_at, payload)
            VALUES (%s, 'slot.created', 1, 'slot', %s, %s, now(),
                    '{"start_at": "2030-01-01T09:00:00Z", "duration_minutes": 30, "status": "FREE"}')
            """,
            (uuid.uuid4(), uuid.uuid4(), uuid.uuid4()),
        )
        assert relay.poll_once() == 0  # not visible yet
        writer.commit()
    assert relay.poll_once() == 1


def test_pending_events_survive_a_restart(settings: Settings, alice, db):
    # Capture with the relay disabled by a long interval, then restart with a short one.
    with TestClient(create_app(settings)) as first:
        create_slot(first, alice)
    assert db.execute("SELECT count(*) FROM outbox_events WHERE state = 'PENDING'").fetchone()[0] == 1
    fast = settings.model_copy(update={"outbox_poll_interval": "50ms"})
    with TestClient(create_app(fast)):
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            if db.execute("SELECT count(*) FROM outbox_events WHERE state = 'PENDING'").fetchone()[0] == 0:
                break
            time.sleep(0.05)
    assert db.execute("SELECT count(*) FROM outbox_events WHERE state = 'PUBLISHED'").fetchone()[0] == 1


# User Story 3: metrics and retention


def test_metrics_show_published_and_pending_counts(client, alice):
    relay = client.app.state.outbox_relay
    published_before = metric(client, "minidoodle_outbox_published_total")
    create_slot(client, alice)
    create_slot(client, alice, days=5)
    relay.poll_once()
    assert metric(client, "minidoodle_outbox_published_total") - published_before == 2
    assert metric(client, "minidoodle_outbox_pending") == 0
    create_slot(client, alice, days=8)
    assert metric(client, "minidoodle_outbox_pending") == 0  # the gauge reflects the last delivery cycle
    relay.poll_once()
    assert metric(client, "minidoodle_outbox_pending") == 0


def test_failed_attempts_are_counted_in_metrics(client, alice, monkeypatch):
    create_slot(client, alice)
    relay = client.app.state.outbox_relay
    failed_before = metric(client, "minidoodle_outbox_failed_total")

    class Failing:
        def publish(self, message):
            raise RuntimeError("boom")

    monkeypatch.setattr(relay, "_publisher", Failing())
    relay.poll_once()
    relay.poll_once()
    assert metric(client, "minidoodle_outbox_failed_total") - failed_before == 2
    assert metric(client, "minidoodle_outbox_pending") == 1


def test_cleanup_removes_old_published_rows_and_keeps_failed_ones(client, alice, db):
    old = datetime.now(UTC) - timedelta(days=8)
    for state, published_at in [("PUBLISHED", old), ("PUBLISHED", datetime.now(UTC)), ("FAILED", old)]:
        db.execute(
            """
            INSERT INTO outbox_events (event_id, event_type, schema_version, aggregate_type, aggregate_id,
                                       occurred_at, payload, state, published_at)
            VALUES (%s, 'slot.created', 1, 'slot', %s, now(),
                    '{"start_at": "2030-01-01T09:00:00Z", "duration_minutes": 30, "status": "FREE"}',
                    %s, %s)
            """,
            (uuid.uuid4(), uuid.uuid4(), state, published_at),
        )
    removed = client.app.state.outbox_relay.cleanup_once()
    assert removed == 1
    states = sorted(r[0] for r in db.execute("SELECT state FROM outbox_events").fetchall())
    assert states == ["FAILED", "PUBLISHED"]
