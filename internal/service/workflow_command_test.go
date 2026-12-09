package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// shSandbox runs commands with sh in their folder, unsandboxed, with only
// the environment they are given: what the executor asks of a sandbox.
type shSandbox struct {
	mu   sync.Mutex
	runs []SandboxedCommand
}

func (s *shSandbox) RunCommand(ctx context.Context, command SandboxedCommand) (*CommandRunResult, error) {
	s.mu.Lock()
	s.runs = append(s.runs, command)
	s.mu.Unlock()
	kept, err := os.MkdirTemp("", "command-out-")
	if err != nil {
		return nil, err
	}
	out := filepath.Join(kept, "out")
	if err := os.Mkdir(out, 0o700); err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, command.Timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "/bin/sh", "-c", command.Script)
	cmd.Dir = command.Dir
	cmd.WaitDelay = 100 * time.Millisecond
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LEGATO_STEP_OUT=" + out}
	for name, value := range command.Env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	result := &CommandRunResult{Stdout: stdout.String(), Stderr: stderr.String(), OutDir: out}
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case runCtx.Err() != nil:
		result.TimedOut, result.ExitCode = true, -1
	case errors.As(err, &exit):
		result.ExitCode = exit.ExitCode()
	case err != nil:
		return nil, err
	}
	return result, nil
}

func (s *shSandbox) last() SandboxedCommand {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs[len(s.runs)-1]
}

// folderClones makes each clone an empty folder, and records what it was
// asked.
type folderClones struct {
	root string
	db   *store.Store

	mu       sync.Mutex
	requests []JobCloneRequest
	heads    []int
	removed  []int64
}

func (c *folderClones) PullHead(_ context.Context, _ string, number int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.heads = append(c.heads, number)
	return nil
}

func (c *folderClones) JobClone(ctx context.Context, req JobCloneRequest) (store.JobClone, error) {
	c.mu.Lock()
	c.requests = append(c.requests, req)
	c.mu.Unlock()
	path := filepath.Join(c.root, req.ExecutionID, "app")
	if err := os.MkdirAll(path, 0o700); err != nil {
		return store.JobClone{}, err
	}
	clone := store.JobClone{ExecutionID: req.ExecutionID, TaskID: req.TaskID, Repo: req.Repo, Ref: req.Ref, Path: path, CreatedAt: time.Now(), Slot: req.Slot, TaskIDs: []string{req.TaskID}}
	clone.LastUsedAt = clone.CreatedAt
	id, err := c.db.CreateJobClone(ctx, clone)
	clone.ID = id
	return clone, err
}

func (c *folderClones) RemoveJobClone(ctx context.Context, id int64) error {
	clone, err := c.db.JobCloneByID(ctx, id)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.removed = append(c.removed, id)
	c.mu.Unlock()
	_ = os.RemoveAll(clone.Path)
	return c.db.MarkJobCloneRemoved(ctx, id, time.Now())
}

func (c *folderClones) CachePath(repo string) string { return filepath.Join(c.root, "cache", repo) }

type fixedPRs struct{}

func (fixedPRs) CommandPR(context.Context, string, int) (CommandPR, error) {
	return CommandPR{Base: "main", HeadSHA: "abc123"}, nil
}

type commandFixture struct {
	db        *store.Store
	workflows *WorkflowService
	executor  *CommandRunExecutor
	sandbox   *shSandbox
	clones    *folderClones
	allowed   string
	settled   chan string
}

func newCommandFixture(t *testing.T) *commandFixture {
	t.Helper()
	db := storetest.New(t)
	f := &commandFixture{db: db, sandbox: &shSandbox{}, allowed: t.TempDir(), settled: make(chan string, 8)}
	f.clones = &folderClones{root: t.TempDir(), db: db}
	f.executor = NewCommandRunExecutor(f.sandbox, f.clones, fixedPRs{}, f.allowed)
	f.executor.done = func(id string) { f.settled <- id }
	f.workflows = NewWorkflowServiceWithOutputs(db, []WorkflowExecutor{f.executor}, t.TempDir())
	return f
}

// definition writes a workflow of one command.run step into folder and
// reads it back as discovery does.
func commandDefinition(t *testing.T, folder, with, outputs string) *workflowengine.Definition {
	t.Helper()
	text := `schema_version: 2
name: check
title: Check
inputs:
  pr_number: {type: integer, required: false}
steps:
  - id: check
    title: Check
    type: command.run
    on_failure: continue
    with: {` + with + `}
`
	if outputs != "" {
		text += "    outputs: {" + outputs + "}\n"
	}
	path := filepath.Join(folder, "check.workflow.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	definition, err := workflowengine.Parse(path, []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

func (f *commandFixture) wait(t *testing.T) {
	t.Helper()
	select {
	case <-f.settled:
	case <-time.After(20 * time.Second):
		t.Fatal("the command never settled")
	}
}

// outputs are the step's outputs once its run has moved on.
func (f *commandFixture) outputs(t *testing.T, runID string) (store.WorkflowStep, map[string]any) {
	t.Helper()
	view, err := f.db.GetWorkflowRun(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	step := view.Steps[0]
	outputs := map[string]any{}
	if step.OutputsJSON != "" {
		if err := json.Unmarshal([]byte(step.OutputsJSON), &outputs); err != nil {
			t.Fatal(err)
		}
	}
	return step, outputs
}

// A command runs in a fresh clone of the pull request's head, told the
// run, the step, the repository and the pull request; its declared file
// is kept as the run's, and the clone goes when it ends.
func TestACommandRunsInACloneOfThePullRequestAndKeepsItsFiles(t *testing.T) {
	t.Parallel()
	f := newCommandFixture(t)
	definition := commandDefinition(t, f.allowed,
		`repo: acme/app, pr_number: "${{ workflow.inputs.pr_number }}", ok_exit_codes: [0, 3], run: "printf '# Report\\n%s %s %s\\n' \"$LEGATO_REPO\" \"$LEGATO_PR_BASE\" \"$LEGATO_PR_HEAD_SHA\" > \"$LEGATO_STEP_OUT/report.md\"; echo found; exit 3"`,
		`report: {type: file, path: report.md}`)
	view, err := f.workflows.Start(t.Context(), definition, map[string]string{"pr_number": "12"})
	if err != nil {
		t.Fatal(err)
	}
	f.wait(t)
	step, outputs := f.outputs(t, view.Run.ID)
	if step.Status != "succeeded" {
		t.Fatalf("step = %s (%s)", step.Status, step.Error)
	}
	if outputs["exit_code"] != float64(3) || outputs["stdout"] != "found\n" {
		t.Fatalf("outputs = %v", outputs)
	}
	report, _ := outputs["report"].(map[string]any)
	data, err := os.ReadFile(report["path"].(string))
	if err != nil || string(data) != "# Report\nacme/app main abc123\n" {
		t.Fatalf("report = %q, %v", data, err)
	}
	ran := f.sandbox.last()
	if ran.Env["LEGATO_RUN_ID"] != view.Run.ID || ran.Env["LEGATO_STEP"] != "check" || ran.Env["LEGATO_PR_NUMBER"] != "12" || ran.ReadOnly {
		t.Fatalf("command = %+v", ran)
	}
	if ran.JobDir != ran.Dir || ran.RepoCache != f.clones.CachePath("acme/app") {
		t.Fatalf("the sandbox was not shown the clone and its cache: %+v", ran)
	}
	req := f.clones.requests[0]
	if req.Ref != "abc123" || !req.Own || req.Slot != commandSlot || req.ExecutionID != view.Attempts[0].ID || len(f.clones.heads) != 1 {
		t.Fatalf("clone request = %+v, heads %v", req, f.clones.heads)
	}
	if len(f.clones.removed) != 1 {
		t.Fatal("the clone was not removed")
	}
	if _, err := os.Stat(ran.Dir); !os.IsNotExist(err) {
		t.Fatalf("clone folder still there: %v", err)
	}
}

// An exit code outside ok_exit_codes fails the step, with the command's
// output and its exit code for a step after it.
func TestAnExitCodeThatDoesNotPassFailsTheStep(t *testing.T) {
	t.Parallel()
	f := newCommandFixture(t)
	definition := commandDefinition(t, f.allowed, `repo: acme/app, run: "echo broke >&2; exit 3"`, "")
	view, err := f.workflows.Start(t.Context(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.wait(t)
	step, outputs := f.outputs(t, view.Run.ID)
	if step.Status != "failed" || step.ErrorCode != CommandErrorFailed || !strings.Contains(step.Error, "exited with 3: broke") {
		t.Fatalf("step = %s %s %q", step.Status, step.ErrorCode, step.Error)
	}
	if outputs["exit_code"] != float64(3) || outputs["stderr"] != "broke\n" {
		t.Fatalf("outputs = %v", outputs)
	}
}

// A command past its time is stopped and the step fails with timeout.
func TestACommandPastItsTimeFails(t *testing.T) {
	t.Parallel()
	f := newCommandFixture(t)
	definition := commandDefinition(t, f.allowed, `repo: acme/app, timeout: 200ms, run: "sleep 5"`, "")
	view, err := f.workflows.Start(t.Context(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.wait(t)
	if step, _ := f.outputs(t, view.Run.ID); step.ErrorCode != WorkflowErrorTimeout {
		t.Fatalf("step = %s %s %q", step.Status, step.ErrorCode, step.Error)
	}
}

// A declared file the command did not write fails the step.
func TestAMissingDeclaredFileFailsTheStep(t *testing.T) {
	t.Parallel()
	f := newCommandFixture(t)
	definition := commandDefinition(t, f.allowed, `repo: acme/app, run: "true"`, `report: {type: file, path: report.md}`)
	view, err := f.workflows.Start(t.Context(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.wait(t)
	if step, _ := f.outputs(t, view.Run.ID); step.ErrorCode != CommandErrorOutput {
		t.Fatalf("step = %s %s %q", step.Status, step.ErrorCode, step.Error)
	}
}

// A workflow from anywhere but the operator's own folder, such as a
// repository's .legato/workflows, runs no command; nor does a built-in
// or a file linked into the folder from elsewhere.
func TestOnlyAWorkflowInTheOperatorsFolderRunsACommand(t *testing.T) {
	t.Parallel()
	f := newCommandFixture(t)
	elsewhere := commandDefinition(t, t.TempDir(), `repo: acme/app, run: "touch /tmp/should-not-run"`, "")
	linked := filepath.Join(f.allowed, "linked.workflow.yaml")
	if err := os.Symlink(elsewhere.Source, linked); err != nil {
		t.Fatal(err)
	}
	builtin := *elsewhere
	builtin.Source = ""
	viaLink := *elsewhere
	viaLink.Source = linked
	for name, definition := range map[string]*workflowengine.Definition{"elsewhere": elsewhere, "builtin": &builtin, "linked": &viaLink} {
		view, err := f.workflows.Start(t.Context(), definition, nil)
		if err != nil {
			t.Fatal(err)
		}
		if step, _ := f.outputs(t, view.Run.ID); step.ErrorCode != CommandErrorNotAllowed {
			t.Errorf("%s: step = %s %s %q", name, step.Status, step.ErrorCode, step.Error)
		}
	}
	if len(f.sandbox.runs) != 0 {
		t.Fatalf("ran %d commands", len(f.sandbox.runs))
	}
}

// In an earlier step's folder the command runs read-only, there.
func TestACommandRunsReadOnlyInAWorkingDir(t *testing.T) {
	t.Parallel()
	f := newCommandFixture(t)
	dir := t.TempDir()
	definition := commandDefinition(t, f.allowed, `working_dir: "`+dir+`", run: "pwd"`, "")
	view, err := f.workflows.Start(t.Context(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.wait(t)
	step, outputs := f.outputs(t, view.Run.ID)
	real, _ := filepath.EvalSymlinks(dir)
	if step.Status != "succeeded" || strings.TrimSpace(outputs["stdout"].(string)) != real {
		t.Fatalf("step = %s %q, outputs %v", step.Status, step.Error, outputs)
	}
	if ran := f.sandbox.last(); !ran.ReadOnly || ran.Dir != dir || len(f.clones.requests) != 0 {
		t.Fatalf("command = %+v, clones %v", ran, f.clones.requests)
	}
}

// A process that only records steps (the CLI) leaves the command to a
// host, whose reconcile claims and runs it, once.
func TestAHostRunsACommandARecordingProcessLeft(t *testing.T) {
	t.Parallel()
	f := newCommandFixture(t)
	f.workflows.SetRecordOnly()
	definition := commandDefinition(t, f.allowed, `repo: acme/app, run: "echo hi"`, "")
	view, err := f.workflows.Start(t.Context(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	if step, _ := f.outputs(t, view.Run.ID); step.Status != WorkflowStepWaiting {
		t.Fatalf("step = %s", step.Status)
	}
	f.workflows.recordOnly = false
	f.workflows.ReconcileCommands(t.Context())
	f.workflows.ReconcileCommands(t.Context())
	f.wait(t)
	if step, outputs := f.outputs(t, view.Run.ID); step.Status != "succeeded" || outputs["stdout"] != "hi\n" {
		t.Fatalf("step = %s %q, outputs %v", step.Status, step.Error, outputs)
	}
	if len(f.sandbox.runs) != 1 {
		t.Fatalf("ran %d times", len(f.sandbox.runs))
	}
}

// A step still waiting past its claim was a host's that stopped: it fails
// as interrupted, and its clone goes.
func TestACommandWhoseHostStoppedFailsAsInterrupted(t *testing.T) {
	t.Parallel()
	f := newCommandFixture(t)
	f.workflows.SetRecordOnly()
	definition := commandDefinition(t, f.allowed, `repo: acme/app, run: "true"`, "")
	view, err := f.workflows.Start(t.Context(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	attempt := view.Attempts[0]
	past := time.Now().Add(-time.Hour)
	if _, err := f.db.ClaimWorkflowCommand(ctx, attempt.ID, "gone-host", past, past.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	clone, err := f.clones.JobClone(ctx, JobCloneRequest{ExecutionID: attempt.ID, TaskID: attempt.TaskID, Repo: "acme/app"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetWorkflowCommandClone(ctx, attempt.ID, clone.ID); err != nil {
		t.Fatal(err)
	}
	f.workflows.recordOnly = false
	f.workflows.ReconcileCommands(ctx)
	if step, _ := f.outputs(t, view.Run.ID); step.ErrorCode != CommandErrorInterrupted {
		t.Fatalf("step = %s %s %q", step.Status, step.ErrorCode, step.Error)
	}
	if len(f.clones.removed) != 1 || len(f.sandbox.runs) != 0 {
		t.Fatalf("removed %v, ran %d", f.clones.removed, len(f.sandbox.runs))
	}
}
