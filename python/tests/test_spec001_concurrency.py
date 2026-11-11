"""SC-002: overlaps are rejected even when concurrent requests race past the pre-check."""

import threading
import uuid
from datetime import UTC, datetime, timedelta

from minidoodle.application.slot_service import SlotService
from minidoodle.domain.errors import SlotOverlapError
from minidoodle.domain.ids import UserId


def test_racing_overlapping_creates_yield_exactly_one_slot(client, alice):
    service: SlotService = client.app.state.slot_service
    start = datetime.now(UTC).replace(second=0, microsecond=0) + timedelta(days=5)
    barrier = threading.Barrier(8)
    outcomes: list[str] = []
    lock = threading.Lock()

    def attempt(offset_minutes: int) -> None:
        barrier.wait()
        try:
            service.create_slot(
                UserId(uuid.UUID(alice.user_id)), start + timedelta(minutes=offset_minutes), 60
            )
            result = "created"
        except SlotOverlapError:
            result = "overlap"
        with lock:
            outcomes.append(result)

    threads = [threading.Thread(target=attempt, args=(i * 5,)) for i in range(8)]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()

    # Every start lies within 35 minutes and each slot lasts 60, so all eight pairwise overlap.
    assert outcomes.count("created") == 1
    assert outcomes.count("overlap") == 7
