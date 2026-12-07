package database

import (
	"sort"
	"testing"
	"time"
)

// R-12: stored timestamps must sort as text in the same order as in time.
func TestFormatTimestampSortsLikeTime(t *testing.T) {
	base := time.Date(2026, 12, 7, 10, 0, 5, 0, time.UTC)
	times := []time.Time{
		base,                             // whole second
		base.Add(120 * time.Millisecond), // .12 under RFC3339Nano
		base.Add(123 * time.Millisecond), // .123
		base.Add(500 * time.Millisecond), // .5
		base.Add(time.Nanosecond),        // .000000001
		base.Add(time.Second),            // next whole second
		base.Add(-time.Nanosecond),       // previous second, .999999999
		base.In(time.FixedZone("UTC+5", 5*3600)).Add(time.Microsecond), // non-UTC input
	}
	formatted := make([]string, len(times))
	for i, value := range times {
		formatted[i] = FormatTimestamp(value)
		if len(formatted[i]) != len(TimestampLayout)-len("Z07:00")+1 {
			t.Fatalf("expected fixed-width output, got %q", formatted[i])
		}
	}
	sortedByText := append([]string(nil), formatted...)
	sort.Strings(sortedByText)

	sortedTimes := append([]time.Time(nil), times...)
	sort.Slice(sortedTimes, func(i, j int) bool { return sortedTimes[i].Before(sortedTimes[j]) })
	for i, value := range sortedTimes {
		if FormatTimestamp(value) != sortedByText[i] {
			t.Fatalf("text order differs from time order at %d: %v", i, sortedByText)
		}
	}
}

// Values written in the old RFC3339Nano layout and the new layout both parse
// back to the same instant.
func TestStoredTimestampsRoundTrip(t *testing.T) {
	value := time.Date(2026, 12, 7, 10, 0, 5, 120000000, time.UTC)
	for _, text := range []string{FormatTimestamp(value), value.Format(time.RFC3339Nano)} {
		parsed, err := time.Parse(time.RFC3339Nano, text)
		if err != nil || !parsed.Equal(value) {
			t.Fatalf("%q parsed to %v (err %v), want %v", text, parsed, err, value)
		}
	}
}
