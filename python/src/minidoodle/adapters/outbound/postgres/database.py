"""Connection pool factory."""

from __future__ import annotations

from psycopg_pool import ConnectionPool

from minidoodle.config import Settings


def create_pool(settings: Settings) -> ConnectionPool:
    return ConnectionPool(settings.conninfo, min_size=1, max_size=10, open=False)
