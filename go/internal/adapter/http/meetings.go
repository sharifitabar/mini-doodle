package httpadapter

import (
	"context"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/sharifitabar/mini-doodle/go/internal/application"
	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

// MeetingUseCases is what the HTTP adapter needs from the application to handle meetings.
type MeetingUseCases interface {
	BookMeeting(ctx context.Context, caller domain.UserID, id domain.SlotID, cmd application.BookMeeting) (*domain.TimeSlot, error)
	GetMeeting(ctx context.Context, caller domain.UserID, id domain.SlotID) (*domain.TimeSlot, error)
	CancelMeeting(ctx context.Context, caller domain.UserID, id domain.SlotID) error
}

type meetingHandlers struct {
	meetings MeetingUseCases
}

func registerMeetingRoutes(mux *http.ServeMux, meetings MeetingUseCases) {
	h := meetingHandlers{meetings: meetings}
	mux.HandleFunc("POST /api/v1/slots/{slotId}/meeting", h.book)
	mux.HandleFunc("GET /api/v1/slots/{slotId}/meeting", h.get)
	mux.HandleFunc("DELETE /api/v1/slots/{slotId}/meeting", h.cancel)
}

// The request limits come from the contract. The domain enforces the same limits again after it
// trims the text.
const (
	maxTitleLength       = domain.MaxTitleLength
	maxDescriptionLength = domain.MaxDescriptionLength
	maxParticipants      = domain.MaxParticipants
	maxNameLength        = domain.MaxNameLength
	maxEmailLength       = domain.MaxEmailLength
)

type participantRequest struct {
	Name  *string `json:"name"`
	Email *string `json:"email"`
}

type bookMeetingRequest struct {
	Title        *string               `json:"title"`
	Description  *string               `json:"description"`
	Participants []*participantRequest `json:"participants"`
}

// participantResponse omits an absent name or email, as the contract says.
type participantResponse struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
}

type meetingResponse struct {
	SlotID       string                `json:"slotId"`
	Title        string                `json:"title"`
	Description  *string               `json:"description"`
	Participants []participantResponse `json:"participants"`
	StartAt      string                `json:"startAt"`
	EndAt        string                `json:"endAt"`
	CreatedAt    string                `json:"createdAt"`
	UpdatedAt    string                `json:"updatedAt"`
}

func toMeetingResponse(slot *domain.TimeSlot) (meetingResponse, error) {
	meeting, err := slot.RequireMeeting()
	if err != nil {
		return meetingResponse{}, err
	}
	var description *string
	if text := meeting.Description(); text != "" {
		description = &text
	}
	participants := make([]participantResponse, 0, len(meeting.Participants()))
	for _, p := range meeting.Participants() {
		participants = append(participants, participantResponse{Name: p.Name(), Email: p.Email()})
	}
	r := slot.TimeRange()
	return meetingResponse{
		SlotID:       slot.ID().String(),
		Title:        meeting.Title(),
		Description:  description,
		Participants: participants,
		StartAt:      formatTime(r.Start()),
		EndAt:        formatTime(r.End()),
		CreatedAt:    formatTime(meeting.CreatedAt()),
		UpdatedAt:    formatTime(meeting.UpdatedAt()),
	}, nil
}

func (h meetingHandlers) book(w http.ResponseWriter, r *http.Request) {
	caller, id, err := callerAndSlotID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var body bookMeetingRequest
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, err)
		return
	}
	cmd, err := body.toCommand()
	if err != nil {
		writeError(w, r, err)
		return
	}

	slot, err := h.meetings.BookMeeting(r.Context(), caller, id, cmd)
	if err != nil {
		writeError(w, r, err)
		return
	}
	response, err := toMeetingResponse(slot)
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Location", locationOf(r, slot.ID())+"/meeting")
	writeJSON(w, r, http.StatusCreated, response)
}

func (h meetingHandlers) get(w http.ResponseWriter, r *http.Request) {
	caller, id, err := callerAndSlotID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	slot, err := h.meetings.GetMeeting(r.Context(), caller, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	response, err := toMeetingResponse(slot)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, response)
}

func (h meetingHandlers) cancel(w http.ResponseWriter, r *http.Request) {
	caller, id, err := callerAndSlotID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if err := h.meetings.CancelMeeting(r.Context(), caller, id); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// toCommand checks the limits of the contract and builds the application command. A participant
// that the domain rejects fails here, before the use case runs.
func (b bookMeetingRequest) toCommand() (application.BookMeeting, error) {
	if b.Title == nil {
		return application.BookMeeting{}, validation("title must not be null")
	}
	if n := utf8.RuneCountInString(*b.Title); n < 1 || n > maxTitleLength {
		return application.BookMeeting{}, validation(
			fmt.Sprintf("title must be between 1 and %d characters", maxTitleLength))
	}
	description := ""
	if b.Description != nil {
		description = *b.Description
		if utf8.RuneCountInString(description) > maxDescriptionLength {
			return application.BookMeeting{}, validation(
				fmt.Sprintf("description must not exceed %d characters", maxDescriptionLength))
		}
	}
	if b.Participants == nil {
		return application.BookMeeting{}, validation("participants must not be null")
	}
	if n := len(b.Participants); n < 1 || n > maxParticipants {
		return application.BookMeeting{}, validation(
			fmt.Sprintf("participants must have between 1 and %d items", maxParticipants))
	}

	participants := make([]domain.Participant, 0, len(b.Participants))
	for _, item := range b.Participants {
		if item == nil {
			return application.BookMeeting{}, validation("participants must not contain null")
		}
		name, email := valueOrEmpty(item.Name), valueOrEmpty(item.Email)
		if utf8.RuneCountInString(name) > maxNameLength {
			return application.BookMeeting{}, validation(
				fmt.Sprintf("participant name must not exceed %d characters", maxNameLength))
		}
		if utf8.RuneCountInString(email) > maxEmailLength {
			return application.BookMeeting{}, validation(
				fmt.Sprintf("participant email must not exceed %d characters", maxEmailLength))
		}
		participant, err := domain.NewParticipant(name, email)
		if err != nil {
			return application.BookMeeting{}, err
		}
		participants = append(participants, participant)
	}
	return application.BookMeeting{Title: *b.Title, Description: description, Participants: participants}, nil
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
