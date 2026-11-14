package observability

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Labels for a request that no route handles. Spring answers an unknown path with "/**" and a
// request with an unsupported method with "UNKNOWN".
const (
	uriNotFound = "/**"
	uriUnknown  = "UNKNOWN"
)

// Recoverer writes the answer for a handler that panicked.
type Recoverer func(w http.ResponseWriter, r *http.Request, recovered any)

// Middleware records each request in http_server_requests_seconds. It also stops a panic of a
// handler: the recoverer writes a 500 answer, and the request counts with exception "panic".
func (m *Metrics) Middleware(next http.Handler, recoverer Recoverer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		exception := "none"

		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					exception = "panic"
					if !rec.wroteHeader {
						recoverer(rec, r, recovered)
					}
					rec.status = http.StatusInternalServerError
				}
			}()
			next.ServeHTTP(rec, r)
		}()

		m.observeHTTP(r.Method, routeOf(r, rec.status), rec.status, exception, time.Since(start))
	})
}

// statusRecorder keeps the status code of the answer.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(status int) {
	if !s.wroteHeader {
		s.status = status
		s.wroteHeader = true
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(body []byte) (int, error) {
	s.wroteHeader = true
	return s.ResponseWriter.Write(body)
}

// Unwrap lets http.ResponseController reach the original writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// routeOf returns the route template of the request, such as "/api/v1/slots/{slotId}". The label
// never holds a slot id, so the number of series stays small.
func routeOf(r *http.Request, status int) string {
	// ServeMux sets r.Pattern to "GET /api/v1/slots/{slotId}" when a route matches.
	if _, route, found := strings.Cut(r.Pattern, " "); found {
		return route
	}
	if r.Pattern != "" {
		return r.Pattern
	}
	if status == http.StatusNotFound {
		return uriNotFound
	}
	return uriUnknown
}

func outcomeOf(status int) string {
	switch {
	case status >= 500:
		return "SERVER_ERROR"
	case status >= 400:
		return "CLIENT_ERROR"
	case status >= 300:
		return "REDIRECTION"
	case status >= 200:
		return "SUCCESS"
	default:
		return "INFORMATIONAL"
	}
}

func statusText(status int) string { return strconv.Itoa(status) }
