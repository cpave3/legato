package service

import (
	"context"
	"maps"
	"slices"

	"github.com/cpave3/legato/internal/engine/store"
)

// The run-created hook (LEG-919): a listener is told of each top-level run
// this process's workflow service starts, after the run is recorded and
// before its first step starts. It is where work that must happen before a
// run starts is queued (a shadow trial for a primary; LEG-922's engram
// copy). A listener never fails the run: what it cannot do it records.
// A child run (workflow.run) is not told.

// WorkflowRunCreated is a run just recorded: the run, and the raw inputs it
// was started with (a trigger's values, as the trigger resolved them).
type WorkflowRunCreated struct {
	Run       store.WorkflowRun
	RawInputs map[string]string
}

// WorkflowRunCreatedListener hears each top-level run start.
type WorkflowRunCreatedListener interface {
	RunCreated(ctx context.Context, created WorkflowRunCreated)
}

// OnRunCreated subscribes listener to each top-level run's start.
func (s *WorkflowService) OnRunCreated(listener WorkflowRunCreatedListener) {
	s.createdMu.Lock()
	defer s.createdMu.Unlock()
	s.createdListeners = append(s.createdListeners, listener)
}

// runCreated tells the listeners of a run just recorded.
func (s *WorkflowService) runCreated(ctx context.Context, runID string, rawInputs map[string]string) {
	s.createdMu.Lock()
	listeners := slices.Clone(s.createdListeners)
	s.createdMu.Unlock()
	if len(listeners) == 0 {
		return
	}
	view, err := s.store.GetWorkflowRun(ctx, runID)
	if err != nil {
		return
	}
	for _, listener := range listeners {
		listener.RunCreated(ctx, WorkflowRunCreated{Run: view.Run, RawInputs: maps.Clone(rawInputs)})
	}
}
