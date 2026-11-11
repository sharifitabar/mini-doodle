"""Settings loaded from environment variables named like the Java service."""

from __future__ import annotations

from pathlib import Path

from pydantic import Field
from pydantic_settings import BaseSettings, SettingsConfigDict

DEFAULT_MIGRATIONS_DIR = (
    Path(__file__).resolve().parents[3] / "src" / "main" / "resources" / "db" / "migration"
)


class Settings(BaseSettings):
    """Runtime configuration. Defaults match `src/main/resources/application.yml`."""

    model_config = SettingsConfigDict(extra="ignore")

    # Accepts the JDBC form (`jdbc:postgresql://…`) used by the Java service as well as a plain URL.
    db_url: str = Field(default="postgresql://localhost:5432/minidoodle", alias="DB_URL")
    db_user: str = Field(default="minidoodle", alias="DB_USER")
    db_password: str = Field(default="minidoodle", alias="DB_PASSWORD")
    migrations_dir: Path = Field(default=DEFAULT_MIGRATIONS_DIR, alias="MIGRATIONS_DIR")
    slot_max_duration_minutes: int = Field(default=1440, alias="SLOT_MAX_DURATION_MINUTES", ge=1)
    server_port: int = Field(default=8081, alias="SERVER_PORT")
    # Mirrors `app.seed-demo-data` in the Java service: seeds the demo user for local runs.
    seed_demo_data: bool = Field(default=False, alias="APP_SEED_DEMO_DATA")

    @property
    def conninfo(self) -> str:
        from psycopg.conninfo import make_conninfo

        url = self.db_url.removeprefix("jdbc:")
        return make_conninfo(url, user=self.db_user, password=self.db_password)
