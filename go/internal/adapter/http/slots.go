package httpadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

const (
	maxBodyBytes = 1 << 20

	// The request limits come from the contract. The domain also enforces the configured maximum.
	minRequestDurationMinutes = 1
	maxRequestDurationMinutes = 1440

	defaultLimit = 50
	maxLimit     = 100
)

// SlotUseCases is what the HTTP adapter needs from the application.
type SlotUseCases interface {
	CreateSlot(ctx context.Context, caller domain.UserID, start time.Time, durationMinutes int) (*domain.TimeSlot, error)
	GetSlot(ctx context.Context, caller domain.UserID, id domain.SlotID) (*domain.TimeSlot, error)
	ListSlots(ctx context.Context, caller domain.UserID, q application.ListQuery) (application.SlotPage, error)
	UpdateSlot(ctx context.Context, caller domain.UserID, id domain.SlotID, change application.SlotUpdate) (*domain.TimeSlot, error)
	DeleteSlot(ctx context.Context, caller domain.UserID, id domain.SlotID) error
}

type slotHandlers struct {
	slots SlotUseCases
}

func registerSlotRoutes(mux *http.ServeMux, slots SlotUseCases) {
	h := slotHandlers{slots: slots}
	mux.HandleFunc("POST /api/v1/slots", h.create)
	mux.HandleFunc("GET /api/v1/slots", h.list)
	mux.HandleFunc("GET /api/v1/slots/{slotId}", h.get)
	mux.HandleFunc("PATCH /api/v1/slots/{slotId}", h.update)
	mux.HandleFunc("DELETE /api/v1/slots/{slotId}", h.delete)
}

// Response bodies. The field names follow the JSON contract.

type slotResponse struct {
	ID              string `json:"id"`
	StartAt         string `json:"startAt"`
	EndAt           string `json:"endAt"`
	DurationMinutes int    `json:"durationMinutes"`
	Status          string `json:"status"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
}

type slotPageResponse struct {
	Items  []slotResponse `json:"items"`
	Limit  int            `json:"limit"`
	Offset int            `json:"offset"`
	Total  int            `json:"total"`
}

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func toSlotResponse(s *domain.TimeSlot) slotResponse {
	r := s.TimeRange()
	return slotResponse{
		ID:              s.ID().String(),
		StartAt:         formatTime(r.Start()),
		EndAt:           formatTime(r.End()),
		DurationMinutes: r.DurationMinutes(),
		Status:          string(s.Status()),
		CreatedAt:       formatTime(s.CreatedAt()),
		UpdatedAt:       formatTime(s.UpdatedAt()),
	}
}

func (h slotHandlers) create(w http.ResponseWriter, r *http.Request) {
	caller, err := callerFrom(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var body struct {
		StartAt         *time.Time `json:"startAt"`
		DurationMinutes *int       `json:"durationMinutes"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, err)
		return
	}
	if body.StartAt == nil {
		writeError(w, r, validation("startAt must not be null"))
		return
	}
	if body.DurationMinutes == nil {
		writeError(w, r, validation("durationMinutes must not be null"))
		return
	}
	if err := checkDuration(*body.DurationMinutes); err != nil {
		writeError(w, r, err)
		return
	}

	slot, err := h.slots.CreateSlot(r.Context(), caller, *body.StartAt, *body.DurationMinutes)
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Location", locationOf(r, slot.ID()))
	writeJSON(w, r, http.StatusCreated, toSlotResponse(slot))
}

func (h slotHandlers) list(w http.ResponseWriter, r *http.Request) {
	caller, err := callerFrom(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	query, err := parseListQuery(r.URL.Query())
	if err != nil {
		writeError(w, r, err)
		return
	}

	page, err := h.slots.ListSlots(r.Context(), caller, query)
	if err != nil {
		writeError(w, r, err)
		return
	}
	items := make([]slotResponse, 0, len(page.Items))
	for _, slot := range page.Items {
		items = append(items, toSlotResponse(slot))
	}
	writeJSON(w, r, http.StatusOK, slotPageResponse{
		Items: items, Limit: query.Limit, Offset: query.Offset, Total: page.Total,
	})
}

func (h slotHandlers) get(w http.ResponseWriter, r *http.Request) {
	caller, id, err := callerAndSlotID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	slot, err := h.slots.GetSlot(r.Context(), caller, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, toSlotResponse(slot))
}

func (h slotHandlers) update(w http.ResponseWriter, r *http.Request) {
	caller, id, err := callerAndSlotID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var body struct {
		StartAt         *time.Time `json:"startAt"`
		DurationMinutes *int       `json:"durationMinutes"`
		Status          *string    `json:"status"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, err)
		return
	}

	change := application.SlotUpdate{Start: body.StartAt, DurationMinutes: body.DurationMinutes}
	if body.DurationMinutes != nil {
		if err := checkDuration(*body.DurationMinutes); err != nil {
			writeError(w, r, err)
			return
		}
	}
	if body.Status != nil {
		status, ok := domain.ParseSlotStatus(*body.Status)
		if !ok {
			writeError(w, r, validation("status must be FREE or BUSY"))
			return
		}
		change.Status = &status
	}
	if change.Start == nil && change.DurationMinutes == nil && change.Status == nil {
		writeError(w, r, domain.NewError(domain.KindInvalidSlot,
			"At least one of status, startAt or durationMinutes must be provided"))
		return
	}

	slot, err := h.slots.UpdateSlot(r.Context(), caller, id, change)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, toSlotResponse(slot))
}

func (h slotHandlers) delete(w http.ResponseWriter, r *http.Request) {
	caller, id, err := callerAndSlotID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if err := h.slots.DeleteSlot(r.Context(), caller, id); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func callerAndSlotID(r *http.Request) (domain.UserID, domain.SlotID, error) {
	caller, err := callerFrom(r)
	if err != nil {
		return domain.UserID{}, domain.SlotID{}, err
	}
	id, err := uuid.Parse(r.PathValue("slotId"))
	if err != nil {
		return domain.UserID{}, domain.SlotID{}, validation("Invalid value for 'slotId'")
	}
	return caller, domain.SlotID(id), nil
}

func checkDuration(minutes int) error {
	if minutes < minRequestDurationMinutes || minutes > maxRequestDurationMinutes {
		return validation(fmt.Sprintf("durationMinutes must be between %d and %d",
			minRequestDurationMinutes, maxRequestDurationMinutes))
	}
	return nil
}

func parseListQuery(values url.Values) (application.ListQuery, error) {
	q := application.ListQuery{Limit: defaultLimit}
	var err error

	if q.From, err = optionalTime(values, "from"); err != nil {
		return q, err
	}
	if q.To, err = optionalTime(values, "to"); err != nil {
		return q, err
	}
	if raw := values.Get("status"); raw != "" {
		status, ok := domain.ParseSlotStatus(raw)
		if !ok {
			return q, validation("Invalid value for 'status'")
		}
		q.Status = &status
	}
	if q.Limit, err = intParam(values, "limit", defaultLimit, 1, maxLimit); err != nil {
		return q, err
	}
	if q.Offset, err = intParam(values, "offset", 0, 0, int(^uint32(0)>>1)); err != nil {
		return q, err
	}
	return q, nil
}

func optionalTime(values url.Values, name string) (*time.Time, error) {
	raw := values.Get(name)
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, validation(fmt.Sprintf("Invalid value for '%s'", name))
	}
	return &t, nil
}

func intParam(values url.Values, name string, fallback, minimum, maximum int) (int, error) {
	raw := values.Get(name)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, validation(fmt.Sprintf("Invalid value for '%s'", name))
	}
	if n < minimum || n > maximum {
		return 0, validation(fmt.Sprintf("%s must be between %d and %d", name, minimum, maximum))
	}
	return n, nil
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return validation("Malformed or unreadable request body")
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return validation("Malformed or unreadable request body")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	encoded, err := json.Marshal(body)
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(encoded)
}

func locationOf(r *http.Request, id domain.SlotID) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/api/v1/slots/%s", scheme, r.Host, id)
}
