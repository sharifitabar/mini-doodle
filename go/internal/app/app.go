// Package app wires the adapters and the application together. Both the service binary and the
// integration tests use it, so the tests run the same wiring as production.
package app

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sharifitabar/mini-doodle/go/internal/adapter/clock"
	httpadapter "github.com/sharifitabar/mini-doodle/go/internal/adapter/http"
	"github.com/sharifitabar/mini-doodle/go/internal/adapter/observability"
	"github.com/sharifitabar/mini-doodle/go/internal/adapter/outbox"
	"github.com/sharifitabar/mini-doodle/go/internal/adapter/postgres"
	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/config"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// App holds the parts of the running service.
type App struct {
	// Handler serves the HTTP routes. It records every request and serves /actuator/prometheus.
	Handler http.Handler
	// Relay delivers the saved events in a background action. The caller starts it with Run.
	// A test can instead call PollOnce and CleanupOnce.
	Relay *outbox.Relay
}

// New wires the service for a connection pool. The publisher is the delivery target of the
// events. A nil publisher selects the log publisher.
func New(pool *pgxpool.Pool, settings config.Settings, publisher application.EventPublisher) *App {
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

	if publisher == nil {
		publisher = outbox.NewLogPublisher(nil)
	}
	relay := outbox.NewRelay(pool, publisher, metrics, outbox.Config{
		PollInterval:    settings.OutboxPollInterval,
		CleanupInterval: settings.OutboxCleanupInterval,
		BatchSize:       settings.OutboxBatchSize,
		MaxAttempts:     settings.OutboxMaxAttempts,
		Retention:       settings.OutboxRetention,
	}, nil)

	return &App{Handler: metrics.Middleware(routes, httpadapter.WritePanic), Relay: relay}
}
