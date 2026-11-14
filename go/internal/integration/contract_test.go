package integration_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
)

// contractFile is the OpenAPI contract of specification 001, relative to this package.
const contractFile = "../../../specs/001-time-slot-management/contracts/openapi.yaml"

func loadContract(t *testing.T) *openapi3.T {
	t.Helper()
	return loadContractFile(t, contractFile)
}

func loadContractFile(t *testing.T, file string) *openapi3.T {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromFile(file)
	if err != nil {
		t.Fatalf("load %s: %v", file, err)
	}
	return doc
}

// matchContract checks that the response status is documented for the operation, that the body
// matches the documented schema, and that the media type is right.
func matchContract(t *testing.T, doc *openapi3.T, pathTemplate, method string, r reply, wantStatus int, schema string) {
	t.Helper()
	if r.status != wantStatus {
		t.Fatalf("%s %s: status = %d, want %d (body %s)", method, pathTemplate, r.status, wantStatus, r.body)
	}

	item := doc.Paths.Find(pathTemplate)
	if item == nil {
		t.Fatalf("the contract has no path %s", pathTemplate)
	}
	operation := item.GetOperation(method)
	if operation == nil {
		t.Fatalf("the contract has no %s operation on %s", method, pathTemplate)
	}
	if operation.Responses.Status(wantStatus) == nil {
		t.Errorf("%s %s: the contract does not document status %d", method, pathTemplate, wantStatus)
	}

	if schema == "" {
		if len(r.body) != 0 {
			t.Errorf("%s %s: want an empty body, got %s", method, pathTemplate, r.body)
		}
		return
	}

	wantType := "application/json"
	if schema == "Problem" {
		wantType = "application/problem+json"
	}
	if got := r.header.Get("Content-Type"); got != wantType {
		t.Errorf("%s %s: Content-Type = %q, want %q", method, pathTemplate, got, wantType)
	}
	var decoded any
	if err := json.Unmarshal(r.body, &decoded); err != nil {
		t.Fatalf("%s %s: body is not JSON: %v", method, pathTemplate, err)
	}
	ref := doc.Components.Schemas[schema]
	if ref == nil {
		t.Fatalf("the contract has no schema %s", schema)
	}
	if err := ref.Value.VisitJSON(decoded); err != nil {
		t.Errorf("%s %s: body does not match schema %s: %v\n%s", method, pathTemplate, schema, err, r.body)
	}
}

func TestResponsesMatchTheContract(t *testing.T) {
	doc := loadContract(t)
	user := newUser(t)
	ghost := uuid.New()

	const (
		slots = "/api/v1/slots"
		slot  = "/api/v1/slots/{slotId}"
	)
	first := createSlot(t, user, 0, 60)
	id := first["id"].(string)
	createSlot(t, user, 120, 30)
	path := slots + "/" + id

	valid := map[string]any{"startAt": at(300), "durationMinutes": 30}

	// POST /api/v1/slots
	created := call(t, http.MethodPost, slots, &user, valid)
	matchContract(t, doc, slots, http.MethodPost, created, http.StatusCreated, "Slot")
	if created.header.Get("Location") == "" {
		t.Error("the 201 response needs a Location header")
	}
	matchContract(t, doc, slots, http.MethodPost, call(t, http.MethodPost, slots, &user, `{"durationMinutes":30}`),
		http.StatusBadRequest, "Problem")
	matchContract(t, doc, slots, http.MethodPost, call(t, http.MethodPost, slots, &ghost, valid),
		http.StatusForbidden, "Problem")
	matchContract(t, doc, slots, http.MethodPost,
		call(t, http.MethodPost, slots, &user, map[string]any{"startAt": at(0), "durationMinutes": 30}),
		http.StatusConflict, "Problem")

	// GET /api/v1/slots
	matchContract(t, doc, slots, http.MethodGet, call(t, http.MethodGet, slots, &user, nil), http.StatusOK, "SlotPage")
	matchContract(t, doc, slots, http.MethodGet, call(t, http.MethodGet, slots+"?limit=0", &user, nil),
		http.StatusBadRequest, "Problem")
	matchContract(t, doc, slots, http.MethodGet, call(t, http.MethodGet, slots, &ghost, nil),
		http.StatusForbidden, "Problem")

	// GET /api/v1/slots/{slotId}
	matchContract(t, doc, slot, http.MethodGet, call(t, http.MethodGet, path, &user, nil), http.StatusOK, "Slot")
	matchContract(t, doc, slot, http.MethodGet, call(t, http.MethodGet, path, &ghost, nil), http.StatusForbidden, "Problem")
	matchContract(t, doc, slot, http.MethodGet, call(t, http.MethodGet, slots+"/"+uuid.NewString(), &user, nil),
		http.StatusNotFound, "Problem")

	// PATCH /api/v1/slots/{slotId}
	matchContract(t, doc, slot, http.MethodPatch,
		call(t, http.MethodPatch, path, &user, map[string]any{"status": "BUSY"}), http.StatusOK, "Slot")
	matchContract(t, doc, slot, http.MethodPatch, call(t, http.MethodPatch, path, &user, `{}`),
		http.StatusBadRequest, "Problem")
	matchContract(t, doc, slot, http.MethodPatch,
		call(t, http.MethodPatch, path, &ghost, map[string]any{"status": "BUSY"}), http.StatusForbidden, "Problem")
	matchContract(t, doc, slot, http.MethodPatch,
		call(t, http.MethodPatch, slots+"/"+uuid.NewString(), &user, map[string]any{"status": "BUSY"}),
		http.StatusNotFound, "Problem")
	matchContract(t, doc, slot, http.MethodPatch,
		call(t, http.MethodPatch, path, &user, map[string]any{"durationMinutes": 180}),
		http.StatusConflict, "Problem")

	// DELETE /api/v1/slots/{slotId}
	matchContract(t, doc, slot, http.MethodDelete, call(t, http.MethodDelete, path, &ghost, nil),
		http.StatusForbidden, "Problem")
	matchContract(t, doc, slot, http.MethodDelete, call(t, http.MethodDelete, slots+"/"+uuid.NewString(), &user, nil),
		http.StatusNotFound, "Problem")
	matchContract(t, doc, slot, http.MethodDelete, call(t, http.MethodDelete, path, &user, nil),
		http.StatusNoContent, "")
}
