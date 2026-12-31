package service

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// LEG-1134: switching the agent a workflow step waits on mid-step. The old
// agent ran out of its quota with unpublished work in its checkout; the
// replacement is a fresh session of another tool, bound to the same attempt
// and its completion contract before it can start work, in the same
// checkout, which keeps its branch, commits and uncommitted files.

// switchTool is an agent tool a test stands in for: it captures the
// environment and the assignment its launch was given.
type switchTool struct {
	name        string
	envs        []map[string]string
	assignments []string
	validateErr error
	models      []string
}

func (f *switchTool) Name() string                { return f.name }
func (f *switchTool) InstallHooks(string) error   { return nil }
func (f *switchTool) UninstallHooks(string) error { return nil }
func (f *switchTool) EnvVars(taskID, _ string) map[string]string {
	return map[string]string{"LEGATO_TASK_ID": taskID}
}
func (f *switchTool) LaunchCommand(env map[string]string, brief, model, tier string) string {
	f.envs = append(f.envs, env)
	if model != "" {
		f.models = append(f.models, model)
	}
	if path := env["LEGATO_BRIEF_FILE"]; path != "" {
		if data, err := os.ReadFile(path); err == nil {
			f.assignments = append(f.assignments, string(data))
		}
	}
	cmd := f.name + "-run"
	if model != "" {
		cmd += " --model " + model
	}
	return cmd
}
func (f *switchTool) ValidateLaunch(context.Context, string, []string) error { return f.validateErr }

// switchCheckout makes a Git repository as a job clone is: a pushed base
// with origin/HEAD, work committed on top of it and uncommitted files.
func switchCheckout(t *testing.T) string {
	t.Helper()
	dir := gitRepo(t)
	git := func(args ...string) {
		t.Helper()
		args = append([]string{"-c", "user.email=t@legato", "-c", "user.name=t", "-C", dir}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	bare := filepath.Join(t.TempDir(), "origin.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", bare).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v: %s", err, out)
	}
	git("checkout", "-q", "-b", "legato/wf-1-work")
	if err := os.WriteFile(filepath.Join(dir, "committed.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "start the work")
	git("remote", "add", "origin", bare)
	git("push", "-q", "origin", "legato/wf-1-work")
	if out, err := exec.Command("git", "-C", bare, "symbolic-ref", "HEAD", "refs/heads/legato/wf-1-work").CombinedOutput(); err != nil {
		t.Fatalf("setting the bare HEAD: %v: %s", err, out)
	}
	git("remote", "set-head", "origin", "--auto")
	// The work the old agent leaves unpublished: a commit and dirty files.
	if err := os.WriteFile(filepath.Join(dir, "committed.txt"), []byte("base\nplus an uncommitted line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("untracked note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "committed.txt")
	git("commit", "-q", "-m", "the old agent's unpushed work")
	if err := os.WriteFile(filepath.Join(dir, "committed.txt"), []byte("base\nplus an uncommitted line\nand more\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

type switchFixture struct {
	agents    AgentService
	store     *store.Store
	tmux      *mockTmux
	workflows *WorkflowService
	antigravity,
	chimera,
	glimmer *switchTool
	checkout string
}

const switchWorkflow = `
schema_version: 2
name: ship
title: Ship
inputs:
  dir: {type: string, required: true}
steps:
 - id: build
   title: Build
   type: agent.run
   with:
     prompt: Write the fixture generator and its test
     agent: antigravity
     working_dir: "${{ workflow.inputs.dir }}"
 - {id: decide, title: Decide, type: gate, with: {title: "Ship it?"}}
`

func newSwitchFixture(t *testing.T) *switchFixture {
	t.Helper()
	agents, s, mt := newTestAgentService(t)
	f := &switchFixture{store: s, tmux: mt, checkout: switchCheckout(t)}
	f.antigravity, f.chimera, f.glimmer = &switchTool{name: "antigravity"}, &switchTool{name: "chimera"}, &switchTool{name: "glimmer"}
	adapters := map[string]AIToolAdapter{
		"antigravity": f.antigravity,
		"chimera":     f.chimera,
		"glimmer":     f.glimmer,
	}
	agents = NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: f.antigravity, Adapters: adapters})
	f.agents = agents
	runner := NewWorkflowAgentRunner(agents, s)
	run := NewAgentRunExecutor(runner, "/opt/legato current/legato")
	f.workflows = NewWorkflowService(s, []WorkflowExecutor{run})
	f.workflows.SetAgentKinds([]string{"antigravity", "chimera", "glimmer"})
	return f
}

func (f *switchFixture) start(t *testing.T) *store.WorkflowRunView {
	t.Helper()
	def, err := workflowengine.Parse("ship.yaml", []byte(switchWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.workflows.Start(context.Background(), def, map[string]string{"dir": f.checkout})
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func (f *switchFixture) attemptOf(t *testing.T, view *store.WorkflowRunView, path string) store.WorkflowStepAttempt {
	t.Helper()
	for _, attempt := range view.Attempts {
		if attempt.Path == path {
			return attempt
		}
	}
	t.Fatalf("no attempt for %s", path)
	return store.WorkflowStepAttempt{}
}

// runOutOfQuota stands the old agent as quota-limited: its turn ended in an
// error and it cannot go on.
func (f *switchFixture) runOutOfQuota(t *testing.T, taskID string) {
	t.Helper()
	if err := f.agents.SetAgentActivity(context.Background(), taskID, store.ActivityError, f.checkout); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchingAQuotaLimitedAgentKeepsTheCheckoutAndBindsTheSameAttempt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	attempt := f.attemptOf(t, view, "build")
	if attempt.Status != "waiting_agent" {
		t.Fatalf("attempt = %+v", attempt)
	}
	taskID := view.Run.TaskID

	old, err := f.store.GetAgentSessionByTaskID(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if old.AgentKind != "antigravity" {
		t.Fatalf("the old agent is %s", old.AgentKind)
	}
	// The clone the old agent works in, as Legato records it.
	cloneID, err := f.store.CreateJobClone(ctx, store.JobClone{ExecutionID: old.ExecutionID, TaskID: taskID, Repo: "acme/widget", Branch: "legato/wf-1-work", Path: f.checkout})
	if err != nil {
		t.Fatal(err)
	}
	f.runOutOfQuota(t, taskID)

	switched, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", SwitchAgentRequest{Tool: "chimera", Model: "manticore/glm-go", RequestedBy: "cameron"})
	if err != nil {
		t.Fatal(err)
	}
	if switched.Run.Status != "running" || switched.Run.CurrentStepID != "build" {
		t.Fatalf("run = %s at %s", switched.Run.Status, switched.Run.CurrentStepID)
	}

	// The same attempt, now waiting on the replacement.
	newAttempt := f.attemptOf(t, switched, "build")
	if newAttempt.ID != attempt.ID || newAttempt.AttemptNumber != attempt.AttemptNumber {
		t.Fatalf("attempt changed: %+v was %+v", newAttempt, attempt)
	}
	if newAttempt.Status != "waiting_agent" || newAttempt.AgentKind != "chimera" {
		t.Fatalf("attempt = %+v", newAttempt)
	}
	if newAttempt.AgentSessionID == nil || *newAttempt.AgentSessionID == old.ID {
		t.Fatalf("attempt's session = %v", newAttempt.AgentSessionID)
	}
	// The wait follows the new agent.
	var step store.WorkflowStep
	for _, row := range switched.Steps {
		if row.Path == "build" {
			step = row
		}
	}
	if step.Status != "waiting_agent" || step.WaitSessionID == nil || *step.WaitSessionID != *newAttempt.AgentSessionID {
		t.Fatalf("step = %+v (wait session %v)", step, step.WaitSessionID)
	}

	// The old agent is gone; the replacement runs in its place, in the same
	// slot and the same checkout.
	now, err := f.store.GetAgentSessionByTaskID(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if now.ID != *newAttempt.AgentSessionID || now.AgentKind != "chimera" || now.TmuxSession != old.TmuxSession {
		t.Fatalf("the replacement = %+v", now)
	}
	if now.WorkingDir != f.checkout || now.Slot != old.Slot || now.ExecutionID == old.ExecutionID {
		t.Fatalf("the replacement works in %+v", now)
	}
	if now.WorkflowRunID != view.Run.ID || now.ExecutionKind != store.ExecutionWorkflowAgent {
		t.Fatalf("the replacement is not the workflow's: %+v", now)
	}
	// The old execution is kept, ended.
	oldExecution, err := f.store.GetExecution(ctx, old.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if oldExecution.Status != store.ExecutionCancelled {
		t.Fatalf("the old execution = %s", oldExecution.Status)
	}

	// The replacement's assignment: the original prompt, the takeover note,
	// and the completion contract of the same attempt.
	if len(f.chimera.assignments) != 1 {
		t.Fatalf("the replacement got %d assignments", len(f.chimera.assignments))
	}
	assignment := f.chimera.assignments[0]
	for _, want := range []string{
		"Write the fixture generator and its test",
		"## Taking over from antigravity",
		"branch legato/wf-1-work",
		"1 commit(s) since the base",
		"2 uncommitted file(s)",
		"Workflow task ID: " + taskID,
		"Run ID: " + view.Run.ID,
		"Attempt ID: " + attempt.ID,
		"'/opt/legato current/legato' workflow step complete",
	} {
		if !strings.Contains(assignment, want) {
			t.Errorf("the assignment lacks %q:\n%s", want, assignment)
		}
	}
	if strings.Contains(assignment, "--attempt") {
		t.Errorf("a run-owned agent's environment names the step; its contract names no flags:\n%s", assignment)
	}
	if len(f.chimera.models) != 1 || f.chimera.models[0] != "manticore/glm-go" {
		t.Fatalf("the replacement's model = %v", f.chimera.models)
	}

	// The checkout is untouched: branch, commits, dirty files.
	for _, want := range []string{"base\nplus an uncommitted line\nand more\n", "untracked note\n"} {
		data, err := os.ReadFile(filepath.Join(f.checkout, map[bool]string{true: "notes.md", false: "committed.txt"}[want == "untracked note\n"]))
		if err != nil || string(data) != want {
			t.Fatalf("the checkout changed: %q = %q, %v", want, data, err)
		}
	}
	clone, err := f.store.JobCloneByPath(ctx, f.checkout)
	if err != nil || clone.ID != cloneID || clone.ExecutionID != old.ExecutionID {
		t.Fatalf("the clone = %+v (%v); want %d of %s", clone, err, cloneID, old.ExecutionID)
	}

	// Provenance: the switch row.
	rows, err := f.store.ListWorkflowAgentSwitches(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].FromAgent != "antigravity" || rows[0].ToAgent != "chimera" ||
		rows[0].Model != "manticore/glm-go" || rows[0].State != store.WorkflowSwitchDone || rows[0].RequestedBy != "cameron" {
		t.Fatalf("switch rows = %+v", rows)
	}
}

func TestTheReplacementCompletesTheSameAssignmentOnceAndTheRunGoesOn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	attempt := f.attemptOf(t, view, "build")
	f.runOutOfQuota(t, view.Run.TaskID)

	if _, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", SwitchAgentRequest{Tool: "glimmer"}); err != nil {
		t.Fatal(err)
	}

	// The replacement completes the step from its own pane: the run moves to
	// the next step, once.
	done, err := f.workflows.Complete(ctx, view.Run.ID, "build", attempt.ID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if done.Run.CurrentStepID != "decide" {
		t.Fatalf("run went to %s, want the decide gate", done.Run.CurrentStepID)
	}
	for _, step := range done.Steps {
		if step.Path == "decide" && step.Status != WorkflowStepWaiting {
			t.Fatalf("the gate after the switch = %s, want it waiting on its choice", step.Status)
		}
	}
	if _, err := f.workflows.Complete(ctx, view.Run.ID, "build", attempt.ID, nil, nil); !errors.Is(err, store.ErrWorkflowStateConflict) {
		t.Fatalf("a second completion = %v, want a conflict", err)
	}

	// The switch row is provenance of the attempt, which shows the tool that
	// finished it.
	rows, err := f.store.ListWorkflowAgentSwitches(ctx, view.Run.ID)
	if err != nil || len(rows) != 1 || rows[0].State != store.WorkflowSwitchDone {
		t.Fatalf("switch rows = %+v (%v)", rows, err)
	}
}

func TestASwitchNeedsTheOperatorsConfirmWhileTheOldAgentWorks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	attempt := f.attemptOf(t, view, "build")

	if err := f.agents.SetAgentActivity(ctx, view.Run.TaskID, store.ActivityWorking, f.checkout); err != nil {
		t.Fatal(err)
	}
	_, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", SwitchAgentRequest{Tool: "chimera"})
	var refused *WorkflowSwitchError
	if !errors.As(err, &refused) || refused.Code != WorkflowSwitchAgentActive {
		t.Fatalf("SwitchStepAgent = %v, want agent_active", err)
	}
	// Nothing changed: the old agent still runs, the attempt still waits.
	if _, err := f.store.GetAgentSessionByTaskID(ctx, view.Run.TaskID); err != nil {
		t.Fatalf("the old agent was stopped: %v", err)
	}
	after, err := f.store.GetWorkflowRun(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range after.Attempts {
		if a.ID == attempt.ID && a.Status != "waiting_agent" {
			t.Fatalf("attempt = %+v", a)
		}
	}

	switched, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", SwitchAgentRequest{Tool: "chimera", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if now := f.attemptOf(t, switched, "build"); now.Status != "waiting_agent" || now.AgentKind != "chimera" {
		t.Fatalf("attempt = %+v", now)
	}
}

// The race the operator met by hand: the step completed while the switch was
// being asked for. The switch must refuse and leave the finished work alone.
func TestASwitchRefusesAStepThatNoLongerWaits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	attempt := f.attemptOf(t, view, "build")

	if _, err := f.workflows.Complete(ctx, view.Run.ID, "build", attempt.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", SwitchAgentRequest{Tool: "chimera"})
	var refused *WorkflowSwitchError
	if !errors.As(err, &refused) || refused.Code != WorkflowSwitchNotWaiting {
		t.Fatalf("SwitchStepAgent = %v, want step_not_waiting", err)
	}
	// No replacement was started, and nothing was recorded.
	if len(f.chimera.assignments) != 0 {
		t.Fatalf("the refused switch started a replacement: %q", f.chimera.assignments)
	}
	if rows, err := f.store.ListWorkflowAgentSwitches(ctx, view.Run.ID); err != nil || len(rows) != 0 {
		t.Fatalf("switch rows = %+v (%v)", rows, err)
	}
}

// A replacement that cannot start leaves the step recoverable: the attempt
// is suspended with its checkout intact, and the operator's next request
// finishes the switch on the same attempt.
func TestAFailedSwitchLeavesTheStepRecoverableAndIsFinishedByTheNextRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	attempt := f.attemptOf(t, view, "build")
	f.runOutOfQuota(t, view.Run.TaskID)

	// The replacement's launch fails once the switch has claimed the
	// attempt: the pane cannot be started.
	f.tmux.runInPaneErr = errors.New("tmux respawn-pane: no server")
	_, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", SwitchAgentRequest{Tool: "chimera"})
	var failed *WorkflowSwitchError
	if !errors.As(err, &failed) || failed.Code != WorkflowSwitchToolCannotStart {
		t.Fatalf("SwitchStepAgent = %v, want a typed failure", err)
	}

	// The attempt is suspended, saying why, with its checkout intact.
	suspended, err := f.store.GetWorkflowRun(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var row store.WorkflowStep
	for _, step := range suspended.Steps {
		if step.Path == "build" {
			row = step
		}
	}
	if row.Status != store.WorkflowSuspended || !strings.Contains(row.Error, "did not finish") {
		t.Fatalf("the step = %s: %q", row.Status, row.Error)
	}
	if data, err := os.ReadFile(filepath.Join(f.checkout, "notes.md")); err != nil || string(data) != "untracked note\n" {
		t.Fatalf("the checkout changed: %q, %v", data, err)
	}
	rows, err := f.store.ListWorkflowAgentSwitches(ctx, view.Run.ID)
	if err != nil || len(rows) != 1 || rows[0].State != store.WorkflowSwitchFailed {
		t.Fatalf("switch rows = %+v (%v)", rows, err)
	}

	// The next request finishes it: the same attempt runs the replacement.
	f.tmux.runInPaneErr = nil
	switched, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", SwitchAgentRequest{Tool: "chimera"})
	if err != nil {
		t.Fatal(err)
	}
	finished := f.attemptOf(t, switched, "build")
	if finished.ID != attempt.ID || finished.Status != "waiting_agent" || finished.AgentKind != "chimera" {
		t.Fatalf("the finished attempt = %+v", finished)
	}
	// Both switches are provenance now.
	rows, err = f.store.ListWorkflowAgentSwitches(ctx, view.Run.ID)
	if err != nil || len(rows) != 2 || rows[0].State != store.WorkflowSwitchFailed || rows[1].State != store.WorkflowSwitchDone {
		t.Fatalf("switch rows = %+v (%v)", rows, err)
	}
	// And the step completes on the same attempt.
	done, err := f.workflows.Complete(ctx, view.Run.ID, "build", attempt.ID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if done.Run.CurrentStepID != "decide" {
		t.Fatalf("the run went to %s", done.Run.CurrentStepID)
	}
}

// An open switch another Legato just claimed is not this operator's to
// finish; one a crashed Legato left is.
func TestAnOpenSwitchIsAnotherLegatosUntilItIsStale(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	attempt := f.attemptOf(t, view, "build")
	f.runOutOfQuota(t, view.Run.TaskID)

	// Stand a crash in the middle of a switch: the attempt suspended, the
	// old agent gone, the switch row still open, made a while ago.
	if err := f.store.SuspendWorkflowStep(ctx, view.Run.ID, "build", attempt.ID, WorkflowSwitchingReason(SwitchAgentRequest{Tool: "chimera"})); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.BeginWorkflowAgentSwitch(ctx, store.WorkflowAgentSwitch{
		RunID: view.Run.ID, Path: "build", AttemptID: attempt.ID,
		FromAgent: "antigravity", ToAgent: "chimera", CreatedAt: "2026-12-30 00:00:00",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.agents.KillAgent(withWorkflowStop(ctx), view.Run.TaskID); err != nil {
		t.Fatal(err)
	}

	// A stale open switch is finished by the next request.
	switched, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", SwitchAgentRequest{Tool: "chimera"})
	if err != nil {
		t.Fatal(err)
	}
	if finished := f.attemptOf(t, switched, "build"); finished.ID != attempt.ID || finished.Status != "waiting_agent" {
		t.Fatalf("the finished attempt = %+v", finished)
	}

	// A fresh open switch is another Legato's, and is refused.
	view2 := f.start(t)
	attempt2 := f.attemptOf(t, view2, "build")
	f.runOutOfQuota(t, view2.Run.TaskID)
	if err := f.store.SuspendWorkflowStep(ctx, view2.Run.ID, "build", attempt2.ID, WorkflowSwitchingReason(SwitchAgentRequest{Tool: "chimera"})); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.BeginWorkflowAgentSwitch(ctx, store.WorkflowAgentSwitch{
		RunID: view2.Run.ID, Path: "build", AttemptID: attempt2.ID,
		FromAgent: "antigravity", ToAgent: "chimera",
	}); err != nil {
		t.Fatal(err)
	}
	_, err = f.workflows.SwitchStepAgent(ctx, view2.Run.ID, "build", SwitchAgentRequest{Tool: "chimera"})
	var refused *WorkflowSwitchError
	if !errors.As(err, &refused) || refused.Code != WorkflowSwitchInProgress {
		t.Fatalf("SwitchStepAgent = %v, want switch_in_progress", err)
	}
}

// A step suspended by a crash, with no switch to finish, is not switchable:
// it is resumed or retried instead.
func TestASuspendedStepWithNoSwitchIsNotSwitchable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	attempt := f.attemptOf(t, view, "build")
	f.runOutOfQuota(t, view.Run.TaskID)
	if err := f.store.SuspendWorkflowStep(ctx, view.Run.ID, "build", attempt.ID, WorkflowSuspendedReason); err != nil {
		t.Fatal(err)
	}
	_, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", SwitchAgentRequest{Tool: "chimera"})
	var refused *WorkflowSwitchError
	if !errors.As(err, &refused) || refused.Code != WorkflowSwitchSuspended {
		t.Fatalf("SwitchStepAgent = %v, want step_suspended", err)
	}
}

// The startup sweep does not fail a half-done switch or clean up its
// checkout: the operator finishes it.
func TestTheInterruptedSweepLeavesAHalfDoneSwitchAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	attempt := f.attemptOf(t, view, "build")
	f.runOutOfQuota(t, view.Run.TaskID)
	old, err := f.store.GetAgentSessionByTaskID(ctx, view.Run.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateJobClone(ctx, store.JobClone{ExecutionID: old.ExecutionID, TaskID: view.Run.TaskID, Repo: "acme/widget", Branch: "legato/wf-1-work", Path: f.checkout}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SuspendWorkflowStep(ctx, view.Run.ID, "build", attempt.ID, WorkflowSwitchingReason(SwitchAgentRequest{Tool: "chimera"})); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.BeginWorkflowAgentSwitch(ctx, store.WorkflowAgentSwitch{
		RunID: view.Run.ID, Path: "build", AttemptID: attempt.ID,
		FromAgent: "antigravity", FromExecution: old.ExecutionID, ToAgent: "chimera",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.agents.KillAgent(withWorkflowStop(ctx), view.Run.TaskID); err != nil {
		t.Fatal(err)
	}

	// The sweep that marks interrupted agents: nothing is interrupted, and
	// the suspended step is not failed.
	sweeper, ok := f.agents.(InterruptedAgents)
	if !ok {
		t.Fatal("the fixture's agent service cannot sweep")
	}
	if _, err := sweeper.SweepInterruptedAgents(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := f.store.GetWorkflowRun(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range after.Steps {
		if step.Path == "build" && step.Status != store.WorkflowSuspended {
			t.Fatalf("the sweep moved the step: %s", step.Status)
		}
	}
	if _, err := f.store.JobCloneByPath(ctx, f.checkout); err != nil {
		t.Fatalf("the clone of the half-done switch was cleaned up: %v", err)
	}
}

// The options the run page's choice shows.
func TestSwitchOptionsShowTheToolsTheCheckoutAndWhatCarries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	attempt := f.attemptOf(t, view, "build")
	f.runOutOfQuota(t, view.Run.TaskID)

	options, err := f.workflows.SwitchStepAgentOptions(ctx, view.Run.ID, "build")
	if err != nil {
		t.Fatal(err)
	}
	if options.Current.Agent != "antigravity" || options.Current.Activity != store.ActivityError || options.Current.NeedsConfirm {
		t.Fatalf("current = %+v", options.Current)
	}
	if options.Current.WorkingDir != f.checkout || options.Checkout.Dir != f.checkout {
		t.Fatalf("checkout = %+v, current = %+v", options.Checkout, options.Current)
	}
	if options.Checkout.Branch != "legato/wf-1-work" || options.Checkout.Commits != 1 || options.Checkout.Uncommitted != 2 {
		t.Fatalf("checkout facts = %+v", options.Checkout)
	}
	if strings.Join(options.Tools, ",") != "antigravity,chimera,glimmer" {
		t.Fatalf("tools = %v", options.Tools)
	}
	if len(options.Carries) == 0 || !strings.Contains(strings.Join(options.Carries, "\n"), "completion contract") {
		t.Fatalf("carries = %v", options.Carries)
	}
	if options.Refusal != "" || options.Switching != nil || options.AttemptID != attempt.ID {
		t.Fatalf("options = %+v", options)
	}
}

// A tool a switch cannot start is refused before anything is stopped.
func TestThePreflightRefusesToolsThatCannotStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	f.runOutOfQuota(t, view.Run.TaskID)

	for _, tc := range []struct {
		req    SwitchAgentRequest
		code   string
		passes bool
	}{
		{req: SwitchAgentRequest{Tool: "nope"}, code: WorkflowSwitchUnknownTool},
		{req: SwitchAgentRequest{}, code: WorkflowSwitchUnknownTool},
		{req: SwitchAgentRequest{Tool: "antigravity"}, code: WorkflowSwitchSameTool},
		{req: SwitchAgentRequest{Tool: "antigravity", Model: "other/model"}, passes: true},
		{req: SwitchAgentRequest{Tool: "chimera"}, passes: true},
	} {
		_, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", tc.req)
		if tc.passes {
			if err != nil {
				t.Fatalf("SwitchStepAgent %+v = %v", tc.req, err)
			}
			continue
		}
		var refused *WorkflowSwitchError
		if !errors.As(err, &refused) || refused.Code != tc.code {
			t.Fatalf("SwitchStepAgent %+v = %v, want %s", tc.req, err, tc.code)
		}
		// Nothing was stopped or started by a refused switch.
		if len(f.chimera.assignments) != 0 || len(f.glimmer.assignments) != 0 {
			t.Fatalf("the refused switch %+v started an agent", tc.req)
		}
	}
}

// A tool that refuses its launch preflight is refused before the old agent
// is stopped.
func TestALaunchValidatorRefusalLeavesTheOldAgentRunning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	f.runOutOfQuota(t, view.Run.TaskID)
	f.glimmer.validateErr = errors.New("glimmer needs its local server")

	_, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "build", SwitchAgentRequest{Tool: "glimmer"})
	var refused *WorkflowSwitchError
	if !errors.As(err, &refused) || refused.Code != WorkflowSwitchToolCannotStart {
		t.Fatalf("SwitchStepAgent = %v, want tool_cannot_start", err)
	}
	if _, err := f.store.GetAgentSessionByTaskID(ctx, view.Run.TaskID); err != nil {
		t.Fatalf("the old agent was stopped by a refused switch: %v", err)
	}
}

// A completion the old agent squeezed in while the switch was claiming the
// attempt is refused by the claim itself, and recorded nothing twice.
func TestALateCompletionOfTheClaimedAttemptIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	view := f.start(t)
	attempt := f.attemptOf(t, view, "build")
	f.runOutOfQuota(t, view.Run.TaskID)

	// The switch has claimed the attempt.
	if err := f.store.SuspendWorkflowStep(ctx, view.Run.ID, "build", attempt.ID, WorkflowSwitchingReason(SwitchAgentRequest{Tool: "chimera"})); err != nil {
		t.Fatal(err)
	}
	// The old agent's pane completes the step from its saved assignment.
	if _, err := f.workflows.Complete(ctx, view.Run.ID, "build", attempt.ID, nil, nil); !errors.Is(err, store.ErrWorkflowStateConflict) {
		t.Fatalf("the late completion = %v, want a conflict", err)
	}
	after, err := f.store.GetWorkflowRun(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range after.Steps {
		if step.Path == "build" && step.Status != store.WorkflowSuspended {
			t.Fatalf("the late completion moved the step: %s", step.Status)
		}
	}
}

// A task's own agent (on: <task>) keeps its contract's shape through a
// switch: the commands name the run, step and attempt, since the agent
// outlives the step's environment.
func TestSwitchingATaskOwnedAgentNamesTheAttemptInTheContract(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSwitchFixture(t)
	createTask(t, f.store, "LEG-9")
	def, err := workflowengine.Parse("ship.yaml", []byte(`
schema_version: 2
name: onboard
title: Onboard
inputs:
  task: {type: task, required: true}
steps:
 - id: implement
   title: Implement
   type: agent.run
   with:
     on: "${{ workflow.inputs.task }}"
     prompt: Build the fixture
     agent: antigravity
`))
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.workflows.Start(ctx, def, map[string]string{"task": "LEG-9"})
	if err != nil {
		t.Fatal(err)
	}
	attempt := f.attemptOf(t, view, "implement")
	if attempt.TaskID != "LEG-9" {
		t.Fatalf("the attempt's task = %s", attempt.TaskID)
	}
	f.runOutOfQuota(t, "LEG-9")

	if _, err := f.workflows.SwitchStepAgent(ctx, view.Run.ID, "implement", SwitchAgentRequest{Tool: "chimera"}); err != nil {
		t.Fatal(err)
	}
	if len(f.chimera.assignments) != 1 {
		t.Fatalf("the replacement got %d assignments", len(f.chimera.assignments))
	}
	assignment := f.chimera.assignments[0]
	flags := " --run " + view.Run.ID + " --step implement --attempt " + attempt.ID
	for _, want := range []string{
		"Build the fixture",
		// An on: <task> step ends when the agent's session ends: the
		// contract names the step in the commands it has.
		"'/opt/legato current/legato' workflow step fail" + flags,
		"you keep running after the step completes",
	} {
		if !strings.Contains(assignment, want) {
			t.Errorf("the task-owned assignment lacks %q:\n%s", want, assignment)
		}
	}
	// The replacement is the card's agent, in its main slot.
	now, err := f.store.GetAgentSessionInSlot(ctx, "LEG-9", store.SlotMain)
	if err != nil {
		t.Fatal(err)
	}
	if now.AgentKind != "chimera" || now.TmuxSession != "legato-LEG-9" {
		t.Fatalf("the replacement = %+v", now)
	}
	// A task's own agent stays plain: no workflow kind, no run on its
	// session; its environment names the step.
	if now.ExecutionKind == store.ExecutionWorkflowAgent || now.WorkflowRunID != "" {
		t.Fatalf("a task's own agent stays plain: %+v", now)
	}
}
