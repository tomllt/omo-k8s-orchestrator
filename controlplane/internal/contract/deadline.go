package contract

import "time"

// FormatDeadline formats a UTC timestamp at fixed nanosecond precision so
// deadlines stored as text sort in chronological order.
func FormatDeadline(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}
