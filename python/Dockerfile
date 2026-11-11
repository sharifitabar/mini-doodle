# Build from the repository root: docker build -f python/Dockerfile .
# The migrations are the Java service's Flyway files, so both services share one schema (Q3).
FROM python:3.12-slim AS runtime

RUN pip install --no-cache-dir uv==0.12.7
WORKDIR /app

COPY python/pyproject.toml python/uv.lock ./
RUN uv sync --frozen --no-dev --no-install-project

COPY python/src ./src
RUN uv sync --frozen --no-dev

COPY src/main/resources/db/migration /migrations
# Host files may be owner-only; the runtime user must read every migration.
RUN chmod -R a+rX /migrations
ENV MIGRATIONS_DIR=/migrations \
    PATH="/app/.venv/bin:$PATH" \
    PYTHONUNBUFFERED=1

RUN useradd --system --uid 1001 appuser
USER appuser
EXPOSE 8081
CMD ["uvicorn", "minidoodle.main:create_app", "--factory", "--host", "0.0.0.0", "--port", "8081"]
