"""Composition root: builds the pool, runs migrations at startup and wires the use cases."""

from __future__ import annotations

from collections.abc import AsyncIterator
from contextlib import asynccontextmanager

from fastapi import FastAPI

from minidoodle.adapters.inbound.http.availability_routes import router as availability_router
from minidoodle.adapters.inbound.http.meeting_routes import router as meeting_router
from minidoodle.adapters.inbound.http.problems import register_problem_handlers
from minidoodle.adapters.inbound.http.routes import router
from minidoodle.adapters.outbound.postgres.database import create_pool
from minidoodle.adapters.outbound.postgres.demo_data import seed_demo_user
from minidoodle.adapters.outbound.postgres.migrations import apply_migrations
from minidoodle.adapters.outbound.postgres.unit_of_work import PostgresUnitOfWork
from minidoodle.adapters.outbound.system_clock import SystemClock
from minidoodle.application.availability_service import AvailabilityService
from minidoodle.application.slot_service import SlotService
from minidoodle.config import Settings
from minidoodle.domain.slot import SlotLimits


def create_app(settings: Settings | None = None) -> FastAPI:
    settings = settings or Settings()
    pool = create_pool(settings)

    @asynccontextmanager
    async def lifespan(app: FastAPI) -> AsyncIterator[None]:
        pool.open(wait=True)
        try:
            with pool.connection() as conn:
                apply_migrations(conn, settings.migrations_dir)
                if settings.seed_demo_data:
                    seed_demo_user(conn)
            yield
        finally:
            pool.close()

    app = FastAPI(title="mini-doodle Time Slot API (Python)", version="1.0.0", lifespan=lifespan)
    app.state.slot_service = SlotService(
        PostgresUnitOfWork(pool),
        SystemClock(),
        SlotLimits(max_duration_minutes=settings.slot_max_duration_minutes),
    )
    app.state.availability_service = AvailabilityService(PostgresUnitOfWork(pool))
    register_problem_handlers(app)
    app.include_router(router)
    app.include_router(meeting_router)
    app.include_router(availability_router)
    return app
