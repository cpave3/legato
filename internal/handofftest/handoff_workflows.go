package handofftest

import (
	"os"
	"path/filepath"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// wireHandoffWorkflows gives the worker the workflows of
// WorkerOptions.HandoffWorkflows, as newHandoffWorker does: the files in a
// folder, a workflow service with the steps a handoff workflow runs, and a
// trigger coordinator the handoffs start their runs through.
func (w *Worker) wireHandoffWorkflows() {
	w.HandoffRuns = nil
	if len(w.opts.HandoffWorkflows) == 0 {
		return
	}
	dir := filepath.Join(w.Dir, "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		w.t.Fatal(err)
	}
	for name, body := range w.opts.HandoffWorkflows {
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(body), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
	runner := service.NewWorkflowAgentRunner(w.Agents, w.Store)
	runner.SetBus(w.Bus)
	executors := []service.WorkflowExecutor{
		service.NewHandoffAgentExecutor(runner, ""),
		service.NewTaskMoveExecutor(service.NewWorkflowTaskMover(w.Board, nil)),
		service.NewTaskNoteExecutor(w.Store),
	}
	workflows := service.NewWorkflowService(w.Store, executors)
	workflows.SetEventBus(w.Bus)
	discover := func() workflowengine.DiscoveryResult { return workflowengine.DiscoverPaths(dir) }
	workflows.SetDefinitions(discover)
	coordinator := service.NewWorkflowTriggerCoordinator(w.Store, workflows, discover)
	coordinator.SetEventBus(w.Bus)
	coordinator.SetClock(w.Clock.Now)
	workflows.SetHandoffWorker(w.Handoffs)
	w.Handoffs.SetWorkflows(coordinator)
	w.HandoffRuns = workflows
}
