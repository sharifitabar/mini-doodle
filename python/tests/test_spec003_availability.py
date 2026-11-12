"""Acceptance scenarios for specification 003: the aggregated availability query."""

import uuid
from datetime import UTC, datetime, timedelta

from tests.conftest import future

SLOTS = "/api/v1/slots"
AVAIL = "/api/v1/availability"


def frame(days_from: float = 1, days_to: float = 2) -> dict:
    return {"from": future(days_from), "to": future(days_to)}


def create(client, caller, start, minutes=60):
    response = client.post(SLOTS, json={"startAt": start, "durationMinutes": minutes}, headers=caller.headers)
    assert response.status_code == 201, response.text
    return response.json()


def query(client, caller, params):
    return client.get(AVAIL, params=params, headers=caller.headers)


def at(base: datetime, hours: float) -> str:
    return (base + timedelta(hours=hours)).isoformat().replace("+00:00", "Z")


def base_day() -> datetime:
    return (datetime.now(UTC) + timedelta(days=3)).replace(hour=0, minute=0, second=0, microsecond=0)


def test_no_slots_gives_one_unallocated_interval(client, alice):
    params = frame()
    body = query(client, alice, params).json()
    assert body["from"] == params["from"] and body["to"] == params["to"]
    assert [i["kind"] for i in body["intervals"]] == ["UNALLOCATED"]


def test_free_slots_merge_and_are_clipped_and_ordered(client, alice):
    day = base_day()
    create(client, alice, at(day, 9))
    create(client, alice, at(day, 10))  # touches the first, so they merge
    create(client, alice, at(day, -2), minutes=180)  # ends 01:00, so it is clipped to the frame start
    params = {"from": at(day, 0), "to": at(day, 12)}
    intervals = query(client, alice, params).json()["intervals"]
    assert intervals == [
        {"startAt": at(day, 0), "endAt": at(day, 1), "kind": "FREE"},
        {"startAt": at(day, 1), "endAt": at(day, 9), "kind": "UNALLOCATED"},
        {"startAt": at(day, 9), "endAt": at(day, 11), "kind": "FREE"},
        {"startAt": at(day, 11), "endAt": at(day, 12), "kind": "UNALLOCATED"},
    ]


def test_precise_windows_for_a_known_layout(client, alice):
    day = base_day()
    create(client, alice, at(day, 9), minutes=60)  # FREE 09-10
    create(client, alice, at(day, 10), minutes=60)  # FREE 10-11, merges with the above
    busy = create(client, alice, at(day, 12), minutes=30)
    client.patch(f"{SLOTS}/{busy['id']}", json={"status": "BUSY"}, headers=alice.headers)
    params = {"from": at(day, 8), "to": at(day, 13)}
    intervals = query(client, alice, params).json()["intervals"]
    assert intervals == [
        {"startAt": at(day, 8), "endAt": at(day, 9), "kind": "UNALLOCATED"},
        {"startAt": at(day, 9), "endAt": at(day, 11), "kind": "FREE"},
        {"startAt": at(day, 11), "endAt": at(day, 12), "kind": "UNALLOCATED"},
        {"startAt": at(day, 12), "endAt": at(day, 12.5), "kind": "BUSY"},
        {"startAt": at(day, 12.5), "endAt": at(day, 13), "kind": "UNALLOCATED"},
    ]


def test_slot_holding_a_meeting_is_busy(client, alice):
    day = base_day()
    slot = create(client, alice, at(day, 9))
    client.post(
        f"{SLOTS}/{slot['id']}/meeting",
        json={"title": "Review", "participants": [{"name": "Ada"}]},
        headers=alice.headers,
    )
    kinds = [
        i["kind"] for i in query(client, alice, {"from": at(day, 9), "to": at(day, 10)}).json()["intervals"]
    ]
    assert kinds == ["BUSY"]


def test_meeting_booking_is_reflected_in_next_read(client, alice):
    day = base_day()
    slot = create(client, alice, at(day, 9))
    before = query(client, alice, {"from": at(day, 9), "to": at(day, 10)}).json()["intervals"]
    assert before[0]["kind"] == "FREE"
    client.post(
        f"{SLOTS}/{slot['id']}/meeting",
        json={"title": "x", "participants": [{"name": "a"}]},
        headers=alice.headers,
    )
    after = query(client, alice, {"from": at(day, 9), "to": at(day, 10)}).json()["intervals"]
    assert after[0]["kind"] == "BUSY"


def test_other_users_slots_are_not_disclosed(client, alice, make_user):
    bob = make_user()
    day = base_day()
    create(client, bob, at(day, 9))
    intervals = query(client, alice, {"from": at(day, 8), "to": at(day, 10)}).json()["intervals"]
    assert [i["kind"] for i in intervals] == ["UNALLOCATED"]


def test_query_is_read_only(client, alice, db):
    day = base_day()
    create(client, alice, at(day, 9))
    before = db.execute("SELECT count(*), coalesce(sum(duration_minutes), 0) FROM time_slots").fetchone()
    query(client, alice, {"from": at(day, 8), "to": at(day, 12)})
    after = db.execute("SELECT count(*), coalesce(sum(duration_minutes), 0) FROM time_slots").fetchone()
    assert before == after


def test_inverted_or_equal_frame_is_rejected(client, alice):
    day = base_day()
    response = query(client, alice, {"from": at(day, 5), "to": at(day, 5)})
    assert response.status_code == 400
    assert response.json()["type"].endswith("/invalid-time-frame")
    assert query(client, alice, {"from": at(day, 6), "to": at(day, 5)}).status_code == 400


def test_missing_bound_is_rejected(client, alice):
    day = base_day()
    assert query(client, alice, {"from": at(day, 0)}).status_code == 400
    assert query(client, alice, {"to": at(day, 1)}).status_code == 400


def test_frame_over_31_days_is_rejected_and_31_days_accepted(client, alice):
    day = base_day()
    assert query(client, alice, {"from": at(day, 0), "to": at(day, 31 * 24 + 1)}).status_code == 400
    assert query(client, alice, {"from": at(day, 0), "to": at(day, 31 * 24)}).status_code == 200


def test_unknown_caller_is_forbidden(client):
    day = base_day()
    response = client.get(
        AVAIL, params={"from": at(day, 0), "to": at(day, 1)}, headers={"X-User-Id": str(uuid.uuid4())}
    )
    assert response.status_code == 403


def test_missing_caller_is_bad_request(client):
    day = base_day()
    assert client.get(AVAIL, params={"from": at(day, 0), "to": at(day, 1)}).status_code == 400
