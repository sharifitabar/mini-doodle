// Command minidoodle runs the mini-doodle Go service.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sharifitabar/mini-doodle/go/internal/adapter/postgres"
	"github.com/sharifitabar/mini-doodle/go/internal/app"
	"github.com/sharifitabar/mini-doodle/go/internal/config"
)

const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(); err != nil {
		slog.Error("service stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	settings, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: settings.LogLevel})))

	connString, err := settings.ConnString()
	if err != nil {
		return err
	}

	applied, err := postgres.Migrate(ctx, connString)
	if err != nil {
		return err
	}
	slog.Info("migrations applied", "count", applied)

	pool, err := postgres.NewPool(ctx, connString)
	if err != nil {
		return err
	}
	defer pool.Close()

	if settings.SeedDemoData {
		if err := postgres.SeedDemoData(ctx, pool); err != nil {
			return err
		}
		slog.Info("demo data seeded")
	}

	service := app.New(pool, settings, nil)
	if err := service.Relay.Validate(); err != nil {
		return err
	}

	// The relay delivers the saved events in the background. It stops with the service, and the
	// pool closes only after the relay has returned.
	relayCtx, stopRelay := context.WithCancel(ctx)
	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		service.Relay.Run(relayCtx)
	}()
	defer func() {
		stopRelay()
		<-relayDone
	}()

	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", settings.ServerPort),
		Handler:           service.Handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", server.Addr)
		serverErr <- server.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		slog.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
