package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/prasenjit-net/orchestra/internal/auth"
	"github.com/prasenjit-net/orchestra/internal/config"
	appdb "github.com/prasenjit-net/orchestra/internal/database"
	"github.com/prasenjit-net/orchestra/internal/livebus"
	"github.com/prasenjit-net/orchestra/internal/version"
	"github.com/prasenjit-net/orchestra/internal/workflow"
)

func newAuthenticatedTestRouter(t *testing.T, cfg config.Config, live *livebus.Bus, service *workflow.Service, configure ...func(*RouterOptions)) (http.Handler, func(*http.Request)) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, dialect, err := appdb.Open(context.Background(), cfg.Workflow)
	if err != nil {
		t.Fatalf("open auth test database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	identity, err := auth.NewService(context.Background(), db, dialect, cfg.Auth, logger)
	if err != nil {
		t.Fatalf("create auth service: %v", err)
	}
	t.Setenv("APP_AUTH_INITIAL_ADMIN_PASSWORD", "test-admin-password")
	if _, err := identity.BootstrapInitialAdmin(context.Background()); err != nil {
		t.Fatalf("bootstrap auth test user: %v", err)
	}
	session, err := identity.Login(context.Background(), auth.LoginInput{Username: "admin", Password: "test-admin-password", SourceIP: "127.0.0.1"})
	if err != nil {
		t.Fatalf("login auth test user: %v", err)
	}
	session, err = identity.ChangePassword(context.Background(), session.Principal, "test-admin-password", "test-admin-password-updated", "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("complete auth test password change: %v", err)
	}
	options := RouterOptions{Live: live, Workflow: service, Auth: identity}
	for _, apply := range configure {
		apply(&options)
	}
	router := NewRouter(cfg, logger, version.Current(), options)
	authorize := func(req *http.Request) {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: session.Token})
		if isUnsafeMethod(req.Method) {
			req.Header.Set("X-CSRF-Token", session.Principal.CSRFToken)
			req.Header.Set("Origin", cfg.App.URL)
		}
	}
	return router, authorize
}

func TestHealthEndpoint(t *testing.T) {
	router := NewRouter(config.Default(), slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), RouterOptions{})
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	res := httptest.NewRecorder()

	router.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", res.Code)
	}
	if !strings.Contains(res.Body.String(), `"status":"ok"`) {
		t.Fatalf("expected ok payload, got %s", res.Body.String())
	}
}

func TestWorkflowActivitiesEndpoint(t *testing.T) {
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	service, err := workflow.NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	defer service.Close()

	router, authorize := newAuthenticatedTestRouter(t, cfg, livebus.New(), service)
	req := httptest.NewRequest(http.MethodGet, "/workflows/activities", nil)
	authorize(req)
	res := httptest.NewRecorder()

	router.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", res.Code)
	}
	if !strings.Contains(res.Body.String(), `"name":"log"`) {
		t.Fatalf("expected built-in log activity, got %s", res.Body.String())
	}
}

func TestWorkflowActivitiesEndpointIncludesScriptWhenEnabled(t *testing.T) {
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	cfg.Workflow.ScriptEnabled = true
	service, err := workflow.NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	defer service.Close()

	router, authorize := newAuthenticatedTestRouter(t, cfg, livebus.New(), service)
	req := httptest.NewRequest(http.MethodGet, "/workflows/activities", nil)
	authorize(req)
	res := httptest.NewRecorder()

	router.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", res.Code)
	}
	if !strings.Contains(res.Body.String(), `"name":"script"`) {
		t.Fatalf("expected script activity when enabled, got %s", res.Body.String())
	}
}

func TestCreateWorkflowDefinitionEndpoint(t *testing.T) {
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	service, err := workflow.NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	defer service.Close()

	router, authorize := newAuthenticatedTestRouter(t, cfg, livebus.New(), service)
	payload, err := json.Marshal(map[string]any{
		"name":        "Hello workflow",
		"description": "Logs once",
		"steps": []map[string]any{
			{
				"name":     "log-start",
				"activity": "log",
				"input": map[string]any{
					"message": "hello from test",
					"level":   "info",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Marshal returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/workflow-definitions", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	authorize(req)
	res := httptest.NewRecorder()

	router.ServeHTTP(res, req)

	if res.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d body=%s", res.Code, res.Body.String())
	}
	if !strings.Contains(res.Body.String(), `"activeVersion":1`) {
		t.Fatalf("expected active version in payload, got %s", res.Body.String())
	}
}

func TestListWorkflowDefinitionsEndpoint(t *testing.T) {
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	service, err := workflow.NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	defer service.Close()

	if _, err := service.CreateDefinition(context.Background(), workflow.CreateDefinitionInput{
		Name:        "Listable workflow",
		Description: "Shows up in definitions list",
		Steps: []workflow.StepDefinition{
			{Name: "log-start", Activity: "log", Input: []byte(`{"message":"hello list"}`)},
		},
	}); err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}

	router, authorize := newAuthenticatedTestRouter(t, cfg, livebus.New(), service)
	req := httptest.NewRequest(http.MethodGet, "/workflow-definitions", nil)
	authorize(req)
	res := httptest.NewRecorder()

	router.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", res.Code, res.Body.String())
	}
	if !strings.Contains(res.Body.String(), `"definitions":[`) {
		t.Fatalf("expected definitions list payload, got %s", res.Body.String())
	}
	if !strings.Contains(res.Body.String(), `"name":"Listable workflow"`) {
		t.Fatalf("expected created definition in payload, got %s", res.Body.String())
	}
}

func TestRetryWorkflowTaskEndpoint(t *testing.T) {
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	service, err := workflow.NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	defer service.Close()

	definition, err := service.CreateDefinition(context.Background(), workflow.CreateDefinitionInput{
		Name:        "Retry via API",
		Description: "Fails then retries",
		Steps: []workflow.StepDefinition{
			{
				Name:     "explode",
				Activity: "fail",
				Input:    []byte(`{"message":"boom from api"}`),
				Retry: workflow.RetryPolicy{
					MaxAttempts: 1,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	if _, err := service.StartWorkflow(context.Background(), definition.ID); err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}
	if _, err := service.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce returned error: %v", err)
	}

	tasksResult, err := service.ListTasks(context.Background(), workflow.ListTasksInput{})
	if err != nil {
		t.Fatalf("ListTasks returned error: %v", err)
	}
	if len(tasksResult.Tasks) == 0 {
		t.Fatal("expected failed task to exist")
	}

	router, authorize := newAuthenticatedTestRouter(t, cfg, livebus.New(), service)
	req := httptest.NewRequest(http.MethodPost, "/workflows/tasks/"+strconv.FormatInt(tasksResult.Tasks[0].ID, 10)+"/retry", nil)
	authorize(req)
	res := httptest.NewRecorder()

	router.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", res.Code, res.Body.String())
	}
	if !strings.Contains(res.Body.String(), `"status":"pending"`) {
		t.Fatalf("expected pending task payload, got %s", res.Body.String())
	}
}

func TestWorkflowOperationsEndpoint(t *testing.T) {
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	service, err := workflow.NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	defer service.Close()

	definition, err := service.CreateDefinition(context.Background(), workflow.CreateDefinitionInput{
		Name:        "Operations workflow",
		Description: "Emits audit events",
		Steps: []workflow.StepDefinition{
			{Name: "wait", Activity: "noop", Input: []byte(`{"note":"audit me"}`)},
		},
	})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}

	instance, err := service.StartWorkflow(context.Background(), definition.ID)
	if err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}

	tasksResult, err := service.ListTasks(context.Background(), workflow.ListTasksInput{})
	if err != nil {
		t.Fatalf("ListTasks returned error: %v", err)
	}
	if len(tasksResult.Tasks) == 0 {
		t.Fatal("expected task to exist")
	}

	if _, err := service.PauseTask(context.Background(), tasksResult.Tasks[0].ID); err != nil {
		t.Fatalf("PauseTask returned error: %v", err)
	}

	router, authorize := newAuthenticatedTestRouter(t, cfg, livebus.New(), service)
	req := httptest.NewRequest(http.MethodGet, "/workflows/events?limit=2", nil)
	authorize(req)
	res := httptest.NewRecorder()

	router.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", res.Code, res.Body.String())
	}

	var payload struct {
		Events []workflow.WorkflowEvent `json:"events"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
		t.Fatalf("Unmarshal returned error: %v", err)
	}
	if len(payload.Events) != 2 {
		t.Fatalf("expected 2 recent events, got %d", len(payload.Events))
	}
	if payload.Events[0].EventType != "TaskPaused" {
		t.Fatalf("expected most recent event TaskPaused, got %s", payload.Events[0].EventType)
	}
	if payload.Events[0].WorkflowID != instance.ID {
		t.Fatalf("expected workflow id %s, got %s", instance.ID, payload.Events[0].WorkflowID)
	}
}

func TestWorkflowVersionReadPublishAndActivateEndpoints(t *testing.T) {
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	service, err := workflow.NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	defer service.Close()

	definition, err := service.CreateDefinition(context.Background(), workflow.CreateDefinitionInput{
		Name:  "API version workflow",
		Steps: []workflow.StepDefinition{{Name: "version_1", Activity: "noop"}},
	})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	if _, err := service.CreateDefinitionVersion(context.Background(), definition.ID, workflow.CreateDefinitionInput{
		Name:           "API version workflow v2",
		BasedOnVersion: 1,
		Steps:          []workflow.StepDefinition{{Name: "version_2", Activity: "noop"}},
	}); err != nil {
		t.Fatalf("CreateDefinitionVersion returned error: %v", err)
	}

	router, authorize := newAuthenticatedTestRouter(t, cfg, livebus.New(), service)
	basePath := "/workflow-definitions/" + definition.ID + "/versions/2"

	getReq := httptest.NewRequest(http.MethodGet, basePath, nil)
	authorize(getReq)
	getRes := httptest.NewRecorder()
	router.ServeHTTP(getRes, getReq)
	if getRes.Code != http.StatusOK || !strings.Contains(getRes.Body.String(), `"basedOnVersion":1`) {
		t.Fatalf("expected readable version ancestry, got status=%d body=%s", getRes.Code, getRes.Body.String())
	}

	publishReq := httptest.NewRequest(http.MethodPost, basePath+"/publish", strings.NewReader(`{"activate":false}`))
	publishReq.Header.Set("Content-Type", "application/json")
	authorize(publishReq)
	publishRes := httptest.NewRecorder()
	router.ServeHTTP(publishRes, publishReq)
	if publishRes.Code != http.StatusOK || !strings.Contains(publishRes.Body.String(), `"activeVersion":1`) {
		t.Fatalf("expected publish to leave v1 active, got status=%d body=%s", publishRes.Code, publishRes.Body.String())
	}

	startReq := httptest.NewRequest(http.MethodPost, "/workflow-definitions/"+definition.ID+"/start", strings.NewReader(`{"version":2,"input":{}}`))
	startReq.Header.Set("Content-Type", "application/json")
	authorize(startReq)
	startRes := httptest.NewRecorder()
	router.ServeHTTP(startRes, startReq)
	if startRes.Code != http.StatusCreated || !strings.Contains(startRes.Body.String(), `"definitionVersion":2`) {
		t.Fatalf("expected UI start to pin inactive published v2, got status=%d body=%s", startRes.Code, startRes.Body.String())
	}

	cfg.Webhook.AuthenticationMode = "audit"
	extRouter, err := NewExtRouter(cfg, service, nil)
	if err != nil {
		t.Fatalf("NewExtRouter returned error: %v", err)
	}
	webhookReq := httptest.NewRequest(http.MethodPost, "/webhook/"+definition.ID+"/start?version=2", strings.NewReader(`{}`))
	webhookReq.Header.Set("Content-Type", "application/json")
	webhookRes := httptest.NewRecorder()
	extRouter.ServeHTTP(webhookRes, webhookReq)
	if webhookRes.Code != http.StatusCreated || !strings.Contains(webhookRes.Body.String(), `"definitionVersion":2`) {
		t.Fatalf("expected webhook start to pin inactive published v2, got status=%d body=%s", webhookRes.Code, webhookRes.Body.String())
	}

	activateReq := httptest.NewRequest(http.MethodPost, basePath+"/activate", nil)
	authorize(activateReq)
	activateRes := httptest.NewRecorder()
	router.ServeHTTP(activateRes, activateReq)
	if activateRes.Code != http.StatusOK || !strings.Contains(activateRes.Body.String(), `"activeVersion":2`) {
		t.Fatalf("expected explicit activation of v2, got status=%d body=%s", activateRes.Code, activateRes.Body.String())
	}
}
