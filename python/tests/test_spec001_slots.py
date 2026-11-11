"""Acceptance scenarios for specification 001: time slot management."""

import uuid
from datetime import datetime, timedelta

from tests.conftest import future

SLOTS = "/api/v1/slots"


def create(client, caller, start, minutes=30):
    return client.post(SLOTS, json={"startAt": start, "durationMinutes": minutes}, headers=caller.headers)


def list_all(client, caller, **params):
    return client.get(SLOTS, params=params, headers=caller.headers).json()


# User Story 1: create


def test_create_slot_returns_201_free_with_location(client, alice):
    response = create(client, alice, future(1))
    assert response.status_code == 201
    body = response.json()
    assert body["status"] == "FREE"
    assert body["durationMinutes"] == 30
    start, end = (datetime.fromisoformat(body[k]) for k in ("startAt", "endAt"))
    assert end - start == timedelta(minutes=30)
    assert response.headers["Location"].endswith(f"/api/v1/slots/{body['id']}")
    assert list_all(client, alice)["items"][0]["id"] == body["id"]


def test_non_overlapping_slots_both_exist(client, alice):
    assert create(client, alice, future(1)).status_code == 201
    assert create(client, alice, future(1, minute=60)).status_code == 201
    assert list_all(client, alice)["total"] == 2


def test_overlapping_slot_is_rejected_with_problem(client, alice):
    create(client, alice, future(1))
    response = create(client, alice, future(1, minute=15))
    assert response.status_code == 409
    assert response.headers["content-type"].startswith("application/problem+json")
    assert response.json()["type"].endswith("/slot-overlap")
    assert list_all(client, alice)["total"] == 1


def test_adjacent_slots_are_allowed(client, alice):
    create(client, alice, future(1))
    assert create(client, alice, future(1, minute=30)).status_code == 201


def test_start_in_the_past_is_rejected(client, alice):
    response = create(client, alice, future(-1))
    assert response.status_code == 400
    assert response.json()["type"].endswith("/invalid-slot")


def test_zero_or_negative_duration_is_rejected(client, alice):
    assert create(client, alice, future(1), 0).status_code == 400
    assert create(client, alice, future(1), -5).status_code == 400


def test_duration_above_limit_is_rejected(client, alice):
    assert create(client, alice, future(1), 1441).status_code == 400


def test_naive_start_without_offset_is_rejected(client, alice):
    response = client.post(
        SLOTS, json={"startAt": "2030-01-01T09:00:00", "durationMinutes": 30}, headers=alice.headers
    )
    assert response.status_code == 400


def test_offset_input_is_normalized_to_utc(client, alice):
    response = create(client, alice, "2030-06-01T10:00:00+02:00", 30)
    assert response.status_code == 201
    assert response.json()["startAt"] == "2030-06-01T08:00:00Z"


def test_dst_boundary_end_is_correct(client, alice):
    # 2030-03-31 is the Central European DST change; 01:30 UTC plus 120 minutes ends 03:30 UTC.
    response = create(client, alice, "2030-03-31T01:30:00Z", 120)
    assert response.status_code == 201
    assert response.json()["endAt"] == "2030-03-31T03:30:00Z"


# User Story 2: busy and free


def test_mark_busy_then_free(client, alice):
    slot_id = create(client, alice, future(1)).json()["id"]
    busy = client.patch(f"{SLOTS}/{slot_id}", json={"status": "BUSY"}, headers=alice.headers)
    assert busy.status_code == 200 and busy.json()["status"] == "BUSY"
    assert client.get(f"{SLOTS}/{slot_id}", headers=alice.headers).json()["status"] == "BUSY"
    free = client.patch(f"{SLOTS}/{slot_id}", json={"status": "FREE"}, headers=alice.headers)
    assert free.json()["status"] == "FREE"


def test_setting_the_current_status_succeeds_unchanged(client, alice):
    body = create(client, alice, future(1)).json()
    response = client.patch(f"{SLOTS}/{body['id']}", json={"status": "FREE"}, headers=alice.headers)
    assert response.status_code == 200
    assert response.json()["updatedAt"] == body["updatedAt"]


# User Story 3: modify time


def test_change_duration_updates_end_time(client, alice):
    slot_id = create(client, alice, future(1)).json()["id"]
    response = client.patch(f"{SLOTS}/{slot_id}", json={"durationMinutes": 45}, headers=alice.headers)
    assert response.status_code == 200
    body = response.json()
    assert body["durationMinutes"] == 45
    assert body["endAt"] != body["startAt"]


def test_change_start_to_free_period(client, alice):
    slot_id = create(client, alice, future(1)).json()["id"]
    new_start = future(2)
    response = client.patch(f"{SLOTS}/{slot_id}", json={"startAt": new_start}, headers=alice.headers)
    assert response.status_code == 200
    assert response.json()["startAt"] == new_start


def test_modification_that_overlaps_is_rejected_and_unchanged(client, alice):
    first = create(client, alice, future(1)).json()
    create(client, alice, future(1, minute=60))
    response = client.patch(f"{SLOTS}/{first['id']}", json={"durationMinutes": 90}, headers=alice.headers)
    assert response.status_code == 409
    assert client.get(f"{SLOTS}/{first['id']}", headers=alice.headers).json()["durationMinutes"] == 30


def test_empty_patch_is_rejected(client, alice):
    slot_id = create(client, alice, future(1)).json()["id"]
    assert client.patch(f"{SLOTS}/{slot_id}", json={}, headers=alice.headers).status_code == 400


# User Story 4: delete and ownership


def test_deleted_slot_disappears(client, alice):
    slot_id = create(client, alice, future(1)).json()["id"]
    assert client.delete(f"{SLOTS}/{slot_id}", headers=alice.headers).status_code == 204
    assert client.get(f"{SLOTS}/{slot_id}", headers=alice.headers).status_code == 404
    assert list_all(client, alice)["total"] == 0


def test_unknown_slot_is_not_found(client, alice):
    assert client.delete(f"{SLOTS}/{uuid.uuid4()}", headers=alice.headers).status_code == 404


def test_other_users_slot_is_invisible_and_untouched(client, alice, make_user):
    bob = make_user()
    slot_id = create(client, alice, future(1)).json()["id"]
    assert client.get(f"{SLOTS}/{slot_id}", headers=bob.headers).status_code == 404
    assert client.patch(f"{SLOTS}/{slot_id}", json={"status": "BUSY"}, headers=bob.headers).status_code == 404
    assert client.delete(f"{SLOTS}/{slot_id}", headers=bob.headers).status_code == 404
    assert client.get(f"{SLOTS}/{slot_id}", headers=alice.headers).json()["status"] == "FREE"


# Authorization of the caller (FR-016)


def test_unknown_caller_is_forbidden(client):
    response = client.get(SLOTS, headers={"X-User-Id": str(uuid.uuid4())})
    assert response.status_code == 403


def test_missing_caller_header_is_bad_request(client):
    assert client.get(SLOTS).status_code == 400


def test_malformed_caller_header_is_bad_request(client):
    assert client.get(SLOTS, headers={"X-User-Id": "not-a-uuid"}).status_code == 400


# Listing (FR-007)


def test_list_is_paginated_and_bounded(client, alice):
    for minute in range(0, 180, 30):
        create(client, alice, future(1, minute=minute))
    page = list_all(client, alice, limit=2, offset=1)
    assert page["limit"] == 2 and page["offset"] == 1 and page["total"] == 6
    assert len(page["items"]) == 2
    assert client.get(SLOTS, params={"limit": 101}, headers=alice.headers).status_code == 400


def test_list_filters_by_status_and_window(client, alice):
    first = create(client, alice, future(1)).json()
    create(client, alice, future(3))
    client.patch(f"{SLOTS}/{first['id']}", json={"status": "BUSY"}, headers=alice.headers)
    assert list_all(client, alice, status="BUSY")["total"] == 1
    window = list_all(client, alice, **{"from": future(0.5), "to": future(2)})
    assert window["total"] == 1 and window["items"][0]["id"] == first["id"]


def test_list_rejects_reversed_window(client, alice):
    response = client.get(SLOTS, params={"from": future(2), "to": future(1)}, headers=alice.headers)
    assert response.status_code == 400
    assert response.json()["type"].endswith("/invalid-time-frame")


def new_slot_for(client, caller, days=7) -> str:
    """Creates a free slot far enough ahead for concurrency tests and returns its id."""
    response = client.post(
        SLOTS, json={"startAt": future(days), "durationMinutes": 60}, headers=caller.headers
    )
    assert response.status_code == 201, response.text
    return response.json()["id"]
