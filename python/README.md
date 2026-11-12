# mini-doodle Python service

A Python implementation of the time slot API in `specs/`. It serves the same contract as the Java service
(`specs/001-time-slot-management/contracts/openapi.yaml`) and shares its Flyway SQL migrations.
Implemented so far: specifications 001 (time slots), 002 (meeting scheduling) and 003 (availability query).

## Run with docker-compose

```bash
docker compose up --build db python-app
```

The service listens on <http://localhost:8081>. It seeds the demo user, the same as the Java service.

```bash
curl -H 'X-User-Id: 11111111-1111-1111-1111-111111111111' http://localhost:8081/api/v1/slots
```

The `python-app` service needs the `minidoodle_python` database. A fresh `db` volume creates it from
`docker/initdb/`. An existing volume needs it once:

```bash
docker compose exec db psql -U minidoodle -d minidoodle -c 'CREATE DATABASE minidoodle_python OWNER minidoodle;'
```

## Run locally

Requires Python 3.12, [uv](https://docs.astral.sh/uv/), and Docker (the tests start PostgreSQL with Testcontainers).

```bash
cd python
uv sync
uv run pytest          # unit, acceptance, contract and concurrency tests
uv run lint-imports    # layering rules
uv run ruff check src tests
```

## Configuration

Names and defaults match the Java service where a setting exists in both.

| Variable                       | Default                                          | Purpose                                    |
|--------------------------------|--------------------------------------------------|--------------------------------------------|
| `DB_URL`                       | `postgresql://localhost:5432/minidoodle`         | PostgreSQL URL; a `jdbc:` prefix is accepted |
| `DB_USER` / `DB_PASSWORD`      | `minidoodle` / `minidoodle`                      | Database credentials                       |
| `MIGRATIONS_DIR`               | `../src/main/resources/db/migration`             | Flyway SQL files, applied at startup       |
| `SLOT_MAX_DURATION_MINUTES`    | `1440`                                           | Longest allowed slot                       |
| `APP_SEED_DEMO_DATA`           | `false`                                          | Seeds the demo user at startup             |

## Layout

```
src/minidoodle/
  domain/                 framework-free model (TimeSlot, TimeRange, errors)
  application/            use cases (SlotService) and the ports they need
  adapters/inbound/http/  FastAPI routes, schemas, RFC 7807 problems
  adapters/outbound/      PostgreSQL repositories, migrations, clock
  main.py                 composition root and startup (migrations, demo data)
```

`import-linter` (in `pyproject.toml`) keeps `domain/` free of frameworks and `application/` free of adapters.
