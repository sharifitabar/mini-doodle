"""Outbox metrics in a Prometheus registry owned by the application instance."""

from __future__ import annotations

from prometheus_client import CollectorRegistry, Counter, Gauge


class OutboxMetrics:
    def __init__(self, registry: CollectorRegistry) -> None:
        self._published = Counter(
            "minidoodle_outbox_published", "Events delivered to the publisher", registry=registry
        )
        self._failed = Counter("minidoodle_outbox_failed", "Failed delivery attempts", registry=registry)
        self._pending = Gauge(
            "minidoodle_outbox_pending",
            "Events not yet delivered, including blocked ones",
            registry=registry,
        )

    def published(self) -> None:
        self._published.inc()

    def failed(self) -> None:
        self._failed.inc()

    def set_pending(self, count: int) -> None:
        self._pending.set(count)
