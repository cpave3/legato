package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/engram"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// References (LEG-913, spec LEG-905 § Scorers): data snapshotted by digest
// when a live run of a covered workflow starts, which scorers read as
// reference.<name> and a re-score reuses.

const referencedEval = `name: health
kind: live
subject: { workflow: health }
references:
  ledger: { engram: autopilot-health, tags: [issue] }
  known: { file: known.json }
  insights: { command: insights --window 24h }
scorers:
  - { name: consistency, kind: check, at: { step: check }, type: ratio,
      check: { overlap: { reference: ledger, reference_key: data.key, of: outputs.issues, where: { field: data.status, not_equals: resolved } } } }
  - { name: known, kind: check, at: run, type: pass, check: { field: reference.known.count, equals: 2 } }
  - { name: insights, kind: check, at: run, type: amount, unit: count, check: { count: { of: reference.insights.issues, at_least: 1 } } }
`

// fakeMemories is engram's memories of each identity.
type fakeMemories struct {
	mu       sync.Mutex
	memories map[string][]engram.Memory
	err      error
	calls    int
}

func (f *fakeMemories) Memories(_ context.Context, name string) ([]engram.Memory, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.memories[name], f.err
}

// fakeCommand answers a command reference.
type fakeCommand struct {
	mu   sync.Mutex
	out  string
	err  error
	runs []EvalCommand
}

func (f *fakeCommand) run(_ context.Context, c EvalCommand) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, c)
	return []byte(f.out), f.err
}

type referenceFixture struct {
	*scoringFixture
	refs     *EvalReferences
	memories *fakeMemories
	command  *fakeCommand
	dataDir  string
}

func newReferenceFixture(t *testing.T, folder string, hook bool) *referenceFixture {
	t.Helper()
	f := &referenceFixture{scoringFixture: newScoringFixture(t), dataDir: t.TempDir(),
		command: &fakeCommand{out: `{"issues": [{"id": "x"}]}`},
		memories: &fakeMemories{memories: map[string][]engram.Memory{"autopilot-health": {
			{ID: "m1", Tags: []string{"issue"}, Body: `{"key": "a", "status": "open"}`},
			{ID: "m2", Tags: []string{"issue"}, Body: `{"key": "c", "status": "open"}`},
			{ID: "m3", Tags: []string{"issue"}, Body: `{"key": "b", "status": "resolved"}`},
			{ID: "m4", Tags: []string{"note"}, Body: `{"key": "z", "status": "open"}`},
		}}}}
	f.writeEval(t, referencedEval)
	f.writeFile(t, "known.json", `{"count": 2}`)
	evals := func(context.Context) []workflowengine.LoadedEval {
		return workflowengine.LoadEvals(workflowengine.EvalLoad{
			Folders:   []workflowengine.Folder{{ID: folder, Path: f.evals}},
			Workflows: []*workflowengine.Definition{f.definition},
		})
	}
	f.refs = NewEvalReferences(f.db, EvalReferenceOptions{Evals: evals, DataDir: f.dataDir,
		Memories: func(context.Context) (EvalMemories, error) { return f.memories, nil }, Command: f.command.run})
	f.scoring = NewEvalScoring(f.db, EvalScoringOptions{Evals: evals, References: f.refs})
	if hook {
		f.workflows.OnRunStarted(f.refs)
	}
	return f
}

func (f *referenceFixture) writeFile(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.evals, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestALiveRunOfACoveredWorkflowSnapshotsItsReferencesWhenItStarts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReferenceFixture(t, workflowengine.XDGEvalFolder, true)
	f.scoring.Sweep(ctx)
	view := f.run(t, "")

	snaps, err := f.db.EvalReferenceSnapshots(ctx, "health", view.Run.ID)
	if err != nil || len(snaps) != 3 {
		t.Fatalf("snapshots = %+v, %v; want 3", snaps, err)
	}
	for _, snap := range snaps {
		if snap.Error != "" || !strings.HasPrefix(snap.Digest, "sha256:") || snap.CopyPath == "" {
			t.Fatalf("snapshot %+v", snap)
		}
	}
	// The command ran in the eval's folder, told which run it is for.
	if len(f.command.runs) != 1 || f.command.runs[0].Dir != f.evals || !strings.Contains(strings.Join(f.command.runs[0].Env, " "), "LEGATO_RUN_ID="+view.Run.ID) {
		t.Fatalf("command runs = %+v", f.command.runs)
	}

	// What changes after the start never reaches the scores.
	f.writeFile(t, "known.json", `{"count": 3}`)
	f.memories.mu.Lock()
	f.memories.memories["autopilot-health"] = nil
	f.memories.mu.Unlock()
	f.scoring.Sweep(ctx)
	got := f.scores(t, view.Run.ID)
	wantScored(t, onlyScore(t, got, "known"), true, 1)
	wantScored(t, onlyScore(t, got, "insights"), true, 1)
	// The check step found a and b: of the open issues a and c, one.
	consistency := onlyScore(t, got, "consistency")
	if consistency.Status != workflowengine.ScoreScored || consistency.Value == nil || *consistency.Value != 0.5 || consistency.Pass != nil {
		t.Fatalf("consistency = %+v", consistency)
	}
	if !strings.Contains(consistency.EvidenceJSON, "sha256:") {
		t.Fatalf("the evidence names no reference digest: %s", consistency.EvidenceJSON)
	}
	// A second start of the hook for the same run takes nothing again.
	f.refs.RunStarted(ctx, view.Run)
	if len(f.command.runs) != 1 {
		t.Fatalf("the command ran again: %d", len(f.command.runs))
	}
}

func TestARunOfAWorkflowNoEvalCoversTakesNoSnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReferenceFixture(t, workflowengine.XDGEvalFolder, true)
	other := parseControlWorkflow(t, strings.Replace(scoredWorkflow, "name: health", "name: other", 1))
	view, err := f.workflows.Start(ctx, other, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snaps, _ := f.db.EvalReferenceSnapshots(ctx, "health", view.Run.ID); len(snaps) != 0 || len(f.command.runs) != 0 || f.memories.calls != 0 {
		t.Fatalf("snapshots %+v, %d commands, %d engram reads", snaps, len(f.command.runs), f.memories.calls)
	}
}

func TestARunWithNoSnapshotScoresItsReferencesUnknown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReferenceFixture(t, workflowengine.XDGEvalFolder, false)
	f.scoring.Sweep(ctx)
	view := f.run(t, "") // started where no hook snapshots it, as a run from before references
	f.scoring.Sweep(ctx)
	for _, name := range []string{"consistency", "known", "insights"} {
		score := onlyScore(t, f.scores(t, view.Run.ID), name)
		if score.Status != workflowengine.ScoreUnknown || score.Pass != nil || !strings.Contains(score.Reason, "no_reference_snapshot") {
			t.Fatalf("%s = %+v", name, score)
		}
	}
}

func TestAFailedTakeAndALostCopyAreNeverAFail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReferenceFixture(t, workflowengine.XDGEvalFolder, true)
	f.memories.err = errors.New("engram is not there")
	f.scoring.Sweep(ctx)
	view := f.run(t, "")
	// The file's copy is lost after it was taken.
	snaps, _ := f.db.EvalReferenceSnapshots(ctx, "health", view.Run.ID)
	for _, snap := range snaps {
		if snap.ReferenceName == "known" {
			if err := os.Remove(filepath.Join(f.dataDir, snap.CopyPath)); err != nil {
				t.Fatal(err)
			}
		}
		if snap.ReferenceName == "ledger" && !strings.Contains(snap.Error, "engram is not there") {
			t.Fatalf("ledger = %+v", snap)
		}
	}
	f.scoring.Sweep(ctx)
	got := f.scores(t, view.Run.ID)
	if c := onlyScore(t, got, "consistency"); c.Status != workflowengine.ScoreUnknown || !strings.Contains(c.Reason, "engram is not there") {
		t.Fatalf("consistency = %+v", c)
	}
	if k := onlyScore(t, got, "known"); k.Status != workflowengine.ScoreError || k.ErrorCode != workflowengine.ScoreErrorReferenceUnreadable || k.Pass != nil {
		t.Fatalf("known = %+v", k)
	}
}

func TestACommandReferenceIsNeverRunFromAnEvalOutsideTheXDGFolder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReferenceFixture(t, workflowengine.XDGEvalFolder, true)
	loaded := f.refs.opts.Evals(ctx)[0]
	loaded.Folder = "project"
	run := store.WorkflowRun{ID: "wr-elsewhere", WorkflowName: "health"}
	snaps := f.refs.Snapshot(ctx, loaded, run)
	if len(f.command.runs) != 0 {
		t.Fatal("a command reference ran from a project eval")
	}
	for _, snap := range snaps {
		if snap.ReferenceName == "insights" && !strings.Contains(snap.Error, "XDG") {
			t.Fatalf("insights = %+v", snap)
		}
	}
}

func TestACommandReferenceRunsBounded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	out, err := RunEvalCommand(ctx, EvalCommand{Command: "printf '{\"ok\": true}'", Dir: dir})
	if err != nil || string(out) != `{"ok": true}` {
		t.Fatalf("out = %q, %v", out, err)
	}
	start := time.Now()
	if _, err := RunEvalCommand(ctx, EvalCommand{Command: "sleep 5", Dir: dir, Timeout: 200 * time.Millisecond}); err == nil || time.Since(start) > 4*time.Second {
		t.Fatalf("a slow command: %v after %s", err, time.Since(start))
	}
	if _, err := RunEvalCommand(ctx, EvalCommand{Command: "head -c 4096 /dev/zero", Dir: dir, MaxBytes: 1024}); err == nil || !strings.Contains(err.Error(), "1024") {
		t.Fatalf("a large output: %v", err)
	}
	if _, err := RunEvalCommand(ctx, EvalCommand{Command: "echo broken >&2; exit 3", Dir: dir}); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("a failing command: %v", err)
	}
}
