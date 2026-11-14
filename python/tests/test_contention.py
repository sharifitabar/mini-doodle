"""Contention: a deadlock or serialization failure is answered with 503 and Retry-After, as in Java.

The service never retries inside the request (see docs/adr/0001-slot-insert-contention.md).
"""

import threading
import time
import uuid

import psycopg
import pytest

from minidoodle.adapters.outbound.postgres.slot_repository import PostgresSlotRepository
from minidoodle.domain.errors import SlotContentionError
from minidoodle.domain.ids import SlotId, UserId
from tests.conftest import future

SLOTS = "/api/v1/slots"


def _slot(client, caller, days):
    response = client.post(
        SLOTS, json={"startAt": future(days), "durationMinutes": 60}, headers=caller.headers
    )
    assert response.status_code == 201, response.text
    return response.json()["id"]


@pytest.mark.parametrize("error", [psycopg.errors.DeadlockDetected, psycopg.errors.SerializationFailure])
def test_contention_sqlstates_become_a_contention_error(client, alice, monkeypatch, error):
    uow = client.app.state.slot_service._uow

    def conflicting(self, slot):
        raise error("write lost a race")

    monkeypatch.setattr(PostgresSlotRepository, "insert", conflicting)
    with pytest.raises(SlotContentionError), uow.session() as session:
        session.slots.insert(None)


def test_other_database_errors_are_not_translated(client, monkeypatch):
    uow = client.app.state.slot_service._uow
    with pytest.raises(ValueError), uow.session():
        raise ValueError("a defect stays a defect")


def test_http_answers_503_with_retry_after(client, alice, monkeypatch):
    def conflicting(self, slot):
        raise psycopg.errors.DeadlockDetected("deadlock detected")

    monkeypatch.setattr(PostgresSlotRepository, "insert", conflicting)
    response = client.post(SLOTS, json={"startAt": future(3), "durationMinutes": 60}, headers=alice.headers)
    assert response.status_code == 503
    assert response.headers["Retry-After"] == "1"
    assert response.headers["content-type"].startswith("application/problem+json")
    assert response.json()["type"].endswith("/slot-contention")


def test_a_real_deadlock_is_resolved_with_one_contention_and_one_success(client, alice):
    """Two transactions lock the same two slots in opposite order. PostgreSQL aborts one of them."""
    uow = client.app.state.slot_service._uow
    slot_x = SlotId(uuid.UUID(_slot(client, alice, days=4)))
    slot_y = SlotId(uuid.UUID(_slot(client, alice, days=6)))
    user = UserId(uuid.UUID(alice.user_id))
    barrier = threading.Barrier(2)
    outcomes: list[str] = []
    lock = threading.Lock()

    def take(first, second):
        try:
            with uow.session() as session:
                calendar = session.calendars.calendar_for(user)
                session.slots.get(first, calendar, for_update=True)
                barrier.wait()  # both transactions now hold one lock each
                time.sleep(0.2)
                session.slots.get(second, calendar, for_update=True)
            result = "ok"
        except SlotContentionError:
            result = "contention"
        with lock:
            outcomes.append(result)

    threads = [
        threading.Thread(target=take, args=(slot_x, slot_y)),
        threading.Thread(target=take, args=(slot_y, slot_x)),
    ]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join(timeout=30)
    assert sorted(outcomes) == ["contention", "ok"]
