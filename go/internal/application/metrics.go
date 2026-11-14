package application

import "time"

// Operation names a use case whose duration the service records.
type Operation int

// The timed operations. Each one matches a timer of the Java service.
const (
	OpSlotCreate Operation = iota + 1
	OpSlotList
	OpMeetingBook
	OpMeetingGet
	OpMeetingCancel
	OpAvailabilityQuery
)

// Metrics records what the use cases do. A counter method runs after a use case succeeds and its
// transaction is committed, so a counter does not count an operation that the database rolled back.
// A timer records the duration of every call, including a call that fails.
type Metrics interface {
	SlotCreated()
	SlotUpdated()
	SlotDeleted()
	MeetingBooked()
	MeetingViewed()
	MeetingCancelled()
	AvailabilityQueried()
	// Observe records the duration of one call of the operation.
	Observe(op Operation, elapsed time.Duration)
}

// NopMetrics records nothing. Use it when a service needs no metrics.
type NopMetrics struct{}

// SlotCreated does nothing.
func (NopMetrics) SlotCreated() {}

// SlotUpdated does nothing.
func (NopMetrics) SlotUpdated() {}

// SlotDeleted does nothing.
func (NopMetrics) SlotDeleted() {}

// MeetingBooked does nothing.
func (NopMetrics) MeetingBooked() {}

// MeetingViewed does nothing.
func (NopMetrics) MeetingViewed() {}

// MeetingCancelled does nothing.
func (NopMetrics) MeetingCancelled() {}

// AvailabilityQueried does nothing.
func (NopMetrics) AvailabilityQueried() {}

// Observe does nothing.
func (NopMetrics) Observe(Operation, time.Duration) {}
