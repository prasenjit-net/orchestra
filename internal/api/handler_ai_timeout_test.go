package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/prasenjit-net/orchestra/internal/config"
	"github.com/prasenjit-net/orchestra/internal/livebus"
	"github.com/prasenjit-net/orchestra/internal/workflow"
)

// R-08: AI endpoints wait on a model provider that can take far longer than
// the ordinary API request timeout and the server write timeout. A slow but
// successful provider response must still reach the client.
func TestSlowAIProviderResponseReachesClient(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Second)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"enhanced prompt"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(provider.Close)

	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	cfg.AI.OpenAIAPIKey = "test-key"
	cfg.AI.OpenAIBaseURL = provider.URL
	service, err := workflow.NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	t.Cleanup(func() { _ = service.Close() })

	router, authorize := newAuthenticatedTestRouter(t, cfg, livebus.New(), service, func(options *RouterOptions) {
		options.RequestTimeout = 200 * time.Millisecond
		options.LongRequestTimeout = 5 * time.Second
	})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		router.ServeHTTP(middleware.NewWrapResponseWriter(w, r.ProtoMajor), r)
	})
	server := httptest.NewUnstartedServer(handler)
	server.Config.WriteTimeout = 300 * time.Millisecond
	server.Start()
	t.Cleanup(server.Close)

	request, err := http.NewRequest(http.MethodPost, server.URL+"/ai/enhance-prompt",
		strings.NewReader(`{"prompt":"You are helpful.","message":"Be concise.","provider":"openai","model":"gpt-4o"}`))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	authorize(request)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("enhance-prompt request failed (response cut off by a timeout?): %v", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.StatusCode, body)
	}
	var result struct {
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(body, &result); err != nil || result.Prompt != "enhanced prompt" {
		t.Fatalf("unexpected response %s (err %v)", body, err)
	}
}

// R-08: the explore route still resolves after moving to the long-running
// group, next to the other /mcp-servers/{serverID} routes.
func TestExploreRouteResolvesInLongRunningGroup(t *testing.T) {
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	service, err := workflow.NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	t.Cleanup(func() { _ = service.Close() })
	router, authorize := newAuthenticatedTestRouter(t, cfg, livebus.New(), service)

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/mcp-servers/missing/explore"},
		{http.MethodGet, "/mcp-servers/missing"},
	} {
		request := httptest.NewRequest(tc.method, tc.path, nil)
		authorize(request)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		// The handler answers with a JSON error; an unmatched route would give
		// chi's plain-text 404 or a 405.
		if recorder.Code != http.StatusNotFound || !strings.Contains(recorder.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("%s %s: expected the handler's JSON 404, got %d %q: %s", tc.method, tc.path,
				recorder.Code, recorder.Header().Get("Content-Type"), recorder.Body.String())
		}
	}
}

// R-08: timeouts default to 30 s for ordinary routes and 3 min for long ones.
func TestRequestTimeoutDefaults(t *testing.T) {
	options := RouterOptions{RequestTimeout: 50 * time.Millisecond, LongRequestTimeout: 5 * time.Second}
	standard, long := requestTimeouts(options)
	if standard != 50*time.Millisecond || long != 5*time.Second {
		t.Fatalf("unexpected timeouts: standard=%s long=%s", standard, long)
	}
	standard, long = requestTimeouts(RouterOptions{})
	if standard != 30*time.Second || long != 3*time.Minute {
		t.Fatalf("unexpected default timeouts: standard=%s long=%s", standard, long)
	}
}
