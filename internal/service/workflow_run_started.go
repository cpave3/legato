package service

import (
	"context"
	"slices"

	"github.com/cpave3/legato/internal/engine/store"
)

// The run-started hook (LEG-913): told of each run this process's workflow
// service records, after the run is written and before its first step
// starts, so what a listener takes (an eval's reference snapshots) is what
// was true before the run did anything. A listener runs in the starting
// process and holds the start up while it runs, so it must be bounded.

// WorkflowRunStartedListener is told of each run as it starts.
type WorkflowRunStartedListener interface {
	RunStarted(ctx context.Context, run store.WorkflowRun)
}

// OnRunStarted subscribes listener to every run's start.
func (s *WorkflowService) OnRunStarted(listener WorkflowRunStartedListener) {
	s.startedMu.Lock()
	defer s.startedMu.Unlock()
	s.startedListeners = append(s.startedListeners, listener)
}

func (s *WorkflowService) tellRunStarted(ctx context.Context, run store.WorkflowRun) {
	s.startedMu.Lock()
	listeners := slices.Clone(s.startedListeners)
	s.startedMu.Unlock()
	for _, listener := range listeners {
		listener.RunStarted(ctx, run)
	}
}
