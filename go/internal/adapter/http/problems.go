package httpadapter

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

const (
	problemBase      = "https://minidoodle.example/problems/"
	problemMediaType = "application/problem+json"

	// retryAfterSeconds is the delay in seconds before a client sends a contended write again.
	// The Java service sends the same value.
	retryAfterSeconds = "1"
)

// problem is an RFC 7807 problem detail. The fields match the Java service.
type problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail"`
	Instance string `json:"instance"`
}

// validationError is a request that the contract rejects before the domain sees it.
type validationError struct{ detail string }

func (e *validationError) Error() string { return e.detail }

func validation(detail string) error { return &validationError{detail: detail} }

type problemKind struct {
	status int
	slug   string
	title  string
}

var domainProblems = map[domain.Kind]problemKind{
	domain.KindInvalidSlot:      {http.StatusBadRequest, "invalid-slot", "Invalid slot"},
	domain.KindInvalidTimeFrame: {http.StatusBadRequest, "invalid-time-frame", "Invalid time frame"},
	domain.KindInvalidCaller:    {http.StatusBadRequest, "invalid-caller", "Invalid caller identity"},
	domain.KindForbidden:        {http.StatusForbidden, "forbidden", "Forbidden"},
	domain.KindSlotNotFound:     {http.StatusNotFound, "slot-not-found", "Slot not found"},
	domain.KindSlotOverlap:      {http.StatusConflict, "slot-overlap", "Slot overlaps an existing slot"},
	domain.KindSlotContention: {
		http.StatusServiceUnavailable, "slot-contention", "Slot write conflicts with a concurrent write",
	},
	domain.KindInvalidMeeting:  {http.StatusBadRequest, "invalid-meeting", "Invalid meeting"},
	domain.KindMeetingConflict: {http.StatusConflict, "meeting-conflict", "Meeting conflict"},
	domain.KindMeetingNotFound: {http.StatusNotFound, "meeting-not-found", "Meeting not found"},
}

// writeError answers a failed request with a problem response.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	if kind, ok := domain.KindOf(err); ok {
		if p, known := domainProblems[kind]; known {
			if kind == domain.KindSlotContention {
				// The request was valid, so the client can repeat it after the delay.
				w.Header().Set("Retry-After", retryAfterSeconds)
			}
			writeProblem(w, r, p, err.Error())
			return
		}
	}

	var invalid *validationError
	if errors.As(err, &invalid) {
		writeProblem(w, r, problemKind{http.StatusBadRequest, "validation", "Validation failed"}, invalid.detail)
		return
	}

	slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeProblem(w, r, problemKind{http.StatusInternalServerError, "internal", "Internal error"},
		"An unexpected error occurred")
}

func writeProblem(w http.ResponseWriter, r *http.Request, kind problemKind, detail string) {
	body, err := json.Marshal(problem{
		Type: problemBase + kind.slug, Title: kind.title, Status: kind.status,
		Detail: detail, Instance: r.URL.Path,
	})
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", problemMediaType)
	w.WriteHeader(kind.status)
	_, _ = w.Write(body)
}
