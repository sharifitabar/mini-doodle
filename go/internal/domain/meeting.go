package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// The limits of a meeting. The database constraints in V2 enforce the same limits.
const (
	MaxTitleLength       = 200
	MaxDescriptionLength = 2000
	MaxParticipants      = 100
	MaxNameLength        = 100
	MaxEmailLength       = 254
)

var emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// Participant has a name and/or an email, and at least one is not blank.
// A participant need not be a user of the service. An empty string means "absent".
type Participant struct {
	name  string
	email string
}

// NewParticipant checks and normalizes a participant. It trims both values.
func NewParticipant(name, email string) (Participant, error) {
	name, email = strings.TrimSpace(name), strings.TrimSpace(email)
	if name == "" && email == "" {
		return Participant{}, NewError(KindInvalidMeeting, "A participant must have a name or an email")
	}
	if utf8.RuneCountInString(name) > MaxNameLength {
		return Participant{}, NewError(KindInvalidMeeting,
			fmt.Sprintf("Participant name must not exceed %d characters", MaxNameLength))
	}
	if email != "" {
		if utf8.RuneCountInString(email) > MaxEmailLength {
			return Participant{}, NewError(KindInvalidMeeting,
				fmt.Sprintf("Participant email must not exceed %d characters", MaxEmailLength))
		}
		if !emailPattern.MatchString(email) {
			return Participant{}, NewError(KindInvalidMeeting, "Participant email must be a valid email address")
		}
	}
	return Participant{name: name, email: email}, nil
}

// RestoreParticipant rebuilds a participant from stored data. It does not validate the data.
func RestoreParticipant(name, email string) Participant {
	return Participant{name: name, email: email}
}

// Name returns the name, or an empty string when absent.
func (p Participant) Name() string { return p.name }

// Email returns the email, or an empty string when absent.
func (p Participant) Email() string { return p.email }

// Meeting is a booking on one time slot. It belongs to the TimeSlot aggregate.
type Meeting struct {
	id           MeetingID
	slotID       SlotID
	title        string
	description  string
	participants []Participant
	createdAt    time.Time
	updatedAt    time.Time
}

// NewMeeting checks the title, the description, and the participants, and creates the meeting.
// An empty description means "absent".
func NewMeeting(
	slotID SlotID, title, description string, participants []Participant, now time.Time,
) (*Meeting, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, NewError(KindInvalidMeeting, "Meeting title must not be blank")
	}
	if utf8.RuneCountInString(title) > MaxTitleLength {
		return nil, NewError(KindInvalidMeeting,
			fmt.Sprintf("Meeting title must not exceed %d characters", MaxTitleLength))
	}
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > MaxDescriptionLength {
		return nil, NewError(KindInvalidMeeting,
			fmt.Sprintf("Meeting description must not exceed %d characters", MaxDescriptionLength))
	}
	if len(participants) == 0 {
		return nil, NewError(KindInvalidMeeting, "A meeting must have at least one participant")
	}
	if len(participants) > MaxParticipants {
		return nil, NewError(KindInvalidMeeting,
			fmt.Sprintf("A meeting must not have more than %d participants", MaxParticipants))
	}
	return &Meeting{
		id:           NewMeetingID(),
		slotID:       slotID,
		title:        title,
		description:  description,
		participants: append([]Participant(nil), participants...),
		createdAt:    now,
		updatedAt:    now,
	}, nil
}

// RestoreMeeting rebuilds a meeting from stored data. It does not validate the data.
func RestoreMeeting(
	id MeetingID, slotID SlotID, title, description string, participants []Participant, createdAt, updatedAt time.Time,
) *Meeting {
	return &Meeting{
		id: id, slotID: slotID, title: title, description: description,
		participants: participants, createdAt: createdAt, updatedAt: updatedAt,
	}
}

// ID returns the meeting identifier.
func (m *Meeting) ID() MeetingID { return m.id }

// SlotID returns the slot that holds the meeting.
func (m *Meeting) SlotID() SlotID { return m.slotID }

// Title returns the title.
func (m *Meeting) Title() string { return m.title }

// Description returns the description, or an empty string when absent.
func (m *Meeting) Description() string { return m.description }

// Participants returns a copy of the participants, in the order that the caller gave them.
func (m *Meeting) Participants() []Participant { return append([]Participant(nil), m.participants...) }

// CreatedAt returns the creation instant.
func (m *Meeting) CreatedAt() time.Time { return m.createdAt }

// UpdatedAt returns the instant of the last change.
func (m *Meeting) UpdatedAt() time.Time { return m.updatedAt }
