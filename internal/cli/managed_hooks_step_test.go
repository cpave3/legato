package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// The held-step seam (LEG-727): an agent completes its workflow step in a
// turn whose Stop its managed stop hooks may block. The agent's completion
// (record-only, as from its pane), its state hooks and the runner's reports
// go through the real handlers and SQLite; a host's WorkflowService moves
// the run on.

// stepRunner gives every step the hold agent's session.
type stepRunner struct{ a *holdAgent }

func (r stepRunner) SpawnWorkflowAgent(ctx context.Context, _, _ string, _ service.AgentSpawnOptions) (*store.AgentSession, error) {
	return r.a.s.GetAgentSessionByTaskID(ctx, "abc123")
}
func (stepRunner) KillAgent(context.Context, string) error                              { return nil }
func (stepRunner) FinishWorkflowAgent(context.Context, store.WorkflowStepAttempt) error { return nil }
func (stepRunner) PromptAgent(context.Context, string, string) error                    { return nil }

type heldRun struct {
	*holdAgent
	host, pane *service.WorkflowService
	runID      string
	workDir    string
}

const heldWorkflow = `
schema_version: 2
name: held
title: Held
steps:
 - id: build
   title: Build
   type: agent.run
   with: {prompt: Build it, keep: true}
   outputs:
     pr_number: {type: integer}
     report: {type: file, path: report.md}
 - {id: next, title: Next, type: agent.run, start: manual, with: {prompt: Next}}
`

// newHeldRun is a run at work on its build step, whose agent has the stop
// hooks named and has reported its canary.
func newHeldRun(t *testing.T, file string, stopHooks ...string) *heldRun {
	t.Helper()
	return newHeldRunStarted(t, file, func(a *holdAgent) { a.hook(holdPromptPayload) }, stopHooks...)
}

// newHeldRunStarted is newHeldRun whose agent's turn start begins.
func newHeldRunStarted(t *testing.T, file string, begin func(*holdAgent), stopHooks ...string) *heldRun {
	t.Helper()
	a := newHoldAgent(t, stopHooks...)
	ctx := context.Background()
	if _, err := call(a.h, a.token, cli.ManagedHooksOp, cli.ManagedHooksReport{Event: "canary", Runs: []cli.ManagedHookRun{{Event: "canary", Outcome: cli.ManagedHookCanary}}}); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	newService := func() *service.WorkflowService {
		return service.NewWorkflowServiceWithOutputs(a.s, []service.WorkflowExecutor{service.NewAgentRunExecutor(stepRunner{a})}, data)
	}
	run := &heldRun{holdAgent: a, host: newService(), pane: newService(), workDir: t.TempDir()}
	run.pane.SetRecordOnly()
	definition, err := workflowengine.Parse("held.yaml", []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	begin(a)
	view, err := run.host.Start(ctx, definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	run.runID = view.Run.ID
	a.s.DB().MustExec(`UPDATE workflow_step_attempts SET working_dir = ?`, run.workDir)
	return run
}

func (r *heldRun) write(text string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.workDir, "report.md"), []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *heldRun) show() *store.WorkflowRunView {
	r.t.Helper()
	view, err := r.host.Show(context.Background(), r.runID)
	if err != nil {
		r.t.Fatal(err)
	}
	return view
}

// complete is `legato workflow step complete` in the agent's pane.
func (r *heldRun) complete(pr string) {
	r.t.Helper()
	if _, err := r.pane.Complete(context.Background(), r.runID, "build", r.show().Attempts[0].ID,
		map[string]string{"pr_number": pr}, map[string]string{"report": "report.md"}); err != nil {
		r.t.Fatal(err)
	}
}

// tick is what a host does on an agent's change and at each reconcile.
func (r *heldRun) tick() {
	r.t.Helper()
	ctx := context.Background()
	if err := r.host.CheckAgentWaits(ctx); err != nil {
		r.t.Fatal(err)
	}
	if err := r.host.ReleaseHeldSteps(ctx); err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.host.AdvanceDue(ctx); err != nil {
		r.t.Fatal(err)
	}
}

// wantSteps checks the build and next steps' statuses after a tick.
func (r *heldRun) wantSteps(when, build, next string) *store.WorkflowRunView {
	r.t.Helper()
	r.tick()
	view := r.show()
	if view.Steps[0].Status != build || view.Steps[1].Status != next {
		r.t.Fatalf("%s: build %s, next %s; want %s, %s", when, view.Steps[0].Status, view.Steps[1].Status, build, next)
	}
	return view
}

// outputs are the build step's, with the text of its report.
func (r *heldRun) outputs(view *store.WorkflowRunView) (pr float64, report string) {
	r.t.Helper()
	var out struct {
		PR     float64 `json:"pr_number"`
		Report struct {
			Path string `json:"path"`
		} `json:"report"`
	}
	if err := json.Unmarshal([]byte(view.Steps[0].OutputsJSON), &out); err != nil {
		r.t.Fatal(err)
	}
	data, err := os.ReadFile(out.Report.Path)
	if err != nil {
		r.t.Fatal(err)
	}
	return out.PR, string(data)
}

func TestACompletedStepIsHeldUntilTheAgentsStopGoesThrough(t *testing.T) {
	t.Parallel()
	r := newHeldRun(t, heldWorkflow, "codeeval")
	r.write("first")
	r.complete("41")
	view := r.wantSteps("completed, turn still going", "waiting_agent", "pending")
	if held := view.Attempts[0].Held; held == nil || held.Signal != "complete" || held.Checking != "" || view.Attempts[0].NeedsAttention {
		t.Fatalf("attempt = %+v, held %+v; want it held, needing nobody", view.Attempts[0], held)
	}

	r.hook(stopPayload(1))
	view = r.wantSteps("gate running", "waiting_agent", "pending")
	if held := view.Attempts[0].Held; held == nil || held.Checking != "checking codeeval" {
		t.Fatalf("held = %+v, want it checking codeeval", held)
	}
	r.runner(stopPayload(1), cli.ManagedHookBlock)
	view = r.wantSteps("blocked", "waiting_agent", "pending")
	if held := view.Attempts[0].Held; held == nil || held.Checking != "" || view.Attempts[0].NeedsAttention {
		t.Fatalf("blocked attempt = %+v, held %+v", view.Attempts[0], held)
	}

	// The agent fixes what the gate found: its report changes, and its pull
	// request gets more commits.
	r.write("fixed")
	r.hook(stopPayload(2))
	r.wantSteps("second gate running", "waiting_agent", "pending")
	r.runner(stopPayload(2), cli.ManagedHookPass)
	view = r.wantSteps("passed", "succeeded", "waiting_manual")
	if pr, report := r.outputs(view); pr != 41 || report != "fixed" {
		t.Fatalf("outputs = %v, %q; want pull request 41 and the fixed report", pr, report)
	}
	if view.Attempts[0].Held != nil {
		t.Fatalf("a succeeded attempt is held: %+v", view.Attempts[0].Held)
	}
	if err := func() error {
		_, err := r.pane.Complete(context.Background(), r.runID, "build", view.Attempts[0].ID, map[string]string{"pr_number": "1"}, nil)
		return err
	}(); !errors.Is(err, store.ErrWorkflowStateConflict) {
		t.Fatalf("completing a succeeded step: %v", err)
	}
}

func TestAHeldStepCompletedAgainTakesTheNewOutputs(t *testing.T) {
	t.Parallel()
	r := newHeldRun(t, heldWorkflow, "codeeval")
	r.write("first")
	r.complete("41")
	r.hook(stopPayload(1))
	r.runner(stopPayload(1), cli.ManagedHookBlock)
	r.write("second")
	r.complete("42")
	r.hook(stopPayload(2))
	r.runner(stopPayload(2), cli.ManagedHookPass)
	view := r.wantSteps("passed", "succeeded", "waiting_manual")
	if pr, report := r.outputs(view); pr != 42 || report != "second" {
		t.Fatalf("outputs = %v, %q", pr, report)
	}
}

// A completion refused while the step is held leaves the one accepted before
// as it was, whatever is wrong with it.
func TestARefusedCompletionLeavesTheHeldOutputs(t *testing.T) {
	t.Parallel()
	for name, args := range map[string]struct{ values, artifacts map[string]string }{
		"a malformed value":   {map[string]string{"pr_number": "not-an-integer"}, map[string]string{"report": "report.md"}},
		"an undeclared value": {map[string]string{"pr_number": "42", "other": "x"}, map[string]string{"report": "report.md"}},
		"another path":        {map[string]string{"pr_number": "42"}, map[string]string{"report": "other.md"}},
		"an undeclared file":  {map[string]string{"pr_number": "42"}, map[string]string{"report": "report.md", "extra": "report.md"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newHeldRun(t, heldWorkflow, "codeeval")
			r.write("first")
			r.complete("41")
			if err := os.WriteFile(filepath.Join(r.workDir, "other.md"), []byte("other"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := r.pane.Complete(context.Background(), r.runID, "build", r.show().Attempts[0].ID, args.values, args.artifacts); err == nil {
				t.Fatal("the completion was accepted")
			}
			// The kept copy is all there is of the report.
			if err := os.Remove(filepath.Join(r.workDir, "report.md")); err != nil {
				t.Fatal(err)
			}
			r.hook(stopPayload(1))
			r.runner(stopPayload(1), cli.ManagedHookPass)
			view := r.wantSteps("passed", "succeeded", "waiting_manual")
			if pr, report := r.outputs(view); pr != 41 || report != "first" {
				t.Fatalf("outputs = %v, %q; want those accepted first", pr, report)
			}
		})
	}
}

func TestAHeldStepGoesOnWhenTheGateFailsOpen(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(r *heldRun){
		"capped":  func(r *heldRun) { r.hook(stopPayload(1)); r.runner(stopPayload(1), cli.ManagedHookCapped) },
		"failed":  func(r *heldRun) { r.hook(stopPayload(1)); r.runner(stopPayload(1), cli.ManagedHookFailed) },
		"timeout": func(r *heldRun) { r.runner(stopPayload(1), cli.ManagedHookTimeout); r.hook(stopPayload(1)) },
		"unreported": func(r *heldRun) {
			r.hook(stopPayload(1))
			if n, err := cli.SweepPendingStops(context.Background(), r.s, time.Now().Add(time.Hour), nil, nil); err != nil || n != 1 {
				r.t.Fatalf("swept %d, %v", n, err)
			}
		},
		"an API error": func(r *heldRun) {
			r.hook(`{"hook_event_name":"StopFailure","session_id":"s","transcript_path":"/t","error":"overloaded"}`)
		},
		"the agent ended": func(r *heldRun) {
			if err := r.s.UpdateAgentSessionStatusInSlot(context.Background(), "abc123", "main", "dead"); err != nil {
				r.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newHeldRun(t, heldWorkflow, "codeeval")
			r.write("done")
			r.complete("41")
			r.wantSteps("completed", "waiting_agent", "pending")
			end(r)
			r.wantSteps(name, "succeeded", "waiting_manual")
		})
	}
}

func TestAStepIsNotHeldWithoutStopHooksThatRun(t *testing.T) {
	t.Parallel()
	t.Run("no stop hook", func(t *testing.T) {
		t.Parallel()
		r := newHeldRun(t, heldWorkflow)
		r.write("done")
		r.complete("41")
		r.wantSteps("completed", "succeeded", "waiting_manual")
	})
	t.Run("its hooks never ran (disableAllHooks)", func(t *testing.T) {
		t.Parallel()
		r := newHeldRun(t, heldWorkflow, "codeeval")
		r.s.DB().MustExec(`DELETE FROM managed_hook_runs`)
		r.write("done")
		r.complete("41")
		r.wantSteps("completed", "succeeded", "waiting_manual")
	})
}

func TestAHeldStepsTimeoutReleasesIt(t *testing.T) {
	t.Parallel()
	r := newHeldRun(t, heldWorkflow, "codeeval")
	r.write("done")
	r.complete("41")
	ctx := context.Background()
	if err := r.s.SetWorkflowStepDeadline(ctx, r.runID, "build", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.host.SweepTimeouts(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	r.wantSteps("timed out while held", "succeeded", "waiting_manual")
}

// A Finished report is a signal too: wait_for: [finished] is held as
// complete is, and a Finished seen only after the Stop went through is not.
func TestAFinishedReportIsHeldUntilTheStopGoesThrough(t *testing.T) {
	t.Parallel()
	const finishing = `
schema_version: 2
name: held
title: Held
steps:
 - {id: build, title: Build, type: agent.run, with: {prompt: Build it, keep: true}, wait_for: [finished]}
 - {id: next, title: Next, type: agent.run, start: manual, with: {prompt: Next}}
`
	finish := func(r *heldRun) {
		session, err := r.s.GetAgentSessionByTaskID(context.Background(), "abc123")
		if err != nil {
			r.t.Fatal(err)
		}
		if _, err := service.NewWorkStageService(r.s, nil).Report(context.Background(), service.SessionPlace(*session), session.ExecutionID, "finished", "done"); err != nil {
			r.t.Fatal(err)
		}
	}
	r := newHeldRun(t, finishing, "codeeval")
	finish(r)
	r.wantSteps("finished, turn still going", "waiting_agent", "pending")
	r.hook(stopPayload(1))
	r.runner(stopPayload(1), cli.ManagedHookBlock)
	r.wantSteps("blocked", "waiting_agent", "pending")
	r.hook(stopPayload(2))
	r.runner(stopPayload(2), cli.ManagedHookPass)
	r.wantSteps("passed", "succeeded", "waiting_manual")

	late := newHeldRun(t, finishing, "codeeval")
	finish(late)
	late.hook(stopPayload(1))
	late.runner(stopPayload(1), cli.ManagedHookPass)
	late.wantSteps("a host that looks only after the stop", "succeeded", "waiting_manual")
}
