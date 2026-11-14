// Package app wires the adapters and the application together. Both the service binary and the
// integration tests use it, so the tests run the same wiring as production.
package app

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sharifitabar/mini-doodle/go/internal/adapter/clock"
	httpadapter "github.com/sharifitabar/mini-doodle/go/internal/adapter/http"
	"github.com/sharifitabar/mini-doodle/go/internal/adapter/observability"
	"github.com/sharifitabar/mini-doodle/go/internal/adapter/postgres"
	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/config"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// NewHandler returns the HTTP handler of the service for a connection pool. The handler records
// every request and serves the metrics at /actuator/prometheus.
func NewHandler(pool *pgxpool.Pool, settings config.Settings) http.Handler {
	metrics := observability.New()
	uow := postgres.NewUnitOfWork(pool)
	slots := application.NewSlotService(
		uow,
		clock.System{},
		domain.SlotLimits{MaxDurationMinutes: settings.SlotMaxDurationMinutes},
		metrics,
	)
	routes := httpadapter.NewHandler(pool, httpadapter.Services{
		Slots:        slots,
		Meetings:     slots,
		Availability: application.NewAvailabilityService(uow, metrics),
		Prometheus:   metrics.Handler(),
	})
	return metrics.Middleware(routes, httpadapter.WritePanic)
}
