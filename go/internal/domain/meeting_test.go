package domain_test

import (
	"strings"
	"testing"

	"github.com/sharifitabar/mini-doodle/go/internal/domain"
)

func participant(t *testing.T, name, email string) domain.Participant {
	t.Helper()
	p, err := domain.NewParticipant(name, email)
	if err != nil {
		t.Fatalf("NewParticipant(%q, %q): %v", name, email, err)
	}
	return p
}

func TestNewParticipantTrimsValues(t *testing.T) {
	p := participant(t, "  Ada Lovelace ", " ada@example.com  ")

	if p.Name() != "Ada Lovelace" || p.Email() != "ada@example.com" {
		t.Errorf("participant = %q, %q", p.Name(), p.Email())
	}
}

func TestNewParticipantAcceptsNameOrEmailAlone(t *testing.T) {
	if p := participant(t, "Ada", ""); p.Email() != "" {
		t.Errorf("email = %q, want absent", p.Email())
	}
	if p := participant(t, "  ", "guest@example.com"); p.Name() != "" {
		t.Errorf("name = %q, want absent", p.Name())
	}
}

func TestNewParticipantRejectsInvalidInput(t *testing.T) {
	cases := map[string][2]string{
		"nothing":            {"", ""},
		"blank values":       {"  ", "\t"},
		"name too long":      {strings.Repeat("n", 101), ""},
		"email too long":     {"", strings.Repeat("a", 250) + "@b.cd"},
		"email without at":   {"", "ada.example.com"},
		"email without dot":  {"", "ada@example"},
		"email with a space": {"", "ada lovelace@example.com"},
		"email twice at":     {"", "a@b@example.com"},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := domain.NewParticipant(in[0], in[1])
			wantKind(t, err, domain.KindInvalidMeeting)
		})
	}
}

func TestNewParticipantCountsCharactersNotBytes(t *testing.T) {
	if _, err := domain.NewParticipant(strings.Repeat("é", 100), ""); err != nil {
		t.Errorf("100 characters must be accepted: %v", err)
	}
}

func TestNewMeetingTrimsAndKeepsOrder(t *testing.T) {
	first, second := participant(t, "Ada", ""), participant(t, "", "guest@example.com")

	m, err := domain.NewMeeting(domain.NewSlotID(), "  Sprint planning ", "  Kick off  ", []domain.Participant{first, second}, now)
	if err != nil {
		t.Fatalf("NewMeeting: %v", err)
	}

	if m.Title() != "Sprint planning" || m.Description() != "Kick off" {
		t.Errorf("title = %q, description = %q", m.Title(), m.Description())
	}
	if got := m.Participants(); len(got) != 2 || got[0] != first || got[1] != second {
		t.Errorf("participants = %v", got)
	}
	if !m.CreatedAt().Equal(now) || !m.UpdatedAt().Equal(now) {
		t.Errorf("createdAt = %v, updatedAt = %v", m.CreatedAt(), m.UpdatedAt())
	}
}

func TestNewMeetingTreatsBlankDescriptionAsAbsent(t *testing.T) {
	m, err := domain.NewMeeting(domain.NewSlotID(), "Title", "   ", []domain.Participant{participant(t, "Ada", "")}, now)
	if err != nil {
		t.Fatal(err)
	}
	if m.Description() != "" {
		t.Errorf("description = %q, want absent", m.Description())
	}
}

func TestNewMeetingRejectsInvalidInput(t *testing.T) {
	one := []domain.Participant{participant(t, "Ada", "")}
	many := make([]domain.Participant, 101)
	for i := range many {
		many[i] = one[0]
	}
	cases := map[string]struct {
		title, description string
		participants       []domain.Participant
	}{
		"blank title":           {"   ", "", one},
		"title too long":        {strings.Repeat("t", 201), "", one},
		"description too long":  {"Title", strings.Repeat("d", 2001), one},
		"no participants":       {"Title", "", nil},
		"too many participants": {"Title", "", many},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := domain.NewMeeting(domain.NewSlotID(), c.title, c.description, c.participants, now)
			wantKind(t, err, domain.KindInvalidMeeting)
		})
	}
}

func TestNewMeetingAcceptsLimits(t *testing.T) {
	one := participant(t, "Ada", "")
	hundred := make([]domain.Participant, 100)
	for i := range hundred {
		hundred[i] = one
	}
	_, err := domain.NewMeeting(domain.NewSlotID(), strings.Repeat("t", 200), strings.Repeat("d", 2000), hundred, now)
	if err != nil {
		t.Errorf("limit values must be accepted: %v", err)
	}
}

func TestMeetingParticipantsReturnsACopy(t *testing.T) {
	m, err := domain.NewMeeting(domain.NewSlotID(), "Title", "", []domain.Participant{participant(t, "Ada", "")}, now)
	if err != nil {
		t.Fatal(err)
	}
	m.Participants()[0] = participant(t, "Mallory", "")

	if m.Participants()[0].Name() != "Ada" {
		t.Error("a change of the returned slice must not change the meeting")
	}
}
