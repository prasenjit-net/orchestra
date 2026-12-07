package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/prasenjit-net/orchestra/internal/config"
	"github.com/prasenjit-net/orchestra/internal/livebus"
)

// R-07: the live event stream must keep delivering events after the API
// request timeout and the HTTP server's read/write timeouts have passed.
func TestWorkflowStreamOutlivesRequestAndServerTimeouts(t *testing.T) {
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	live := livebus.New()
	router, authorize := newAuthenticatedTestRouter(t, cfg, live, nil, func(options *RouterOptions) {
		options.RequestTimeout = 200 * time.Millisecond
	})

	// Wrap the response writer the way the server's request logger does, and use
	// short server timeouts, as in production (server.readTimeout/writeTimeout).
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		router.ServeHTTP(middleware.NewWrapResponseWriter(w, r.ProtoMajor), r)
	})
	server := httptest.NewUnstartedServer(handler)
	server.Config.ReadTimeout = 300 * time.Millisecond
	server.Config.WriteTimeout = 300 * time.Millisecond
	server.Start()
	t.Cleanup(server.Close)

	request := httptest.NewRequest(http.MethodGet, "/ws", nil)
	authorize(request)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": request.Header.Values("Cookie")},
	})
	if err != nil {
		t.Fatalf("dial live stream: %v", err)
	}
	defer conn.CloseNow()

	var ready livebus.Event
	if err := wsjson.Read(ctx, conn, &ready); err != nil || ready.Type != "connection.ready" {
		t.Fatalf("expected connection.ready, got %+v (err %v)", ready, err)
	}

	// Outlast every timeout above, then publish.
	time.Sleep(time.Second)
	live.Publish(livebus.NewEvent("test.ping", "test", "1", nil))

	readCtx, readCancel := context.WithTimeout(ctx, 2*time.Second)
	defer readCancel()
	var event livebus.Event
	if err := wsjson.Read(readCtx, conn, &event); err != nil {
		t.Fatalf("stream stopped delivering events after the timeouts: %v", err)
	}
	if event.Type != "test.ping" {
		t.Fatalf("expected test.ping, got %q", event.Type)
	}
}
