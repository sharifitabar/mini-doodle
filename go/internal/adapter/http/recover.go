package httpadapter

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
)

// WritePanic answers a request whose handler panicked. It logs the panic with its stack and sends
// a 500 problem response that does not show the cause.
func WritePanic(w http.ResponseWriter, r *http.Request, recovered any) {
	slog.ErrorContext(r.Context(), "handler panicked",
		"method", r.Method, "path", r.URL.Path, "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
	writeProblem(w, r, problemKind{http.StatusInternalServerError, "internal", "Internal error"},
		"An unexpected error occurred")
}
