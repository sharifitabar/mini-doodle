"""Acceptance scenarios for specification 009: ordered delivery per time slot and SQL recovery.

The recovery and diagnostics scripts are the shared ones in `ops/outbox/`, run unchanged.
"""

import uuid
from pathlib import Path

import psycopg

from tests.conftest import future

SLOTS = "/api/v1/slots"
REPO = Path(__file__).resolve().parents[2]
RECOVER_SQL = (REPO / "ops" / "outbox" / "recover.sql").read_text(encoding="utf-8")
DIAGNOSTICS_SQL = (REPO / "ops" / "outbox" / "diagnostics.sql").read_text(encoding="utf-8")


class Selective:
    """A publisher that fails for the events in `failing` and records every delivery it accepts."""

    def __init__(self, failing=()):
        self.failing = set(failing)
        self.delivered: list[uuid.UUID] = []

    def publish(self, message):
        if message.event_id in self.failing:
            raise RuntimeError("target rejected event")
        self.delivered.append(message.event_id)


def create(client, caller, days):
    response = client.post(
        SLOTS, json={"startAt": future(days), "durationMinutes": 60}, headers=caller.headers
    )
    assert response.status_code == 201, response.text
    return response.json()["id"]


def rows(db, aggregate_id=None):
    """(event_id, state, attempts) in capture order, optionally for one aggregate."""
    sql = "SELECT event_id, state, attempts FROM outbox_events"
    params: tuple = ()
    if aggregate_id is not None:
        sql += " WHERE aggregate_id = %s"
        params = (uuid.UUID(aggregate_id),)
    return db.execute(sql + " ORDER BY id", params).fetchall()


def set_recovery_id(db, event_id):
    db.execute("SELECT set_config('app.outbox_recovery_event_id', %s, false)", (str(event_id),))


def setup_slot_with_two_events_and_one_other(client, alice, db):
    """Slot A gets a created and an updated event (A then B). Slot C gets one created event."""
    slot_a = create(client, alice, days=2)
    client.patch(f"{SLOTS}/{slot_a}", json={"durationMinutes": 90}, headers=alice.headers)
    slot_c = create(client, alice, days=5)
    a_rows = rows(db, slot_a)
    c_rows = rows(db, slot_c)
    return slot_a, slot_c, a_rows[0][0], a_rows[1][0], c_rows[0][0]


def test_scenario_1_failure_blocks_only_its_own_slot(client, alice, db, monkeypatch):
    _, _, event_a, event_b, event_c = setup_slot_with_two_events_and_one_other(client, alice, db)
    relay = client.app.state.outbox_relay
    publisher = Selective(failing={event_a})
    monkeypatch.setattr(relay, "_publisher", publisher)
    relay.poll_once()
    state = {r[0]: (r[1], r[2]) for r in rows(db)}
    assert state[event_a] == ("PENDING", 1)
    assert state[event_b] == ("PENDING", 0)  # blocked, no attempt made
    assert state[event_c] == ("PUBLISHED", 0)  # other slot unaffected
    assert publisher.delivered == [event_c]


def test_scenario_2_failed_blocker_holds_successor_across_polls_and_restarts(
    client, alice, db, monkeypatch, settings
):
    _, _, event_a, event_b, _ = setup_slot_with_two_events_and_one_other(client, alice, db)
    relay = client.app.state.outbox_relay
    monkeypatch.setattr(relay, "_publisher", Selective(failing={event_a}))
    for _ in range(5):
        relay.poll_once()
    assert {r[0]: r[1] for r in rows(db)}[event_a] == "FAILED"
    for _ in range(3):
        relay.poll_once()
    assert [r for r in rows(db) if r[0] == event_b][0][1:] == ("PENDING", 0)

    from fastapi.testclient import TestClient

    from minidoodle.main import create_app

    restarted = settings.model_copy(update={"outbox_poll_interval": "50ms"})
    with TestClient(create_app(restarted)):
        import time

        time.sleep(0.5)
    assert [r for r in rows(db) if r[0] == event_b][0][1:] == ("PENDING", 0)


def test_scenario_3_recovery_then_successor_in_a_later_poll(client, alice, db, monkeypatch, settings):
    _, _, event_a, event_b, _ = setup_slot_with_two_events_and_one_other(client, alice, db)
    relay = client.app.state.outbox_relay
    monkeypatch.setattr(relay, "_publisher", Selective(failing={event_a}))
    for _ in range(5):
        relay.poll_once()

    with psycopg.connect(settings.conninfo, autocommit=True) as operator:
        set_recovery_id(operator, event_a)
        operator.execute(RECOVER_SQL)

    publisher = Selective()
    monkeypatch.setattr(relay, "_publisher", publisher)
    relay.poll_once()
    assert publisher.delivered == [event_a]  # A succeeds first; B was not in this batch
    relay.poll_once()
    assert publisher.delivered == [event_a, event_b]


def test_scenario_4_blocked_events_do_not_consume_the_batch_limit(client, alice, db, monkeypatch):
    slot_a = create(client, alice, days=2)
    for minutes in (90, 120, 150):  # three successors of A, blocked behind it
        client.patch(f"{SLOTS}/{slot_a}", json={"durationMinutes": minutes}, headers=alice.headers)
    slot_c = create(client, alice, days=5)  # capture order: A, three blocked, then C
    event_a = rows(db, slot_a)[0][0]
    event_c = rows(db, slot_c)[0][0]
    relay = client.app.state.outbox_relay
    monkeypatch.setattr(relay, "_batch_size", 2)  # the limit is smaller than the blocked events
    publisher = Selective(failing={event_a})
    monkeypatch.setattr(relay, "_publisher", publisher)
    relay.poll_once()
    assert publisher.delivered == [event_c]  # the batch holds A and C, not the blocked successors
    assert all(state == "PENDING" and attempts == 0 for _, state, attempts in rows(db, slot_a)[1:])


def test_scenario_5_clean_events_of_one_slot_take_separate_polls(client, alice, db, monkeypatch):
    _, _, event_a, event_b, _ = setup_slot_with_two_events_and_one_other(client, alice, db)
    relay = client.app.state.outbox_relay
    publisher = Selective()
    monkeypatch.setattr(relay, "_publisher", publisher)
    relay.poll_once()
    assert event_a in publisher.delivered and event_b not in publisher.delivered
    relay.poll_once()
    assert publisher.delivered.index(event_a) < publisher.delivered.index(event_b)


def test_recovery_keeps_identity_and_content_and_resets_the_cycle(client, alice, db, monkeypatch, settings):
    _, _, event_a, _, _ = setup_slot_with_two_events_and_one_other(client, alice, db)
    before = db.execute(
        "SELECT id, event_id, payload, occurred_at, created_at FROM outbox_events WHERE event_id = %s",
        (event_a,),
    ).fetchone()
    relay = client.app.state.outbox_relay
    monkeypatch.setattr(relay, "_publisher", Selective(failing={event_a}))
    for _ in range(5):
        relay.poll_once()
    with psycopg.connect(settings.conninfo, autocommit=True) as operator:
        set_recovery_id(operator, event_a)
        operator.execute(RECOVER_SQL)
    after = db.execute(
        "SELECT id, event_id, payload, occurred_at, created_at, state, attempts, last_error, "
        "failed_at, published_at "
        "FROM outbox_events WHERE event_id = %s",
        (event_a,),
    ).fetchone()
    assert after[:5] == before[:5]
    assert after[5:] == ("PENDING", 0, None, None, None)


def test_recovery_of_a_non_failed_event_changes_nothing(client, alice, db, settings):
    create(client, alice, days=2)
    event = rows(db)[0][0]
    before = db.execute("SELECT state, attempts FROM outbox_events WHERE event_id = %s", (event,)).fetchone()
    with psycopg.connect(settings.conninfo, autocommit=True) as operator:
        set_recovery_id(operator, event)
        operator.execute(RECOVER_SQL)
    assert (
        db.execute("SELECT state, attempts FROM outbox_events WHERE event_id = %s", (event,)).fetchone()
        == before
    )


def test_diagnostics_show_the_blocker_of_each_blocked_event(client, alice, db, monkeypatch, settings):
    _, _, event_a, event_b, _ = setup_slot_with_two_events_and_one_other(client, alice, db)
    relay = client.app.state.outbox_relay
    monkeypatch.setattr(relay, "_publisher", Selective(failing={event_a}))
    for _ in range(5):
        relay.poll_once()
    with psycopg.connect(settings.conninfo) as operator:
        counts_sql, blockers_sql = [s.strip() for s in DIAGNOSTICS_SQL.split(";") if s.strip()]
        counts = dict(operator.execute(counts_sql).fetchall())
        blockers = operator.execute(blockers_sql).fetchall()
    assert counts["FAILED"] == 1
    assert [(row[1], row[4]) for row in blockers] == [(event_b, event_a)]


def test_unresolved_aggregate_index_exists(db):
    found = db.execute(
        "SELECT 1 FROM pg_indexes "
        "WHERE tablename = 'outbox_events' AND indexname = 'ix_outbox_unresolved_aggregate'"
    ).fetchone()
    assert found is not None
