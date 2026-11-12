"""Composition root: builds the pool, runs migrations at startup, starts the outbox relay and
wires the use cases."""

from __future__ import annotations

import asyncio
import logging
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager, suppress

from fastapi import FastAPI
from prometheus_client import CollectorRegistry

from minidoodle.adapters.inbound.http.availability_routes import router as availability_router
from minidoodle.adapters.inbound.http.meeting_routes import router as meeting_router
from minidoodle.adapters.inbound.http.metrics_routes import router as metrics_router
from minidoodle.adapters.inbound.http.problems import register_problem_handlers
from minidoodle.adapters.inbound.http.routes import router
from minidoodle.adapters.outbound.observability.outbox_metrics import OutboxMetrics
from minidoodle.adapters.outbound.outbox.log_publisher import LogEventPublisher
from minidoodle.adapters.outbound.outbox.relay import OutboxRelay
from minidoodle.adapters.outbound.postgres.database import create_pool
from minidoodle.adapters.outbound.postgres.demo_data import seed_demo_user
from minidoodle.adapters.outbound.postgres.migrations import apply_migrations
from minidoodle.adapters.outbound.postgres.unit_of_work import PostgresUnitOfWork
from minidoodle.adapters.outbound.system_clock import SystemClock
from minidoodle.application.availability_service import AvailabilityService
from minidoodle.application.slot_service import SlotService
from minidoodle.config import Settings, parse_duration
from minidoodle.domain.slot import SlotLimits


def create_app(settings: Settings | None = None) -> FastAPI:
    settings = settings or Settings()
    logging.basicConfig(
        level=logging.INFO, format="%(asctime)s %(levelname)-5s [%(threadName)s] %(name)s - %(message)s"
    )
    pool = create_pool(settings)
    registry = CollectorRegistry()
    relay = OutboxRelay(
        pool,
        LogEventPublisher(),
        OutboxMetrics(registry),
        batch_size=settings.outbox_batch_size,
        max_attempts=settings.outbox_max_attempts,
        retention=_seconds_to_timedelta(parse_duration(settings.outbox_retention)),
    )

    @asynccontextmanager
    async def lifespan(app: FastAPI) -> AsyncIterator[None]:
        pool.open(wait=True)
        tasks: list[asyncio.Task] = []
        try:
            with pool.connection() as conn:
                apply_migrations(conn, settings.migrations_dir)
                if settings.seed_demo_data:
                    seed_demo_user(conn)
            tasks = [
                asyncio.create_task(relay.run_polling(parse_duration(settings.outbox_poll_interval))),
                asyncio.create_task(relay.run_cleanup(parse_duration(settings.outbox_cleanup_interval))),
            ]
            yield
        finally:
            for task in tasks:
                task.cancel()
            for task in tasks:
                with suppress(asyncio.CancelledError):
                    await task
            pool.close()

    app = FastAPI(title="mini-doodle Time Slot API (Python)", version="1.0.0", lifespan=lifespan)
    limits = SlotLimits(max_duration_minutes=settings.slot_max_duration_minutes)
    app.state.slot_service = SlotService(PostgresUnitOfWork(pool), SystemClock(), limits)
    app.state.availability_service = AvailabilityService(PostgresUnitOfWork(pool))
    app.state.metrics_registry = registry
    app.state.outbox_relay = relay
    register_problem_handlers(app)
    app.include_router(router)
    app.include_router(meeting_router)
    app.include_router(availability_router)
    app.include_router(metrics_router)
    return app


def _seconds_to_timedelta(seconds: float):
    from datetime import timedelta

    return timedelta(seconds=seconds)
