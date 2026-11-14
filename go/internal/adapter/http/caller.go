package httpadapter

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

const callerHeader = "X-User-Id"

// callerFrom reads the caller from the X-User-Id header (demo authentication).
func callerFrom(r *http.Request) (domain.UserID, error) {
	raw := r.Header.Get(callerHeader)
	if raw == "" {
		return domain.UserID{}, validation("Missing required header: " + callerHeader)
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return domain.UserID{}, domain.NewError(domain.KindInvalidCaller, callerHeader+" must be a UUID")
	}
	return domain.UserID(id), nil
}
