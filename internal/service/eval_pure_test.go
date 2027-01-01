package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/leaf/evalsession"
)

// Pure evals (LEG-927, spec LEG-905 § Pure evals): each case × variant ×
// repeat is a cell, then its own run, interleaved by repeat; at most one
// per eval and evals.max_concurrent in all. Driven through the service
// with a fake spawner, fake worlds and a fake engram copy; never a real
// agent.

// pureEval is a pure eval of its own steps, two cases, two variants and
// two repeats: 8 cells. Its name and tag are filled in.
const pureEval = `name: %s
kind: pure
tags: [%s]
subject:
  inputs:
    goal: {type: string, required: true}
  steps:
    - id: work
      title: Work
      type: agent.run
      with: {prompt: "${{ workflow.inputs.goal }}"%s}
  step: work
variants: [{ name: baseline }, { name: thrifty, profile: Thrifty }]
cases:
  - { name: small, inputs: { goal: tidy the readme }, fixture: { files: fixtures/small } }
  - { name: large, inputs: { goal: split the module }, fixture: { files: fixtures/small } }
repeats: 2
scorers:
  - { name: ran, kind: check, at: run, type: pass, check: { field: inputs.goal, empty: false } }
`

// fakeEvalWorlds makes a trial's world as a folder and a task marked for
// the trial, and records what it tore down.
type fakeEvalWorlds struct {
	db       *store.Store
	root     string
	mu       sync.Mutex
	made     map[string]EvalWorld
	torn     []string
	failWith error
}

func (w *fakeEvalWorlds) Make(ctx context.Context, req EvalWorldRequest) (EvalWorld, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failWith != nil {
		return EvalWorld{}, w.failWith
	}
	dir := filepath.Join(w.root, req.Trial)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return EvalWorld{}, err
	}
	id := store.GenerateTaskID()
	if err := w.db.CreateTask(ctx, store.Task{ID: id, Title: req.Eval + " · " + req.Case.Name, Status: "Backlog"}); err != nil {
		return EvalWorld{}, err
	}
	if err := MarkEval(ctx, w.db, id, EvalMark{Eval: req.Eval, Trial: req.Trial}); err != nil {
		return EvalWorld{}, err
	}
	world := EvalWorld{Trial: req.Trial, Eval: req.Eval, Case: req.Case.Name, TaskID: id, Dir: dir}
	if w.made == nil {
		w.made = map[string]EvalWorld{}
	}
	w.made[req.Trial] = world
	return world, nil
}

func (w *fakeEvalWorlds) TearDown(_ context.Context, trial string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.torn = append(w.torn, trial)
	return nil
}

func (w *fakeEvalWorlds) tornDown(trial string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Contains(w.torn, trial)
}

// fakeTrialEngrams records the copies taken and removed; refuse makes Take
// fail.
type fakeTrialEngrams struct {
	mu      sync.Mutex
	taken   []string
	removed []string
	refuse  string
}

func (e *fakeTrialEngrams) Take(_ context.Context, candidate EvalTrialCandidate) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.refuse != "" {
		return e.refuse
	}
	e.taken = append(e.taken, candidate.Trial.ID)
	return ""
}

func (e *fakeTrialEngrams) Remove(trialID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.removed = append(e.removed, trialID)
}

type pureFixture struct {
	db        *store.Store
	workflows *WorkflowService
	pure      *EvalPure
	spawner   *spawnRecorder
	worlds    *fakeEvalWorlds
	engrams   *fakeTrialEngrams
	evals     string
	sandboxOn bool
	max       int
	budget    string
	missing   string
	// now is the fake clock; zero reads the real one.
	now time.Time
}

func (f *pureFixture) clock() time.Time {
	if f.now.IsZero() {
		return time.Now()
	}
	return f.now
}

func newPureFixture(t *testing.T) *pureFixture {
	t.Helper()
	spawner := newSpawnRecorder()
	workflows, db := controlService(t, NewAgentRunExecutor(spawner))
	f := &pureFixture{db: db, workflows: workflows, spawner: spawner, evals: t.TempDir(), sandboxOn: true, max: 2,
		engrams: &fakeTrialEngrams{}}
	f.worlds = &fakeEvalWorlds{db: db, root: t.TempDir()}
	writeAt(t, f.evals, "fixtures/small/README.md", "the app\n")
	f.pure = NewEvalPure(db, workflows, EvalPureOptions{
		Evals: func(context.Context) []workflowengine.LoadedEval {
			return workflowengine.LoadEvals(workflowengine.EvalLoad{Folders: []workflowengine.Folder{{ID: workflowengine.XDGEvalFolder, Path: f.evals}}})
		},
		SandboxOn:     func(context.Context) bool { return f.sandboxOn },
		MaxConcurrent: func(context.Context) int { return f.max },
		Budget: func(context.Context, EvalBudgetAsk) (string, error) {
			return f.budget, nil
		},
		Available: func(_ context.Context, v workflowengine.Variant) (string, error) {
			if f.missing != "" && v.Name == f.missing {
				return EvalSkipNotInstalled + ": " + v.Name + ": not on PATH", nil
			}
			return "", nil
		},
		Worlds:  f.worlds,
		Engrams: f.engrams,
		Now:     f.clock,
		Zone:    time.UTC,
	})
	workflows.OnRunEnded(f.pure)
	return f
}

func (f *pureFixture) writeEval(t *testing.T, name, tag, with string) {
	t.Helper()
	writeAt(t, f.evals, name+".eval.yaml", fmt.Sprintf(pureEval, name, tag, with))
}

func (f *pureFixture) cells(t *testing.T, eval string) []store.EvalTrial {
	t.Helper()
	trials, err := f.db.ListEvalTrials(context.Background(), store.EvalTrialFilter{EvalName: eval})
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(trials)
	return trials
}

func (f *pureFixture) running(t *testing.T) []store.EvalTrial {
	t.Helper()
	var out []store.EvalTrial
	trials, err := f.db.ListEvalTrials(context.Background(), store.EvalTrialFilter{Status: store.EvalTrialApplied})
	if err != nil {
		t.Fatal(err)
	}
	for _, trial := range trials {
		view, err := f.db.GetWorkflowRun(context.Background(), *trial.RunID)
		if err != nil {
			t.Fatal(err)
		}
		if !WorkflowRunTerminal(view.Run.Status) {
			out = append(out, trial)
		}
	}
	return out
}

func cellKey(c store.EvalTrial) string {
	return fmt.Sprintf("%d/%s/%s", c.Repeat, c.CaseName, c.VariantName)
}

func TestAPureEvalsRunMakesEveryCellInterleavedByRepeat(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	f.writeEval(t, "tidy", "nightly", "")
	run, err := f.pure.Run(context.Background(), "tidy", EvalPureRunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range run.Cells {
		got = append(got, cellKey(c))
	}
	want := []string{"1/small/baseline", "1/small/thrifty", "1/large/baseline", "1/large/thrifty",
		"2/small/baseline", "2/small/thrifty", "2/large/baseline", "2/large/thrifty"}
	if !slices.Equal(got, want) {
		t.Fatalf("cells = %v\nwant %v", got, want)
	}
	pending, err := f.db.PendingEvalTrials(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got = got[:0]
	for _, c := range pending {
		if c.Mode != store.TrialPure || c.Status != store.EvalTrialPending || c.Reason != EvalPendingQueued {
			t.Fatalf("a new cell is %s %s (%q)", c.Mode, c.Status, c.Reason)
		}
		got = append(got, cellKey(c))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pending in the order %v\nwant %v", got, want)
	}
	// The same due time again makes no second cell.
	again, err := f.pure.Run(context.Background(), "tidy", EvalPureRunRequest{DueAt: run.DueAt})
	if err != nil || len(again.Cells) != 0 {
		t.Fatalf("a second start of the same due time made %d cells (%v)", len(again.Cells), err)
	}
	// Queued cells hold no place and count as no trial today.
	if active, err := f.db.ActiveEvalTrials(context.Background()); err != nil || active != 0 {
		t.Fatalf("queued cells hold %d places (%v)", active, err)
	}
}

func TestOnlyAPureEvalRuns(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	writeAt(t, f.evals, "live.eval.yaml", `name: live
kind: live
subject: { workflow: nowhere }
scorers:
  - { name: ran, kind: check, at: run, type: pass, check: { field: inputs.goal, empty: false } }
`)
	if _, err := f.pure.Run(context.Background(), "live", EvalPureRunRequest{}); !errors.Is(err, ErrEvalRunRequest) {
		t.Fatalf("running a live eval: %v", err)
	}
	if _, err := f.pure.Run(context.Background(), "absent", EvalPureRunRequest{}); !errors.Is(err, ErrEvalNotFound) {
		t.Fatalf("running an eval no folder has: %v", err)
	}
}

func TestRunTaggedRunsEveryPureEvalWithTheTag(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	f.writeEval(t, "tidy", "nightly", "")
	f.writeEval(t, "split", "nightly", "")
	f.writeEval(t, "other", "weekly", "")
	runs, err := f.pure.RunTagged(context.Background(), "nightly", EvalPureRunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, run := range runs {
		names = append(names, run.Eval)
		if len(run.Cells) != 8 {
			t.Fatalf("%s made %d cells", run.Eval, len(run.Cells))
		}
	}
	if !slices.Equal(names, []string{"split", "tidy"}) {
		t.Fatalf("ran %v", names)
	}
	if len(f.cells(t, "other")) != 0 {
		t.Fatal("an eval without the tag ran")
	}
	if _, err := f.pure.RunTagged(context.Background(), "never", EvalPureRunRequest{}); !errors.Is(err, ErrEvalNotFound) {
		t.Fatalf("a tag no eval has: %v", err)
	}
}

// At most one cell per eval, and two trials in all, run at once; when one
// ends, its world is torn down and the next cell takes its place.
func TestCellsRunOnePerEvalAndMaxConcurrentInAll(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	for _, name := range []string{"a", "b", "c"} {
		f.writeEval(t, name, "nightly", "")
		if _, err := f.pure.Run(ctx, name, EvalPureRunRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	f.pure.StartPending(ctx)
	running := f.running(t)
	var evals []string
	for _, trial := range running {
		evals = append(evals, trial.EvalName)
	}
	slices.Sort(evals)
	if !slices.Equal(evals, []string{"a", "b"}) {
		t.Fatalf("running %v; want one of a and one of b", evals)
	}
	first := f.cells(t, "a")[0]
	if first.Status != store.EvalTrialApplied || cellKey(first) != "1/small/baseline" {
		t.Fatalf("a's first cell is %s %s", cellKey(first), first.Status)
	}
	// A second pass starts nothing more.
	f.pure.StartPending(ctx)
	if n := len(f.running(t)); n != 2 {
		t.Fatalf("%d running after a second pass", n)
	}
	if _, err := f.workflows.Cancel(ctx, *first.RunID, "done"); err != nil {
		t.Fatal(err)
	}
	if !f.worlds.tornDown(first.ID) {
		t.Fatal("the ended trial's world was not torn down")
	}
	f.pure.StartPending(ctx)
	evals = evals[:0]
	for _, trial := range f.running(t) {
		evals = append(evals, trial.EvalName)
	}
	slices.Sort(evals)
	// Oldest first: a's second cell was made before any of c's.
	if !slices.Equal(evals, []string{"a", "b"}) {
		t.Fatalf("running %v after a's trial ended; want a's next and b", evals)
	}
	if second := f.cells(t, "a")[1]; second.Status != store.EvalTrialApplied {
		t.Fatalf("a's second cell is %s (%q)", second.Status, second.Reason)
	}
}

// A pure trial's agent is unattended, marked eval (so the eval MCP policy
// layer is in force), works in its trial's world, and runs the cell's
// variant; the run's own task carries the trial's mark.
func TestAPureTrialsAgentWorksInItsWorldMarkedEval(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "tidy", "nightly", "")
	if _, err := f.pure.Run(ctx, "tidy", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	f.max = 1
	f.pure.StartPending(ctx)
	cell := f.cells(t, "tidy")[0]
	if cell.RunID == nil {
		t.Fatalf("the first cell did not start: %s %q", cell.Status, cell.Reason)
	}
	opts, ok := f.spawner.byStep["work"]
	if !ok {
		t.Fatal("no agent started")
	}
	world := f.worlds.made[cell.ID]
	if opts.EvalMark != store.ExecutionEvalTrial || !opts.Unattended || opts.WorkingDir != world.Dir || opts.AttributionTaskID != world.TaskID {
		t.Fatalf("spawned with mark %q unattended %v dir %q attribution %q; want eval in %s for %s",
			opts.EvalMark, opts.Unattended, opts.WorkingDir, opts.AttributionTaskID, world.Dir, world.TaskID)
	}
	if !slices.Contains(f.engrams.taken, cell.ID) {
		t.Fatal("no engram copy was taken for the trial")
	}
	view, err := f.db.GetWorkflowRun(ctx, *cell.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Run.TrialMode != store.TrialPure || view.Run.WorkflowName != "eval.tidy" || !strings.HasPrefix(view.Run.DefinitionSource, "eval:") {
		t.Fatalf("run %s is %q of %s from %s", view.Run.ID, view.Run.TrialMode, view.Run.WorkflowName, view.Run.DefinitionSource)
	}
	if mark, ok := taskEvalMark(t, f.db, view.Run.TaskID); !ok || mark.Trial != cell.ID {
		t.Fatalf("the run's own task is marked %+v", mark)
	}
	// The thrifty cell runs its profile.
	if _, err := f.workflows.Cancel(ctx, *cell.RunID, "done"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.engrams.removed, cell.ID) {
		t.Fatal("the trial's engram copy was not removed when its run ended")
	}
	f.pure.StartPending(ctx)
	if got := f.spawner.byStep["work"].UsageProfile; got != "Thrifty" {
		t.Fatalf("the thrifty cell spawned with profile %q", got)
	}
}

func taskEvalMark(t *testing.T, db *store.Store, taskID string) (EvalMark, bool) {
	t.Helper()
	task, err := db.GetTask(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := store.ParseTaskMetadata(task.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	return EvalMarkOf(metadata)
}

// A spent budget leaves the cell pending with its reason; a failed
// preflight, the sandbox off or a failed engram copy skips it.
func TestACellsChecksHoldOrSkipIt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		set        func(*pureFixture)
		wantStatus string
		wantReason string
	}{
		{"budget", func(f *pureFixture) { f.budget = EvalBudgetSpent + ": trials_per_day 3 of 3 trials today" }, store.EvalTrialPending, EvalBudgetSpent + ": trials_per_day"},
		{"sandbox", func(f *pureFixture) { f.sandboxOn = false }, store.EvalTrialSkipped, EvalSkipSandboxOff},
		{"engram", func(f *pureFixture) { f.engrams.refuse = EvalSkipEngramCopyFailed + ": no store" }, store.EvalTrialSkipped, EvalSkipEngramCopyFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newPureFixture(t)
			ctx := context.Background()
			f.writeEval(t, "tidy", "nightly", "")
			if _, err := f.pure.Run(ctx, "tidy", EvalPureRunRequest{}); err != nil {
				t.Fatal(err)
			}
			tc.set(f)
			f.pure.StartPending(ctx)
			cell := f.cells(t, "tidy")[0]
			if cell.Status != tc.wantStatus || !strings.HasPrefix(cell.Reason, tc.wantReason) || cell.RunID != nil {
				t.Fatalf("cell is %s (%q) run %v; want %s (%s…)", cell.Status, cell.Reason, cell.RunID, tc.wantStatus, tc.wantReason)
			}
			if len(f.spawner.byStep) != 0 {
				t.Fatal("an agent started")
			}
			if tc.name == "engram" && !f.worlds.tornDown(cell.ID) {
				t.Fatal("a skipped cell's world was left")
			}
		})
	}
}

func TestACellWhoseVariantFailsThePreflightIsSkippedAndTheNextRuns(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "tidy", "nightly", "")
	if _, err := f.pure.Run(ctx, "tidy", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	f.missing = "baseline"
	f.pure.StartPending(ctx)
	cells := f.cells(t, "tidy")
	if cells[0].Status != store.EvalTrialSkipped || !strings.HasPrefix(cells[0].Reason, EvalSkipNotInstalled) {
		t.Fatalf("the baseline cell is %s (%q)", cells[0].Status, cells[0].Reason)
	}
	if cells[1].Status != store.EvalTrialApplied {
		t.Fatalf("the next cell is %s (%q)", cells[1].Status, cells[1].Reason)
	}
}

// A world that cannot be cloned ends the cell unscored: infra
// (clone_failed), and frees its place.
func TestACellWhoseCloneFailsEndsUnscoredInfra(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "tidy", "nightly", "")
	if _, err := f.pure.Run(ctx, "tidy", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	f.worlds.failWith = &WorkflowStepError{Code: WorkflowStepCloneFailed, Err: errors.New("no such ref")}
	f.pure.StartPending(ctx)
	cell := f.cells(t, "tidy")[0]
	if cell.Status != store.EvalTrialUnscored || cell.Reason != EvalInfra+": "+WorkflowStepCloneFailed {
		t.Fatalf("cell is %s (%q)", cell.Status, cell.Reason)
	}
}

// A pure trial's agent step that names a folder outside its world is
// refused: its agent never works in the operator's folders.
func TestAPureTrialsAgentIsRefusedAFolderOutsideItsWorld(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "tidy", "nightly", `, working_dir: "/home"`)
	if _, err := f.pure.Run(ctx, "tidy", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	f.pure.StartPending(ctx)
	cell := f.cells(t, "tidy")[0]
	if cell.RunID == nil {
		t.Fatalf("cell is %s (%q)", cell.Status, cell.Reason)
	}
	if len(f.spawner.byStep) != 0 {
		t.Fatal("the agent started outside its world")
	}
	view, err := f.db.GetWorkflowRun(ctx, *cell.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if step := stepOf(t, view, "work"); step.ErrorCode != WorkflowStepShadowRefused {
		t.Fatalf("the step failed %q: %s", step.ErrorCode, step.Error)
	}
	if !f.worlds.tornDown(cell.ID) {
		t.Fatal("the failed trial's world was left")
	}
}

// A pure trial is always scored when its run ends, by its own eval.
func TestAPureTrialIsScoredWhenItsRunEnds(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "tidy", "nightly", "")
	scoring := NewEvalScoring(f.db, EvalScoringOptions{Evals: f.pure.opts.Evals})
	f.workflows.OnRunEnded(scoring)
	if _, err := f.pure.Run(ctx, "tidy", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	f.pure.StartPending(ctx)
	cell := f.cells(t, "tidy")[0]
	if _, err := f.workflows.Cancel(ctx, *cell.RunID, "done"); err != nil {
		t.Fatal(err)
	}
	scores, err := scoring.ScoresOf(ctx, *cell.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 1 || scores[0].EvalName != "tidy" || scores[0].ScorerName != "ran" {
		t.Fatalf("scores = %+v", scores)
	}
}

func retentionFixture(t *testing.T, window int) *pureFixture {
	f := newPureFixture(t)
	ctx := t.Context()
	definition, err := os.ReadFile("../../examples/session-eval/retention.eval.yaml")
	if err != nil {
		t.Fatal(err)
	}
	writeAt(t, f.evals, "retention.eval.yaml", strings.Replace(string(definition), "262144", fmt.Sprint(window), 1))
	writeAt(t, f.evals, "fixture/price.py", "start")
	if _, err := f.pure.Run(ctx, "retention", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *pureFixture) recordControlledAgent(t *testing.T, id string, opts AgentSpawnOptions) {
	ctx := t.Context()
	plan := opts.EvalSession
	e := store.Execution{ID: id, Kind: store.ExecutionWorkflowAgent, Status: store.ExecutionRunning, StartedAt: time.Now(), WorkingDir: opts.WorkingDir, WorkflowAttemptID: opts.WorkflowAttemptID, WorkflowRunID: opts.WorkflowRunID, AgentKind: opts.AgentKind}
	if err := f.db.CreateExecution(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetExecutionEvalMark(ctx, id, store.ExecutionEvalTrial); err != nil {
		t.Fatal(err)
	}
	if err := f.db.BeginEvalSession(ctx, id, *plan); err != nil {
		t.Fatal(err)
	}
}

func TestControlledPureTrialChecksRealFilesAndResolvesItsWait(t *testing.T) {
	f := retentionFixture(t, 262144)
	ctx := t.Context()
	f.pure.StartPending(ctx)
	cells := f.cells(t, "retention")
	if len(cells) != 2 || cells[0].RunID == nil || cells[1].RunID != nil {
		t.Fatalf("expected serial pair: %+v", cells)
	}
	opts := f.spawner.byStep["work"]
	plan := opts.EvalSession
	if plan == nil || len(plan.Checkpoints) < 2 || len(plan.Verify) != 2 || strings.Contains(opts.Assignment, "workflow step complete") {
		t.Fatalf("plan: %v", plan)
	}
	id := "trial-agent"
	f.recordControlledAgent(t, id, opts)
	if err := ObserveEvalSession(ctx, f.db, id, nil); err != nil {
		t.Fatal(err)
	}
	for name, text := range plan.Verify {
		writeAt(t, opts.WorkingDir, name, text)
	}
	if err := ObserveEvalSession(ctx, f.db, id, nil); err != nil {
		t.Fatal(err)
	}
	writeAt(t, opts.WorkingDir, "price.py", "regressed")
	passed := true
	r := evalsession.Report{Turns: len(plan.Checkpoints) + 1, Verified: &passed, Reopens: 1, Capacity: 524288, Observed: *plan.ContextWindow, Reserve: 10240, Compactions: make([]evalsession.Compaction, 2)}
	if err := ObserveEvalSession(ctx, f.db, id, &r); err != nil {
		t.Fatal(err)
	}
	if err := f.workflows.CheckAgentWaits(ctx); err != nil {
		t.Fatal(err)
	}
	view, err := f.db.GetWorkflowRun(ctx, opts.WorkflowRunID)
	if err != nil || view.Run.Status != "succeeded" {
		t.Fatalf("unresolved: %+v %v", view, err)
	}
	trace, err := NewTraceReader(f.db).Trace(ctx, opts.WorkflowRunID)
	if err != nil {
		t.Fatal(err)
	}
	report := trace.Steps[0].Attempts[0].Session
	if report == nil || report.FirstVerifiedMS == nil || report.Verified == nil || *report.Verified {
		t.Fatalf("regression not detected: %+v", report)
	}
	facts := scoreFacts{trace: trace, view: view, run: view.Run}
	outcome := workflowengine.ScoreScorer(f.pure.opts.Evals(ctx)[0].Eval.Scorers[0], facts.input(view, scoreTarget{path: "work", attempt: &view.Attempts[0]}))
	if outcome.Status != workflowengine.ScoreScored || outcome.Pass == nil || *outcome.Pass {
		t.Fatalf("score: %+v", outcome)
	}
}
