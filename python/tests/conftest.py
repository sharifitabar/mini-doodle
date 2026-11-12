"""Shared fixtures: one PostgreSQL container per test session and seeded users per test."""

from __future__ import annotations

import uuid
from collections.abc import Iterator
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta

import psycopg
import pytest
from fastapi.testclient import TestClient
from testcontainers.community.postgres import PostgresContainer

from minidoodle.config import Settings
from minidoodle.main import create_app


@pytest.fixture(scope="session")
def settings() -> Iterator[Settings]:
    with PostgresContainer(
        "postgres:16", username="minidoodle", password="minidoodle", dbname="minidoodle"
    ) as pg:
        url = f"postgresql://{pg.get_container_host_ip()}:{pg.get_exposed_port(5432)}/minidoodle"
        # The background relay runs once at startup and then waits for an hour, so tests drive it.
        yield Settings(
            DB_URL=url,
            DB_USER="minidoodle",
            DB_PASSWORD="minidoodle",
            OUTBOX_POLL_INTERVAL="1h",
            OUTBOX_CLEANUP_INTERVAL="1h",
        )


@pytest.fixture(scope="session")
def client(settings: Settings) -> Iterator[TestClient]:
    # Entering the client runs the lifespan: pool open, migrations applied.
    with TestClient(create_app(settings)) as test_client:
        yield test_client


@pytest.fixture
def db(settings: Settings) -> Iterator[psycopg.Connection]:
    with psycopg.connect(settings.conninfo, autocommit=True) as conn:
        conn.execute(
            "TRUNCATE users, calendars, time_slots, meetings, meeting_participants, outbox_events CASCADE"
        )
        yield conn


@dataclass(frozen=True)
class Caller:
    user_id: str

    @property
    def headers(self) -> dict[str, str]:
        return {"X-User-Id": self.user_id}


@pytest.fixture
def make_user(db: psycopg.Connection):
    def _make() -> Caller:
        user_id = uuid.uuid4()
        db.execute("INSERT INTO users (id, display_name) VALUES (%s, %s)", (user_id, f"user-{user_id}"))
        db.execute("INSERT INTO calendars (id, user_id) VALUES (%s, %s)", (uuid.uuid4(), user_id))
        return Caller(str(user_id))

    return _make


@pytest.fixture
def alice(make_user) -> Caller:
    return make_user()


def future(days: float = 1, minute: int = 0) -> str:
    """An ISO-8601 instant in UTC, `days` ahead of now, on a whole minute."""
    moment = datetime.now(UTC).replace(second=0, microsecond=0) + timedelta(days=days, minutes=minute)
    return moment.isoformat().replace("+00:00", "Z")
