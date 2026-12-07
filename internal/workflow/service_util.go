package workflow

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	appdb "github.com/prasenjit-net/orchestra/internal/database"
)

func ensureDatabasePath(path string) error {
	if path == "" || path == ":memory:" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create workflow database directory: %w", err)
	}
	return nil
}

// GenerateNodeID returns a new random node ID with a "node-" prefix.
func GenerateNodeID() string { return generateID("node") }

func generateID(prefix string) string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(raw[:]))
}

// formatTime renders a timestamp for storage; see appdb.TimestampLayout for
// why the width is fixed.
func formatTime(t time.Time) string {
	return appdb.FormatTimestamp(t)
}

// parseStoredTime parses a timestamp read from the database.
func parseStoredTime(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse stored timestamp %q: %w", value, err)
	}
	return parsed.UTC(), nil
}

// mustParseTime parses a stored timestamp that is only displayed, never
// written back. An empty value is the zero time. An unparseable value is
// also the zero time, but is logged (once per distinct value, up to a cap) so
// corrupted rows are noticed. Timestamps the engine writes back or schedules
// on must use parseStoredTime and fail instead.
func mustParseTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	parsed, err := parseStoredTime(value)
	if err != nil {
		reportBadTimestamp(value, err)
		return time.Time{}
	}
	return parsed
}

const maxReportedBadTimestamps = 100

var (
	badTimestampsMu       sync.Mutex
	reportedBadTimestamps = map[string]struct{}{}
)

func reportBadTimestamp(value string, err error) {
	badTimestampsMu.Lock()
	defer badTimestampsMu.Unlock()
	if _, seen := reportedBadTimestamps[value]; seen || len(reportedBadTimestamps) >= maxReportedBadTimestamps {
		return
	}
	reportedBadTimestamps[value] = struct{}{}
	slog.Warn("unparseable timestamp in the database; showing it as the zero time", "value", value, "error", err)
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatTime(*value)
}

func rawJSONString(value json.RawMessage) string {
	if len(value) == 0 {
		return ""
	}
	return string(value)
}
