package domain

import (
	"time"

	"github.com/google/uuid"
)

// The schema version and the aggregate type of every calendar event. The JSON schema of
// specification 008 fixes both values.
const (
	EventSchemaVersion = 1
	AggregateTypeSlot  = "slot"
)

// EventType names one kind of calendar event.
type EventType string

// The five event types. Each one records one successful change of the calendar data.
const (
	EventSlotCreated      EventType = "slot.created"
	EventSlotUpdated      EventType = "slot.updated"
	EventSlotDeleted      EventType = "slot.deleted"
	EventMeetingBooked    EventType = "meeting.booked"
	EventMeetingCancelled EventType = "meeting.cancelled"
)

// CalendarEvent is the record of one change. The time slot is the aggregate of all five types.
// The payload holds the changed facts. It never holds the name or the email of a participant.
type CalendarEvent interface {
	EventID() uuid.UUID
	Type() EventType
	CalendarID() CalendarID
	AggregateID() SlotID
	OccurredAt() time.Time
	// Payload returns a value that serializes to the JSON document of the changed facts.
	Payload() any
}

type eventEnvelope struct {
	eventID     uuid.UUID
	calendarID  CalendarID
	aggregateID SlotID
	occurredAt  time.Time
}

func newEnvelope(calendarID CalendarID, aggregateID SlotID, at time.Time) eventEnvelope {
	return eventEnvelope{eventID: uuid.New(), calendarID: calendarID, aggregateID: aggregateID, occurredAt: at}
}

func (e eventEnvelope) EventID() uuid.UUID     { return e.eventID }
func (e eventEnvelope) CalendarID() CalendarID { return e.calendarID }
func (e eventEnvelope) AggregateID() SlotID    { return e.aggregateID }
func (e eventEnvelope) OccurredAt() time.Time  { return e.occurredAt }

func formatInstant(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// slotFacts are the facts of a slot in the payload of three event types.
type slotFacts struct {
	StartAt         string `json:"start_at"`
	DurationMinutes int    `json:"duration_minutes"`
	Status          string `json:"status"`
}

func factsOf(s *TimeSlot) slotFacts {
	return slotFacts{
		StartAt:         formatInstant(s.timeRange.start),
		DurationMinutes: s.timeRange.durationMinutes,
		Status:          string(s.status),
	}
}

// SlotCreated records the creation of a slot.
type SlotCreated struct {
	eventEnvelope
	facts slotFacts
}

// Type returns the event type.
func (SlotCreated) Type() EventType { return EventSlotCreated }

// Payload returns the start, the duration, and the status of the new slot.
func (e SlotCreated) Payload() any { return e.facts }

// SlotUpdated records one update of a slot. One event covers all fields that the update changed.
type SlotUpdated struct {
	eventEnvelope
	facts   slotFacts
	changed []string
}

// Type returns the event type.
func (SlotUpdated) Type() EventType { return EventSlotUpdated }

// Changed returns the names of the changed fields, in the order of the change.
func (e SlotUpdated) Changed() []string { return append([]string(nil), e.changed...) }

type slotUpdatedPayload struct {
	slotFacts
	Changed []string `json:"changed"`
}

// Payload returns the new values and the names of the changed fields.
func (e SlotUpdated) Payload() any {
	return slotUpdatedPayload{slotFacts: e.facts, Changed: e.Changed()}
}

// SlotDeleted records the deletion of a slot.
type SlotDeleted struct {
	eventEnvelope
	facts slotFacts
}

// Type returns the event type.
func (SlotDeleted) Type() EventType { return EventSlotDeleted }

// Payload returns the last values of the deleted slot.
func (e SlotDeleted) Payload() any { return e.facts }

// MeetingBooked records the booking of a meeting. It holds the number of participants, not their
// names or emails.
type MeetingBooked struct {
	eventEnvelope
	meetingID        MeetingID
	title            string
	participantCount int
}

// Type returns the event type.
func (MeetingBooked) Type() EventType { return EventMeetingBooked }

type meetingBookedPayload struct {
	MeetingID        string `json:"meeting_id"`
	Title            string `json:"title"`
	ParticipantCount int    `json:"participant_count"`
}

// Payload returns the meeting identifier, the title, and the number of participants.
func (e MeetingBooked) Payload() any {
	return meetingBookedPayload{
		MeetingID: e.meetingID.String(), Title: e.title, ParticipantCount: e.participantCount,
	}
}

// MeetingCancelled records the cancellation of a meeting.
type MeetingCancelled struct {
	eventEnvelope
	meetingID MeetingID
}

// Type returns the event type.
func (MeetingCancelled) Type() EventType { return EventMeetingCancelled }

type meetingCancelledPayload struct {
	MeetingID string `json:"meeting_id"`
}

// Payload returns the identifier of the cancelled meeting.
func (e MeetingCancelled) Payload() any {
	return meetingCancelledPayload{MeetingID: e.meetingID.String()}
}
