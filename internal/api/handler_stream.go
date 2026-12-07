package api

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/prasenjit-net/orchestra/internal/livebus"
)

// streamWriteTimeout bounds each write to a live-stream client.
const streamWriteTimeout = 10 * time.Second

func (h *Handler) WorkflowStream(w http.ResponseWriter, r *http.Request) {
	if h.live == nil {
		writeError(w, http.StatusServiceUnavailable, "live bus unavailable")
		return
	}

	// The http.Server read and write timeouts set deadlines on the connection.
	// Current net/http clears them when the connection is hijacked, but the
	// http.Hijacker contract leaves that to the caller, so clear them
	// explicitly before upgrading. Each write below has its own timeout
	// instead, so a stalled client cannot block the stream forever.
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Time{})
	_ = controller.SetWriteDeadline(time.Time{})

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: h.websocketOriginPatterns()})
	if err != nil {
		return
	}
	defer conn.CloseNow()

	readCtx, readCancel := context.WithCancel(r.Context())
	defer readCancel()
	go func() {
		_ = conn.CloseRead(readCtx)
	}()

	events, unsubscribe := h.live.Subscribe()
	defer unsubscribe()

	write := func(event livebus.Event) error {
		ctx, cancel := context.WithTimeout(r.Context(), streamWriteTimeout)
		defer cancel()
		return wsjson.Write(ctx, conn, event)
	}

	if err := write(livebus.NewEvent("connection.ready", "connection", "app-live-bus", map[string]any{
		"status": "connected",
	})); err != nil {
		return
	}

	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			_ = conn.Close(websocket.StatusNormalClosure, "client disconnected")
			return
		case event, ok := <-events:
			if !ok {
				_ = conn.Close(websocket.StatusGoingAway, "workflow stream closed")
				return
			}
			if err := write(event); err != nil {
				return
			}
		case <-heartbeat.C:
			if err := write(livebus.NewEvent("heartbeat", "connection", "", nil)); err != nil {
				return
			}
		}
	}
}

func (h *Handler) websocketOriginPatterns() []string {
	values := []string{h.config.App.URL}
	if h.config.App.Env == "development" {
		values = append(values, h.config.UI.DevProxyURL)
	}
	patterns := make([]string, 0, len(values))
	for _, value := range values {
		parsed, err := url.Parse(value)
		if err == nil && parsed.Host != "" {
			patterns = append(patterns, parsed.Host)
		}
	}
	return patterns
}
