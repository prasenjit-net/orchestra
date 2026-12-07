// Package liverelay carries live events between Orchestra nodes that share a
// PostgreSQL database, using LISTEN/NOTIFY.
//
// The in-process livebus only reaches WebSocket clients connected to the node
// that published an event. In a multi-node deployment, a task run by a worker
// node would never reach browsers connected to a controller. Every node
// forwards the events it emits with pg_notify; controller nodes LISTEN and
// republish events from other nodes on their local bus.
//
// Delivery is best effort, like the livebus itself: REST remains the source of
// truth. After the listener reconnects it publishes "missed_events" so
// browsers refetch.
package liverelay

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/prasenjit-net/orchestra/internal/livebus"
)

const (
	// DefaultChannel is the PostgreSQL notification channel for live events.
	DefaultChannel = "orchestra_live_events"

	// maxPayloadBytes keeps notifications under PostgreSQL's 8000-byte limit.
	maxPayloadBytes = 7500
	queueSize       = 1024

	minReconnectDelay = time.Second
	maxReconnectDelay = 30 * time.Second
)

// refetchEntities are the entities announced as "missed_events" after the
// listener reconnects, so connected browsers refresh what they display.
var refetchEntities = []string{"workflow", "task", "operation", "queue"}

// Options configures a Relay.
type Options struct {
	// DB sends notifications through the application's connection pool.
	DB *sql.DB
	// ListenURL is the PostgreSQL connection string for the dedicated LISTEN
	// connection. It is only used when Run is called with listen = true.
	ListenURL string
	// Channel defaults to DefaultChannel.
	Channel string
	// Origin identifies this node; notifications from the same origin are ignored.
	Origin string
	// Bus receives events from other nodes.
	Bus    *livebus.Bus
	Logger *slog.Logger
}

// Relay forwards local live events to other nodes and republishes theirs.
type Relay struct {
	opts  Options
	queue chan livebus.Event
}

type envelope struct {
	Origin string        `json:"o"`
	Event  livebus.Event `json:"e"`
}

func New(opts Options) *Relay {
	if opts.Channel == "" {
		opts.Channel = DefaultChannel
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	opts.Logger = opts.Logger.With("component", "live-relay")
	return &Relay{opts: opts, queue: make(chan livebus.Event, queueSize)}
}

// Forward queues a locally emitted event for other nodes. It never blocks;
// if the queue is full the event is dropped, since live events are advisory.
func (r *Relay) Forward(event livebus.Event) {
	if r == nil {
		return
	}
	select {
	case r.queue <- event:
	default:
		r.opts.Logger.Warn("live relay queue full; dropping event", "type", event.Type)
	}
}

// Run sends queued events until ctx is canceled. With listen = true it also
// keeps a LISTEN connection open (reconnecting on failure) and republishes
// other nodes' events on the local bus. Run blocks until ctx is canceled.
func (r *Relay) Run(ctx context.Context, listen bool) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.send(ctx)
	}()
	if listen {
		r.listen(ctx)
	}
	<-done
}

func (r *Relay) send(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-r.queue:
			payload, err := r.encode(event)
			if err != nil {
				r.opts.Logger.Warn("encode live event for relay", "type", event.Type, "error", err)
				continue
			}
			if _, err := r.opts.DB.ExecContext(ctx, `SELECT pg_notify($1, $2)`, r.opts.Channel, payload); err != nil && ctx.Err() == nil {
				r.opts.Logger.Warn("send live event notification", "type", event.Type, "error", err)
			}
		}
	}
}

// encode wraps the event with this node's origin. Events too large for a
// notification keep their identity and only the payload fields browsers use
// to decide what to refetch.
func (r *Relay) encode(event livebus.Event) (string, error) {
	encoded, err := json.Marshal(envelope{Origin: r.opts.Origin, Event: event})
	if err != nil {
		return "", err
	}
	if len(encoded) <= maxPayloadBytes {
		return string(encoded), nil
	}
	event.Payload = trimPayload(event.Payload)
	encoded, err = json.Marshal(envelope{Origin: r.opts.Origin, Event: event})
	if err != nil {
		return "", err
	}
	if len(encoded) > maxPayloadBytes {
		event.Payload = nil
		if encoded, err = json.Marshal(envelope{Origin: r.opts.Origin, Event: event}); err != nil {
			return "", err
		}
	}
	return string(encoded), nil
}

func trimPayload(payload any) any {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	kept := map[string]any{}
	for _, key := range []string{"workflowId", "taskId", "status", "stepName", "id"} {
		if value, ok := fields[key]; ok {
			if text, isText := value.(string); !isText || len(text) < 256 {
				kept[key] = value
			}
		}
	}
	return kept
}

func (r *Relay) listen(ctx context.Context) {
	delay := minReconnectDelay
	connectedBefore := false
	for ctx.Err() == nil {
		err := r.listenOnce(ctx, func() {
			delay = minReconnectDelay
			if connectedBefore {
				// Events published while disconnected were lost.
				for _, entity := range refetchEntities {
					r.opts.Bus.Publish(livebus.Event{Type: "missed_events", Entity: entity, Timestamp: time.Now().UTC()})
				}
				r.opts.Logger.Info("live relay listener reconnected")
			}
			connectedBefore = true
		})
		if ctx.Err() != nil {
			return
		}
		r.opts.Logger.Warn("live relay listener disconnected; reconnecting", "error", err, "retryIn", delay.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, maxReconnectDelay)
	}
}

func (r *Relay) listenOnce(ctx context.Context, onListening func()) error {
	conn, err := pgx.Connect(ctx, r.opts.ListenURL)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{r.opts.Channel}.Sanitize()); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	onListening()

	for {
		notification, err := conn.WaitForNotification(ctx)
		if err != nil {
			return fmt.Errorf("wait for notification: %w", err)
		}
		var message envelope
		if err := json.Unmarshal([]byte(notification.Payload), &message); err != nil {
			r.opts.Logger.Warn("decode live event notification", "error", err)
			continue
		}
		if message.Origin == r.opts.Origin {
			continue
		}
		r.opts.Bus.Publish(message.Event)
	}
}
