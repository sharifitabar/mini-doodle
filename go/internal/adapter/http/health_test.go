package httpadapter_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	httpadapter "github.com/sharifitabar/mini-doodle/go/internal/adapter/http"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestHealthReturnsUpWhenDatabaseAnswers(t *testing.T) {
	rec := get(t, httpadapter.NewHandler(fakePinger{}, httpadapter.Services{}), "/actuator/health")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"status":"UP"}` {
		t.Errorf("body = %s", got)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestHealthReturns503WhenDatabaseFails(t *testing.T) {
	rec := get(t, httpadapter.NewHandler(fakePinger{err: errors.New("down")}, httpadapter.Services{}), "/actuator/health")

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"status":"DOWN"}` {
		t.Errorf("body = %s", got)
	}
}

func TestHealthRejectsOtherMethods(t *testing.T) {
	rec := httptest.NewRecorder()
	httpadapter.NewHandler(fakePinger{}, httpadapter.Services{}).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/actuator/health", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}
