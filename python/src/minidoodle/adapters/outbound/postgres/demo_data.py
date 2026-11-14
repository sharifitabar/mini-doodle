"""Seeds the demo user and calendar used by the README examples. Idempotent."""

from __future__ import annotations

from uuid import UUID

import psycopg

DEMO_USER_ID = UUID("11111111-1111-1111-1111-111111111111")
DEMO_CALENDAR_ID = UUID("11111111-1111-1111-1111-111111111112")


def seed_demo_user(conn: psycopg.Connection) -> None:
    with conn.transaction():
        conn.execute(
            "INSERT INTO users (id, display_name) VALUES (%s, 'Demo User') ON CONFLICT DO NOTHING",
            (DEMO_USER_ID,),
        )
        conn.execute(
            "INSERT INTO calendars (id, user_id) VALUES (%s, %s) ON CONFLICT DO NOTHING",
            (DEMO_CALENDAR_ID, DEMO_USER_ID),
        )
