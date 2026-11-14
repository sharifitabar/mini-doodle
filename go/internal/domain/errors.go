package domain

import "errors"

// Kind classifies a rejected operation. The HTTP adapter maps each kind to a problem type.
type Kind int

// The kinds of rejection. They match the exceptions of the Java service.
const (
	KindInvalidSlot Kind = iota + 1
	KindInvalidTimeFrame
	KindInvalidCaller
	KindForbidden
	KindSlotNotFound
	KindSlotOverlap
	// KindSlotContention means a write lost a race with a concurrent transaction.
	// The request was valid, so the client can send it again.
	KindSlotContention
	// KindInvalidMeeting means a meeting breaks a rule, such as a blank title.
	KindInvalidMeeting
	// KindMeetingConflict means the slot is not free, already holds a meeting, or a slot
	// change conflicts with its meeting.
	KindMeetingConflict
	// KindMeetingNotFound means the slot holds no meeting.
	KindMeetingNotFound
)

// Error is a rejected domain operation.
type Error struct {
	Kind   Kind
	Detail string
	Err    error
}

// NewError returns a domain error of the given kind.
func NewError(kind Kind, detail string) *Error {
	return &Error{Kind: kind, Detail: detail}
}

// WrapError returns a domain error of the given kind that keeps its cause.
func WrapError(kind Kind, detail string, cause error) *Error {
	return &Error{Kind: kind, Detail: detail, Err: cause}
}

func (e *Error) Error() string { return e.Detail }

// Unwrap returns the cause, if any.
func (e *Error) Unwrap() error { return e.Err }

// KindOf returns the kind of the first domain error in the chain of err.
func KindOf(err error) (Kind, bool) {
	var domainErr *Error
	if errors.As(err, &domainErr) {
		return domainErr.Kind, true
	}
	return 0, false
}
