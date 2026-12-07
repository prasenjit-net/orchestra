package workflow

// Regression tests for defects recorded in design/reviews/2026-12-07-code-review.md.

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/prasenjit-net/orchestra/internal/config"
)

func newRegressionTestService(t *testing.T) *Service {
	t.Helper()
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	service, err := NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	t.Cleanup(func() { _ = service.Close() })
	return service
}

func runUntilIdle(t *testing.T, service *Service, maxPasses int) {
	t.Helper()
	for i := 0; i < maxPasses; i++ {
		processed, err := service.RunOnce(context.Background())
		if err != nil {
			t.Fatalf("RunOnce returned error: %v", err)
		}
		if !processed {
			return
		}
	}
	t.Fatalf("worker still had work after %d passes", maxPasses)
}

// R-01: a signal wait whose timeout has passed must fail its own run and must
// not block other runs from being claimed.
func TestTimedOutSignalWaitFailsWithoutStallingQueue(t *testing.T) {
	ctx := context.Background()
	service := newRegressionTestService(t)

	waitDefinition, err := service.CreateDefinition(ctx, CreateDefinitionInput{
		Name: "Timed wait",
		Steps: []StepDefinition{
			{Name: "wait", Activity: "wait-signal", Input: []byte(`{"signal":"go","timeoutSeconds":1}`)},
		},
	})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	waitRun, err := service.StartWorkflow(ctx, waitDefinition.ID)
	if err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}
	runUntilIdle(t, service, 5)

	time.Sleep(1100 * time.Millisecond)

	noopDefinition, err := service.CreateDefinition(ctx, CreateDefinitionInput{
		Name:  "Unrelated",
		Steps: []StepDefinition{{Name: "work", Activity: "noop"}},
	})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	noopRun, err := service.StartWorkflow(ctx, noopDefinition.ID)
	if err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}
	runUntilIdle(t, service, 10)

	timedOut, err := service.GetWorkflow(ctx, waitRun.ID)
	if err != nil {
		t.Fatalf("GetWorkflow returned error: %v", err)
	}
	if timedOut.Status != StatusFailed {
		t.Fatalf("expected timed-out wait run to be %q, got %q", StatusFailed, timedOut.Status)
	}
	unrelated, err := service.GetWorkflow(ctx, noopRun.ID)
	if err != nil {
		t.Fatalf("GetWorkflow returned error: %v", err)
	}
	if unrelated.Status != StatusCompleted {
		t.Fatalf("expected unrelated run to be %q, got %q", StatusCompleted, unrelated.Status)
	}
}
