package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// WorkflowDefinitions is every workflow in folders, then the built-ins.
func WorkflowDefinitions(folders []workflowengine.Folder) workflowengine.DiscoveryResult {
	return workflowengine.WithBuiltIns(workflowengine.DiscoverFolders(folders), service.BuiltInWorkflows()...)
}
func WorkflowRun(ctx context.Context, svc *service.WorkflowService, definition *workflowengine.Definition, inputs map[string]string, w io.Writer) error {
	view, err := svc.Start(ctx, definition, inputs)
	if err != nil {
		return err
	}
	broadcastWorkflowChanged(view.Run.ID, view.Run.CurrentStepID, "started")
	return json.NewEncoder(w).Encode(view)
}

// WorkflowWork reads whether runs need the operator (service.WorkEngine).
type WorkflowWork interface {
	RunWork(ctx context.Context, runIDs []string) (map[string]*service.RunWork, error)
}

// WorkflowRuns prints the runs. Which of them need the operator is the state
// engine's to say; none do where it cannot be read.
func WorkflowRuns(ctx context.Context, svc *service.WorkflowService, work WorkflowWork, status string, limit int, w io.Writer) error {
	runs, err := svc.ListRuns(ctx, store.WorkflowRunFilter{Status: status, Limit: limit})
	if err != nil {
		return err
	}
	ids := make([]string, len(runs))
	for i := range runs {
		ids[i] = runs[i].ID
	}
	shown := workflowWork(ctx, work, ids...)
	for i := range runs {
		shown[runs[i].ID].ShowRun(&runs[i])
	}
	return json.NewEncoder(w).Encode(runs)
}

// WorkflowShow prints a run, as WorkflowRuns has it.
func WorkflowShow(ctx context.Context, svc *service.WorkflowService, work WorkflowWork, runID string, w io.Writer) error {
	view, err := svc.Show(ctx, runID)
	if err != nil {
		return err
	}
	workflowWork(ctx, work, runID)[runID].ShowView(view)
	return json.NewEncoder(w).Encode(view)
}

func workflowWork(ctx context.Context, work WorkflowWork, runIDs ...string) map[string]*service.RunWork {
	if len(runIDs) == 0 {
		return nil
	}
	shown, err := work.RunWork(ctx, runIDs)
	// codeeval-ignore lost-errors/log-and-continue: the run is still shown, without which of its steps need the operator; stderr says so
	if err != nil {
		fmt.Fprintf(os.Stderr, "legato: which runs need you could not be read: %v\n", err)
	}
	return shown
}

// WorkflowStepHeldNotice tells an agent that its step is held.
const WorkflowStepHeldNotice = "legato: the outputs are recorded. The step goes on once your turn ends and the managed hooks that check it let it: end your turn now. If a hook sends you back, fix what it reports, push it, and end your turn again; complete the step again only when an output's value changes."

func WorkflowComplete(ctx context.Context, svc *service.WorkflowService, runID, stepID, attemptID string, values, artifacts map[string]string, w io.Writer) error {
	if runID == "" || stepID == "" || attemptID == "" {
		return fmt.Errorf("run, step, and attempt identity are required")
	}
	view, err := svc.Complete(ctx, runID, stepID, attemptID, values, artifacts)
	if err != nil {
		return err
	}
	// The step that completed, not the one the run moved on to; a held one
	// has not completed yet (LEG-727).
	kind := "completed_step"
	for _, attempt := range view.Attempts {
		if attempt.ID == attemptID && attempt.Held != nil {
			kind = "held_step"
			fmt.Fprintln(os.Stderr, WorkflowStepHeldNotice)
		}
	}
	broadcastWorkflowChanged(runID, stepID, kind)
	return json.NewEncoder(w).Encode(view)
}
func WorkflowFail(ctx context.Context, svc *service.WorkflowService, runID, stepID, attemptID, reason string, w io.Writer) error {
	view, err := svc.Fail(ctx, runID, stepID, attemptID, reason)
	if err != nil {
		return err
	}
	broadcastWorkflowChanged(runID, stepID, "failed_step")
	return json.NewEncoder(w).Encode(view)
}
func WorkflowTrigger(ctx context.Context, svc *service.WorkflowService, runID, stepID string, force bool, w io.Writer) error {
	view, err := svc.TriggerStep(ctx, runID, stepID, force)
	if err != nil {
		return err
	}
	broadcastWorkflowChanged(runID, stepID, "triggered")
	return json.NewEncoder(w).Encode(view)
}
func WorkflowRetry(ctx context.Context, svc *service.WorkflowService, runID, stepID string, force bool, w io.Writer) error {
	view, err := svc.Retry(ctx, runID, stepID, force)
	if err != nil {
		return err
	}
	broadcastWorkflowChanged(runID, stepID, "retried")
	return json.NewEncoder(w).Encode(view)
}
func WorkflowCancel(ctx context.Context, svc *service.WorkflowService, runID string, w io.Writer) error {
	view, err := svc.Cancel(ctx, runID, "cancelled by user")
	if err != nil {
		return err
	}
	broadcastWorkflowChanged(runID, view.Run.CurrentStepID, "cancelled")
	return json.NewEncoder(w).Encode(view)
}
func broadcastWorkflowChanged(runID, stepID, kind string) {
	ipc.Broadcast(ipc.Message{Type: "workflow_changed", WorkflowRunID: runID, WorkflowStepID: stepID, Kind: kind})
}
