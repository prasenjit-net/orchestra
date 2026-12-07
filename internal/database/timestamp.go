package database

import "time"

// TimestampLayout is how timestamps are stored. Timestamps live in TEXT
// columns and SQL compares them as strings (task claims, lease expiry,
// callback scheduling, session and audit expiry), so the text must sort in
// the same order as the times it represents. time.RFC3339Nano does not: it
// trims trailing zeros, so "…:05Z" sorts after "…:05.5Z", and "…:05.12Z"
// after "…:05.123Z". This layout always writes nine fraction digits, and
// FormatTimestamp always converts to UTC, so every value has the same width.
//
// Values written with the old variable-width layout still parse, because
// time.RFC3339Nano accepts any number of fraction digits.
const TimestampLayout = "2006-01-02T15:04:05.000000000Z07:00"

// FormatTimestamp renders t in UTC using TimestampLayout.
func FormatTimestamp(t time.Time) string {
	return t.UTC().Format(TimestampLayout)
}
