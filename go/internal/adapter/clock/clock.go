// Package clock provides the time source of the service.
package clock

import "time"

// System reads the current UTC time. It truncates to microseconds, the precision of PostgreSQL,
// so a value that the service returns equals the value that the database stores.
type System struct{}

// Now returns the current instant in UTC.
func (System) Now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}
