package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

type fakeWorkflowAttentionSource struct {
	runs         []store.WorkflowRun
	view         *store.WorkflowRunView
	showErr      error
	triggerCalls int
	retryCalls   int
	promptCalls  int
	forced       bool
}

func (f *fakeWorkflowAttentionSource) ListRuns(context.Context, store.WorkflowRunFilter) ([]store.WorkflowRun, error) {
	return f.runs, nil
}
func (f *fakeWorkflowAttentionSource) StepAction(context.Context, string, string, string, string) (*store.WorkflowRunView, error) {
	return nil, nil
}
func (f *fakeWorkflowAttentionSource) ResumeAgent(context.Context, string, string) (MacroStartResult, error) {
	return MacroStartResult{}, nil
}
func (f *fakeWorkflowAttentionSource) Show(context.Context, string) (*store.WorkflowRunView, error) {
	return f.view, f.showErr
}
func (f *fakeWorkflowAttentionSource) TriggerStep(_ context.Context, _, _ string, force bool) (*store.WorkflowRunView, error) {
	f.triggerCalls, f.forced = f.triggerCalls+1, force
	return f.view, nil
}
func (f *fakeWorkflowAttentionSource) Retry(context.Context, string, string, bool) (*store.WorkflowRunView, error) {
	f.retryCalls++
	return f.view, nil
}
func (f *fakeWorkflowAttentionSource) PromptStep(context.Context, string, string) (*store.WorkflowRunView, error) {
	f.promptCalls++
	return f.view, nil
}

// Trigger asks to be confirmed, and that is all it means: never force, which
// deletes a worktree with its changes and which any other step refuses.
func TestTriggerOfAnAttentionItemIsNeverForced(t *testing.T) {
	t.Parallel()
	fake := &fakeWorkflowAttentionSource{
		runs: []store.WorkflowRun{{ID: "wr-1", Status: "waiting", CurrentStepID: "clean", NeedsAttention: true}},
		view: &store.WorkflowRunView{Steps: []store.WorkflowStep{{RunID: "wr-1", Path: "clean", StepID: "clean", Status: "waiting_manual", Title: "Clean up", ExecutorType: "worktree.remove"}}},
	}
	adapter := NewWorkflowAttentionAdapter(fake)
	items, err := adapter.Snapshot(t.Context())
	if err != nil || len(items) != 1 {
		t.Fatalf("items %+v, %v", items, err)
	}
	if trigger := items[0].Actions[1]; trigger.ID != "trigger" || !trigger.RequiresConfirm || trigger.Confirmation == "" {
		t.Errorf("a removal's trigger %+v asks nothing first", trigger)
	}
	if err := adapter.Execute(t.Context(), AttentionActionRequest{SourceKey: "wr-1:clean", ActionID: "trigger", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	if fake.triggerCalls != 1 || fake.forced {
		t.Errorf("triggered %d times, forced %v", fake.triggerCalls, fake.forced)
	}
}
