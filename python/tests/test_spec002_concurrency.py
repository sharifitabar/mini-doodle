"""SC-002: a slot never holds two meetings, even when booking requests race."""

import threading
import uuid

from minidoodle.application.slot_service import SlotService
from minidoodle.domain.errors import MeetingConflictError
from minidoodle.domain.ids import SlotId, UserId
from minidoodle.domain.meeting import Participant
from tests.test_spec001_slots import new_slot_for


def test_racing_bookings_on_one_slot_yield_exactly_one_meeting(client, alice):
    service: SlotService = client.app.state.slot_service
    slot_id = new_slot_for(client, alice)
    barrier = threading.Barrier(8)
    outcomes: list[str] = []
    lock = threading.Lock()

    def attempt(index: int) -> None:
        barrier.wait()
        try:
            service.book_meeting(
                UserId(uuid.UUID(alice.user_id)),
                SlotId(uuid.UUID(slot_id)),
                title=f"Meeting {index}",
                description=None,
                participants=[Participant(f"Guest {index}", None)],
            )
            result = "booked"
        except MeetingConflictError:
            result = "conflict"
        with lock:
            outcomes.append(result)

    threads = [threading.Thread(target=attempt, args=(i,)) for i in range(8)]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()

    assert outcomes.count("booked") == 1
    assert outcomes.count("conflict") == 7
