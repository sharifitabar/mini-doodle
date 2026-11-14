"""Applies the Flyway SQL files in version order and records them in `flyway_schema_history`.

The table and checksum follow Flyway's layout, so a later Flyway CLI run sees the same history.
The checksum is Flyway's: a CRC32 over the content of each line, with line terminators and the
byte-order mark removed, stored as a signed 32-bit integer.
"""

from __future__ import annotations

import re
import time
import zlib
from dataclasses import dataclass
from pathlib import Path

import psycopg

LOCK_KEY = 4_815_162_342  # Arbitrary constant: serializes migration runs across instances.
_FILE_PATTERN = re.compile(r"^V(\d+(?:_\d+)*)__(.+)\.sql$")
_HISTORY_DDL = """
CREATE TABLE IF NOT EXISTS flyway_schema_history (
    installed_rank INTEGER NOT NULL PRIMARY KEY,
    version        VARCHAR(50),
    description    VARCHAR(200) NOT NULL,
    type           VARCHAR(20) NOT NULL,
    script         VARCHAR(1000) NOT NULL,
    checksum       INTEGER,
    installed_by   VARCHAR(100) NOT NULL,
    installed_on   TIMESTAMP NOT NULL DEFAULT now(),
    execution_time INTEGER NOT NULL,
    success        BOOLEAN NOT NULL
)
"""


class MigrationError(RuntimeError):
    """A migration file is malformed, changed after it ran, or failed to apply."""


@dataclass(frozen=True, slots=True)
class MigrationFile:
    version: str
    description: str
    path: Path

    @property
    def sort_key(self) -> tuple[int, ...]:
        return tuple(int(part) for part in self.version.split("."))


def discover(directory: Path) -> list[MigrationFile]:
    files: list[MigrationFile] = []
    for path in directory.iterdir():
        match = _FILE_PATTERN.match(path.name)
        if match is None:
            continue
        version = match.group(1).replace("_", ".")
        files.append(MigrationFile(version, match.group(2).replace("_", " "), path))
    return sorted(files, key=lambda migration: migration.sort_key)


_LINE_BREAK = re.compile(r"\r\n|\r|\n")


def checksum_of(path: Path) -> int:
    """Flyway's checksum for a SQL file. Matches the value `flyway validate` computes."""
    text = path.read_bytes().decode("utf-8").removeprefix("\ufeff")
    crc = 0
    for line in _LINE_BREAK.split(text):
        crc = zlib.crc32(line.encode("utf-8"), crc)
    return crc - (1 << 32) if crc >= (1 << 31) else crc


def apply_migrations(conn: psycopg.Connection, directory: Path) -> list[str]:
    """Applies pending migrations and returns their versions. Already applied ones are verified."""
    if not directory.is_dir():
        raise MigrationError(f"Migration directory not found: {directory}")
    files = discover(directory)

    conn.execute("SELECT pg_advisory_lock(%s)", (LOCK_KEY,))
    try:
        conn.execute(_HISTORY_DDL)
        applied = {
            row[0]: (row[1], row[2])
            for row in conn.execute("SELECT version, checksum, success FROM flyway_schema_history").fetchall()
        }
        applied_versions: list[str] = []
        for migration in files:
            if migration.version in applied:
                stored_checksum, success = applied[migration.version][0], applied[migration.version][1]
                if not success:
                    raise MigrationError(f"Migration {migration.version} previously failed")
                if stored_checksum != checksum_of(migration.path):
                    raise MigrationError(f"Migration {migration.version} changed after it was applied")
                continue
            _apply_one(conn, migration)
            applied_versions.append(migration.version)
        conn.commit()
        return applied_versions
    except Exception:
        conn.rollback()
        raise
    finally:
        conn.execute("SELECT pg_advisory_unlock(%s)", (LOCK_KEY,))
        conn.commit()


def _apply_one(conn: psycopg.Connection, migration: MigrationFile) -> None:
    started = time.monotonic()
    sql = migration.path.read_text(encoding="utf-8-sig")
    with conn.transaction():
        conn.execute(sql)
        rank = conn.execute(
            "SELECT COALESCE(MAX(installed_rank), 0) + 1 FROM flyway_schema_history"
        ).fetchone()[0]
        conn.execute(
            """
            INSERT INTO flyway_schema_history
                (installed_rank, version, description, type, script, checksum,
                 installed_by, execution_time, success)
            VALUES (%s, %s, %s, 'SQL', %s, %s, current_user, %s, TRUE)
            """,
            (
                rank,
                migration.version,
                migration.description,
                migration.path.name,
                checksum_of(migration.path),
                int((time.monotonic() - started) * 1000),
            ),
        )
