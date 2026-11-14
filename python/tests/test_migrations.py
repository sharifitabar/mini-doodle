from pathlib import Path

import psycopg
import pytest

from minidoodle.adapters.outbound.postgres.migrations import MigrationError, apply_migrations, discover
from minidoodle.config import DEFAULT_MIGRATIONS_DIR


def test_migration_files_are_discovered_in_version_order():
    versions = [m.version for m in discover(DEFAULT_MIGRATIONS_DIR)]
    assert versions == sorted(versions, key=lambda v: tuple(int(p) for p in v.split(".")))
    assert versions[:3] == ["1", "2", "3"]


def test_migrations_are_idempotent_and_recorded(client, settings):
    # The client fixture already applied them at startup; a second run applies nothing.
    with psycopg.connect(settings.conninfo) as conn:
        assert apply_migrations(conn, DEFAULT_MIGRATIONS_DIR) == []
        rows = conn.execute(
            "SELECT version, success FROM flyway_schema_history ORDER BY installed_rank"
        ).fetchall()
    assert [row[0] for row in rows][:3] == ["1", "2", "3"]
    assert all(row[1] for row in rows)


def test_changed_migration_is_rejected(settings, tmp_path: Path):
    migrations = tmp_path / "migrations"
    migrations.mkdir()
    script = migrations / "V900__probe.sql"
    script.write_text("CREATE TABLE IF NOT EXISTS migration_probe (id INT);\n")
    try:
        with psycopg.connect(settings.conninfo) as conn:
            assert apply_migrations(conn, migrations) == ["900"]
            script.write_text("CREATE TABLE IF NOT EXISTS migration_probe (id BIGINT);\n")
            with pytest.raises(MigrationError, match="changed after it was applied"):
                apply_migrations(conn, migrations)
    finally:
        with psycopg.connect(settings.conninfo, autocommit=True) as conn:
            conn.execute("DROP TABLE IF EXISTS migration_probe")
            conn.execute("DELETE FROM flyway_schema_history WHERE version = '900'")


def test_checksums_match_flyway_cli_values():
    # Values reported by `flyway validate` for the shared migration files.
    from minidoodle.adapters.outbound.postgres.migrations import checksum_of

    expected = {
        "V1__init.sql": 1535514983,
        "V2__meetings.sql": -1280879932,
        "V3__add_updated_at_to_users_and_calendars.sql": 1890710513,
        "V4__outbox_events.sql": -1679587634,
    }
    for name, value in expected.items():
        assert checksum_of(DEFAULT_MIGRATIONS_DIR / name) == value, name
