package integration_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// meetingContractFile is the OpenAPI contract of specification 002, relative to this package.
const meetingContractFile = "../../../specs/002-meeting-scheduling/contracts/openapi.yaml"

func TestMeetingResponsesMatchTheContract(t *testing.T) {
	doc := loadContractFile(t, meetingContractFile)
	user := newUser(t)
	ghost := uuid.New()
	const template = "/api/v1/slots/{slotId}/meeting"

	slot := createSlot(t, user, 0, 30)
	path := meetingPath(slot)
	unknown := "/api/v1/slots/" + uuid.NewString() + "/meeting"

	// POST
	booked := call(t, http.MethodPost, path, &user, validMeeting)
	matchContract(t, doc, template, http.MethodPost, booked, http.StatusCreated, "Meeting")
	if booked.header.Get("Location") == "" {
		t.Error("the 201 response needs a Location header")
	}
	matchContract(t, doc, template, http.MethodPost, call(t, http.MethodPost, path, &user, `{"title":"T"}`),
		http.StatusBadRequest, "Problem")
	matchContract(t, doc, template, http.MethodPost, call(t, http.MethodPost, path, &ghost, validMeeting),
		http.StatusForbidden, "Problem")
	matchContract(t, doc, template, http.MethodPost, call(t, http.MethodPost, unknown, &user, validMeeting),
		http.StatusNotFound, "Problem")
	matchContract(t, doc, template, http.MethodPost, call(t, http.MethodPost, path, &user, validMeeting),
		http.StatusConflict, "Problem")

	// GET
	matchContract(t, doc, template, http.MethodGet, call(t, http.MethodGet, path, &user, nil), http.StatusOK, "Meeting")
	matchContract(t, doc, template, http.MethodGet, call(t, http.MethodGet, path, &ghost, nil), http.StatusForbidden, "Problem")
	matchContract(t, doc, template, http.MethodGet, call(t, http.MethodGet, unknown, &user, nil), http.StatusNotFound, "Problem")

	// DELETE
	matchContract(t, doc, template, http.MethodDelete, call(t, http.MethodDelete, path, &ghost, nil), http.StatusForbidden, "Problem")
	matchContract(t, doc, template, http.MethodDelete, call(t, http.MethodDelete, path, &user, nil), http.StatusNoContent, "")
	matchContract(t, doc, template, http.MethodDelete, call(t, http.MethodDelete, path, &user, nil), http.StatusNotFound, "Problem")
	matchContract(t, doc, template, http.MethodGet, call(t, http.MethodGet, path, &user, nil), http.StatusNotFound, "Problem")
}
