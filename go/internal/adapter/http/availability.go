package httpadapter

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// AvailabilityUseCases is what the HTTP adapter needs from the application to answer the
// availability query.
type AvailabilityUseCases interface {
	GetAvailability(ctx context.Context, caller domain.UserID, start, end time.Time) (domain.TimeFrame, []domain.Interval, error)
}

func registerAvailabilityRoutes(mux *http.ServeMux, availability AvailabilityUseCases) {
	mux.HandleFunc("GET /api/v1/availability", availabilityHandler(availability))
}

type intervalResponse struct {
	StartAt string `json:"startAt"`
	EndAt   string `json:"endAt"`
	Kind    string `json:"kind"`
}

type availabilityResponse struct {
	From      string             `json:"from"`
	To        string             `json:"to"`
	Intervals []intervalResponse `json:"intervals"`
}

func availabilityHandler(availability AvailabilityUseCases) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, err := callerFrom(r)
		if err != nil {
			writeError(w, r, err)
			return
		}
		values := r.URL.Query()
		from, err := requiredTime(values, "from")
		if err != nil {
			writeError(w, r, err)
			return
		}
		to, err := requiredTime(values, "to")
		if err != nil {
			writeError(w, r, err)
			return
		}

		frame, intervals, err := availability.GetAvailability(r.Context(), caller, from, to)
		if err != nil {
			writeError(w, r, err)
			return
		}
		body := availabilityResponse{
			From: formatTime(frame.Start()), To: formatTime(frame.End()),
			Intervals: make([]intervalResponse, 0, len(intervals)),
		}
		for _, interval := range intervals {
			body.Intervals = append(body.Intervals, intervalResponse{
				StartAt: formatTime(interval.Start), EndAt: formatTime(interval.End), Kind: string(interval.Kind),
			})
		}
		writeJSON(w, r, http.StatusOK, body)
	}
}

func requiredTime(values url.Values, name string) (time.Time, error) {
	raw := values.Get(name)
	if raw == "" {
		return time.Time{}, validation("Missing required parameter: " + name)
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, validation(fmt.Sprintf("Invalid value for '%s'", name))
	}
	return t, nil
}
