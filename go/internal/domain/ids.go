package domain

import "github.com/google/uuid"

// UserID identifies a user. A separate type prevents mixing it with other identifiers.
type UserID uuid.UUID

// CalendarID identifies a calendar.
type CalendarID uuid.UUID

// SlotID identifies a time slot.
type SlotID uuid.UUID

// NewSlotID returns a random slot identifier.
func NewSlotID() SlotID { return SlotID(uuid.New()) }

// UUID returns the underlying value.
func (id UserID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical text form.
func (id UserID) String() string { return uuid.UUID(id).String() }

// UUID returns the underlying value.
func (id CalendarID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical text form.
func (id CalendarID) String() string { return uuid.UUID(id).String() }

// UUID returns the underlying value.
func (id SlotID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical text form.
func (id SlotID) String() string { return uuid.UUID(id).String() }
