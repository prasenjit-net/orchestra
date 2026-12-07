package liverelay

// The relay tests that need PostgreSQL run only when
// ORCHESTRA_TEST_POSTGRES_URL is set (see internal/workflow/postgres_test.go).

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/prasenjit-net/orchestra/internal/livebus"
)

func randomSuffix(t *testing.T) string {
	t.Helper()
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatalf("random suffix: %v", err)
	}
	return hex.EncodeToString(raw[:])
}

type testNode struct {
	relay  *Relay
	bus    *livebus.Bus
	events <-chan livebus.Event
	app    string
}

// startNode runs a relay for one simulated node on the test channel.
func startNode(t *testing.T, db *sql.DB, baseURL, channel, origin string) testNode {
	t.Helper()
	app := "orchestra-relay-test-" + randomSuffix(t)
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	query := parsed.Query()
	query.Set("application_name", app)
	parsed.RawQuery = query.Encode()

	bus := livebus.New()
	events, unsubscribe := bus.Subscribe()
	t.Cleanup(unsubscribe)
	relay := New(Options{
		DB: db, ListenURL: parsed.String(), Channel: channel, Origin: origin, Bus: bus,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		relay.Run(ctx, true)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return testNode{relay: relay, bus: bus, events: events, app: app}
}

func postgresTestDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	baseURL := os.Getenv("ORCHESTRA_TEST_POSTGRES_URL")
	if baseURL == "" {
		t.Skip("set ORCHESTRA_TEST_POSTGRES_URL to run PostgreSQL integration tests")
	}
	db, err := sql.Open("pgx", baseURL)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, baseURL
}

// waitForEvent returns the first event of the given type, or fails.
func waitForEvent(t *testing.T, events <-chan livebus.Event, eventType string, timeout time.Duration) livebus.Event {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case event := <-events:
			if event.Type == eventType {
				return event
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q", eventType)
		}
	}
}

// forwardUntilReceived keeps forwarding until the receiver gets the event,
// which also covers the time the receiver needs to start listening.
func forwardUntilReceived(t *testing.T, from testNode, to testNode, event livebus.Event) livebus.Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		from.relay.Forward(event)
		select {
		case got := <-to.events:
			if got.Type == event.Type {
				return got
			}
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatalf("event %q never reached the other node", event.Type)
	return livebus.Event{}
}

// R-09: an event emitted on one node reaches the live bus of another node,
// and a node does not republish its own events.
func TestPostgresRelayDeliversEventsBetweenNodes(t *testing.T) {
	db, baseURL := postgresTestDB(t)
	channel := "orchestra_test_" + randomSuffix(t)
	controller := startNode(t, db, baseURL, channel, "controller")
	worker := startNode(t, db, baseURL, channel, "worker")

	sent := livebus.NewEvent("workflow.updated", "workflow", "wf-1", map[string]any{"workflowId": "wf-1", "status": "running"})
	got := forwardUntilReceived(t, worker, controller, sent)
	if got.Entity != "workflow" || got.EntityID != "wf-1" {
		t.Fatalf("unexpected event: %+v", got)
	}
	payload, _ := got.Payload.(map[string]any)
	if payload["status"] != "running" {
		t.Fatalf("expected payload to survive the relay, got %+v", got.Payload)
	}

	select {
	case event := <-worker.events:
		t.Fatalf("the sending node republished its own event: %+v", event)
	case <-time.After(300 * time.Millisecond):
	}
}

// R-09: after the LISTEN connection drops, the relay reconnects, tells
// browsers to refetch, and resumes delivery.
func TestPostgresRelayReconnectsAfterConnectionLoss(t *testing.T) {
	db, baseURL := postgresTestDB(t)
	channel := "orchestra_test_" + randomSuffix(t)
	controller := startNode(t, db, baseURL, channel, "controller")
	worker := startNode(t, db, baseURL, channel, "worker")
	forwardUntilReceived(t, worker, controller, livebus.NewEvent("before.drop", "test", "", nil))

	result, err := db.Exec(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = $1`, controller.app)
	if err != nil {
		t.Fatalf("terminate listener connection: %v", err)
	}
	if terminated, _ := result.RowsAffected(); terminated == 0 {
		t.Fatal("expected to terminate the controller's listener connection")
	}

	missed := waitForEvent(t, controller.events, "missed_events", 10*time.Second)
	if missed.Entity == "" {
		t.Fatalf("expected missed_events to name an entity, got %+v", missed)
	}
	forwardUntilReceived(t, worker, controller, livebus.NewEvent("after.reconnect", "test", "", nil))
}

// R-09: events larger than a notification allows are trimmed to the fields
// browsers use to decide what to refetch.
func TestEncodeTrimsOversizedEvents(t *testing.T) {
	relay := New(Options{Origin: "node-a"})
	event := livebus.NewEvent("workflow.started", "workflow", "wf-9", map[string]any{
		"workflowId": "wf-9",
		"status":     "running",
		"context":    strings.Repeat("x", 20000),
	})
	encoded, err := relay.encode(event)
	if err != nil {
		t.Fatalf("encode returned error: %v", err)
	}
	if len(encoded) > maxPayloadBytes {
		t.Fatalf("encoded event is %d bytes, above the %d limit", len(encoded), maxPayloadBytes)
	}
	var message envelope
	if err := json.Unmarshal([]byte(encoded), &message); err != nil {
		t.Fatalf("decode: %v", err)
	}
	payload, _ := message.Event.Payload.(map[string]any)
	if message.Origin != "node-a" || message.Event.EntityID != "wf-9" || payload["workflowId"] != "wf-9" || payload["status"] != "running" {
		t.Fatalf("unexpected trimmed event: %s", encoded)
	}
	if _, kept := payload["context"]; kept {
		t.Fatal("expected the oversized field to be dropped")
	}
}
