// Package httpadapter is the inbound HTTP adapter. It maps requests to the application and back.
package httpadapter

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

const healthTimeout = 2 * time.Second

// Pinger reports whether the database is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// NewHandler returns the HTTP handler for the service routes.
func NewHandler(db Pinger, slots SlotUseCases, meetings MeetingUseCases) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /actuator/health", healthHandler(db))
	registerSlotRoutes(mux, slots)
	registerMeetingRoutes(mux, meetings)
	return mux
}

func healthHandler(db Pinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), healthTimeout)
		defer cancel()

		status, code := "UP", http.StatusOK
		if err := db.Ping(ctx); err != nil {
			status, code = "DOWN", http.StatusServiceUnavailable
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": status})
	}
}
