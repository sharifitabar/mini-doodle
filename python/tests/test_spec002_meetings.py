"""Acceptance scenarios for specification 002: meeting scheduling on time slots."""

import uuid
from datetime import UTC, datetime, timedelta

import psycopg

from tests.conftest import future

SLOTS = "/api/v1/slots"
PARTICIPANT = {"name": "Ada Lovelace", "email": "ada@example.com"}


def new_slot(client, caller, days=1, minute=0, minutes=60) -> dict:
    response = client.post(
        SLOTS, json={"startAt": future(days, minute), "durationMinutes": minutes}, headers=caller.headers
    )
    assert response.status_code == 201, response.text
    return response.json()


def book(client, caller, slot_id, **overrides):
    body = {"title": "Sprint planning", "participants": [PARTICIPANT]} | overrides
    return client.post(f"{SLOTS}/{slot_id}/meeting", json=body, headers=caller.headers)


def slot(client, caller, slot_id) -> dict:
    return client.get(f"{SLOTS}/{slot_id}", headers=caller.headers).json()


# User Story 1: book


def test_booking_creates_meeting_and_marks_slot_busy(client, alice):
    created = new_slot(client, alice)
    response = book(client, alice, created["id"], description="Kick off")
    assert response.status_code == 201
    body = response.json()
    assert body["slotId"] == created["id"]
    assert body["title"] == "Sprint planning"
    assert body["description"] == "Kick off"
    assert body["participants"] == [PARTICIPANT]
    assert body["startAt"] == created["startAt"] and body["endAt"] == created["endAt"]
    assert response.headers["Location"].endswith(f"/api/v1/slots/{created['id']}/meeting")
    assert slot(client, alice, created["id"])["status"] == "BUSY"


def test_second_booking_on_the_same_slot_is_rejected(client, alice):
    created = new_slot(client, alice)
    assert book(client, alice, created["id"]).status_code == 201
    response = book(client, alice, created["id"], title="Another")
    assert response.status_code == 409
    assert response.json()["type"].endswith("/meeting-conflict")
    assert (
        client.get(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers).json()["title"]
        == "Sprint planning"
    )


def test_booking_a_busy_slot_without_meeting_is_rejected(client, alice):
    created = new_slot(client, alice)
    client.patch(f"{SLOTS}/{created['id']}", json={"status": "BUSY"}, headers=alice.headers)
    assert book(client, alice, created["id"]).status_code == 409


def test_booking_another_users_slot_is_not_found(client, alice, make_user):
    bob = make_user()
    created = new_slot(client, alice)
    response = book(client, bob, created["id"])
    assert response.status_code == 404
    assert client.get(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers).status_code == 404


def test_booking_unknown_slot_is_not_found(client, alice):
    assert book(client, alice, uuid.uuid4()).status_code == 404


def test_title_is_required_and_bounded(client, alice):
    created = new_slot(client, alice)
    assert book(client, alice, created["id"], title="").status_code == 400
    assert book(client, alice, created["id"], title="   ").status_code == 400
    assert book(client, alice, created["id"], title="x" * 201).status_code == 400
    assert book(client, alice, created["id"], title="x" * 200).status_code == 201


def test_missing_title_is_rejected(client, alice):
    created = new_slot(client, alice)
    response = client.post(
        f"{SLOTS}/{created['id']}/meeting", json={"participants": [PARTICIPANT]}, headers=alice.headers
    )
    assert response.status_code == 400


def test_at_least_one_participant_is_required(client, alice):
    created = new_slot(client, alice)
    assert book(client, alice, created["id"], participants=[]).status_code == 400


def test_participant_needs_a_name_or_an_email(client, alice):
    created = new_slot(client, alice)
    assert book(client, alice, created["id"], participants=[{"name": " "}]).status_code == 400


def test_participant_email_must_be_valid(client, alice):
    created = new_slot(client, alice)
    assert book(client, alice, created["id"], participants=[{"email": "not-an-email"}]).status_code == 400


def test_participant_name_only_is_allowed(client, alice):
    created = new_slot(client, alice)
    response = book(client, alice, created["id"], participants=[{"name": "Grace"}])
    assert response.status_code == 201
    assert response.json()["participants"] == [{"name": "Grace"}]


def test_description_is_optional_and_bounded(client, alice):
    created = new_slot(client, alice)
    response = book(client, alice, created["id"])
    assert response.json()["description"] is None
    assert (
        book(client, alice, new_slot(client, alice, minute=120)["id"], description="x" * 2001).status_code
        == 400
    )


def test_booking_a_slot_that_started_in_the_past_is_rejected(client, alice, db):
    created = new_slot(client, alice)
    # Move the slot into the past directly in the database, since the API forbids it.
    past = datetime.now(UTC) - timedelta(hours=1)
    db.execute("UPDATE time_slots SET start_at = %s WHERE id = %s", (past, created["id"]))
    response = book(client, alice, created["id"])
    assert response.status_code == 400
    assert response.json()["type"].endswith("/invalid-slot")


# User Story 2: view


def test_owner_reads_the_meeting_with_slot_window(client, alice):
    created = new_slot(client, alice)
    book(client, alice, created["id"], description="Kick off")
    body = client.get(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers).json()
    assert body["title"] == "Sprint planning"
    assert body["participants"] == [PARTICIPANT]
    assert body["startAt"] == created["startAt"] and body["endAt"] == created["endAt"]


def test_reading_a_slot_without_meeting_is_not_found(client, alice):
    created = new_slot(client, alice)
    response = client.get(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers)
    assert response.status_code == 404
    assert response.json()["type"].endswith("/meeting-not-found")


def test_other_user_cannot_read_the_meeting(client, alice, make_user):
    bob = make_user()
    created = new_slot(client, alice)
    book(client, alice, created["id"])
    response = client.get(f"{SLOTS}/{created['id']}/meeting", headers=bob.headers)
    assert response.status_code == 404
    assert "Sprint planning" not in response.text


# User Story 3: cancel


def test_cancel_removes_meeting_and_frees_slot(client, alice):
    created = new_slot(client, alice)
    book(client, alice, created["id"])
    assert client.delete(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers).status_code == 204
    assert client.get(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers).status_code == 404
    assert slot(client, alice, created["id"])["status"] == "FREE"


def test_cancel_without_meeting_is_not_found(client, alice):
    created = new_slot(client, alice)
    assert client.delete(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers).status_code == 404


def test_other_user_cannot_cancel_the_meeting(client, alice, make_user):
    bob = make_user()
    created = new_slot(client, alice)
    book(client, alice, created["id"])
    assert client.delete(f"{SLOTS}/{created['id']}/meeting", headers=bob.headers).status_code == 404
    assert client.get(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers).status_code == 200


def test_slot_can_be_rebooked_after_cancel(client, alice):
    created = new_slot(client, alice)
    book(client, alice, created["id"])
    client.delete(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers)
    assert book(client, alice, created["id"], title="Rebooked").status_code == 201


# Slot operations while a meeting exists (FR-010)


def test_slot_changes_and_delete_conflict_while_meeting_exists(client, alice):
    created = new_slot(client, alice)
    book(client, alice, created["id"])
    assert (
        client.patch(
            f"{SLOTS}/{created['id']}", json={"durationMinutes": 45}, headers=alice.headers
        ).status_code
        == 409
    )
    assert (
        client.patch(
            f"{SLOTS}/{created['id']}", json={"startAt": future(3)}, headers=alice.headers
        ).status_code
        == 409
    )
    assert (
        client.patch(f"{SLOTS}/{created['id']}", json={"status": "FREE"}, headers=alice.headers).status_code
        == 409
    )
    assert client.delete(f"{SLOTS}/{created['id']}", headers=alice.headers).status_code == 409
    assert slot(client, alice, created["id"])["durationMinutes"] == 60


def test_slot_changes_succeed_after_cancel(client, alice):
    created = new_slot(client, alice)
    book(client, alice, created["id"])
    client.delete(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers)
    assert (
        client.patch(
            f"{SLOTS}/{created['id']}", json={"durationMinutes": 45}, headers=alice.headers
        ).status_code
        == 200
    )
    assert client.delete(f"{SLOTS}/{created['id']}", headers=alice.headers).status_code == 204


def test_meeting_rows_are_removed_with_cancel(client, alice, db: psycopg.Connection):
    created = new_slot(client, alice)
    book(client, alice, created["id"])
    client.delete(f"{SLOTS}/{created['id']}/meeting", headers=alice.headers)
    left = db.execute("SELECT count(*) FROM meeting_participants").fetchone()[0]
    assert left == 0
