package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/skills"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// skill_check scorers, kept artifacts and trial cleanup (LEG-929, spec
// LEG-905 AC 37 and 38): driven through the pure evals' runner with a
// fake spawner, worlds that are real git repositories, and a stub check
// script in a stub skill, run by a backend that runs it on the host. Never
// clean-ui's real script, and never on real files.

// skillCheckEval is a pure eval of one cell with a skill_check scorer.
const skillCheckEval = `name: gate
kind: pure
subject:
  steps:
    - { id: work, title: Work, type: agent.run, with: { prompt: build the page } }
  step: work
cases:
  - { name: page, fixture: { files: fixtures/small } }
scorers:
  - { name: slop, kind: skill_check, at: run, type: pass, skill: ui-gate, script: scripts/scan.sh }
`

// stubScan is a check script in the slop scan's contract: one candidate
// for each line of its files that says "gradient".
const stubScan = `#!/bin/sh
if [ -e "$SKILL_SAYS_NOTHING" ]; then echo "scan: rg is missing, so NO signal was checked."; exit 0; fi
n=$(cat "$@" | grep -c gradient)
echo "scan: $# file(s) scanned."
if [ "$n" -gt 0 ]; then echo; echo "== V1 Decorative gradient ($n) =="; echo; echo "scan: candidates for V1."; else echo "scan: no candidates."; fi
`

// hostBackend runs a sandbox's command on the host, a mount with a Dest
// named by its real path: the plan is kept, not applied.
type hostBackend struct{ plans []sandbox.Plan }

func (b *hostBackend) Name() string     { return "host" }
func (b *hostBackend) Available() error { return nil }
func (b *hostBackend) Wrap(plan sandbox.Plan, command []string) ([]string, error) {
	b.plans = append(b.plans, plan)
	out := slices.Clone(command)
	for _, m := range plan.Mounts {
		if m.Dest != "" && strings.HasPrefix(out[0], m.Dest+"/") {
			out[0] = m.Path + strings.TrimPrefix(out[0], m.Dest)
		}
	}
	return out, nil
}

// stubSkills is the skills folder as a check reads it.
type stubSkills struct{ list []Skill }

func (s *stubSkills) List(context.Context) ([]Skill, error) { return s.list, nil }

// gitWorlds are fake worlds whose folder is a git repository with one
// commit, its base.
type gitWorlds struct {
	*fakeEvalWorlds
	t *testing.T
}

func (w *gitWorlds) Make(ctx context.Context, req EvalWorldRequest) (EvalWorld, error) {
	world, err := w.fakeEvalWorlds.Make(ctx, req)
	if err != nil {
		return world, err
	}
	writeAt(w.t, world.Dir, "src/App.css", ".app { color: black }\n")
	writeAt(w.t, world.Dir, "src/old.css", ".old {}\n")
	git, err := exec.LookPath("git")
	if err != nil {
		return world, err
	}
	world.Base, err = gitrepo.Runner{Git: git}.InitCommit(ctx, world.Dir, "fixture")
	return world, err
}

type skillCheckFixture struct {
	*pureFixture
	worlds    *gitWorlds
	skills    *stubSkills
	scoring   *EvalScoring
	artifacts *EvalArtifacts
	backend   *hostBackend
	skillDir  string
}

func newSkillCheckFixture(t *testing.T, box ...sandbox.Backend) *skillCheckFixture {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	f := &skillCheckFixture{pureFixture: newPureFixture(t), backend: &hostBackend{}}
	f.worlds = &gitWorlds{fakeEvalWorlds: f.pureFixture.worlds, t: t}
	f.pure.opts.Worlds = f.worlds
	writeAt(t, f.evals, "gate.eval.yaml", skillCheckEval)
	f.skillDir = filepath.Join(t.TempDir(), "skills", "ui-gate")
	writeAt(t, f.skillDir, "SKILL.md", "---\nname: ui-gate\ndescription: a gate\n---\n")
	writeAt(t, f.skillDir, "scripts/scan.sh", stubScan)
	if err := os.Chmod(filepath.Join(f.skillDir, "scripts/scan.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.skills = &stubSkills{list: []Skill{{Skill: skills.Skill{Name: "ui-gate", Path: f.skillDir}, Enabled: true}}}
	root := t.TempDir()
	var backend sandbox.Backend = f.backend
	if len(box) > 0 {
		backend = box[0]
	}
	check := NewEvalSkillCheck(f.db, f.skills, PluginSandbox{Backend: backend, Base: SandboxPlanInput{
		Home: filepath.Join(root, "home"), DataDir: filepath.Join(root, "data"), ScratchDir: filepath.Join(root, "scratch"),
		RuntimeDir: filepath.Join(root, "run", "legato"), SkillsDir: filepath.Dir(f.skillDir),
	}})
	f.scoring = NewEvalScoring(f.db, EvalScoringOptions{Evals: f.pure.opts.Evals})
	f.scoring.SetKind(workflowengine.ScorerKindSkillCheck, check.Score)
	f.artifacts = NewEvalArtifacts(f.db, gitrepo.Runner{Git: git})
	f.pure.opts.Ended = EvalAfterTrial(f.artifacts, f.scoring)
	return f
}

// trial starts the eval's one cell, lets work change its world, and ends
// its run.
func (f *skillCheckFixture) trial(t *testing.T, work func(dir string)) store.EvalTrial {
	t.Helper()
	ctx := context.Background()
	if _, err := f.pure.Run(ctx, "gate", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	f.pure.StartPending(ctx)
	cell := f.cells(t, "gate")[0]
	if cell.RunID == nil {
		t.Fatalf("the cell did not start: %s %q", cell.Status, cell.Reason)
	}
	work(f.worlds.made[cell.ID].Dir)
	if _, err := f.workflows.Cancel(ctx, *cell.RunID, "done"); err != nil {
		t.Fatal(err)
	}
	return cell
}

func (f *skillCheckFixture) score(t *testing.T, runID string) store.EvalScore {
	t.Helper()
	scores, err := f.scoring.ScoresOf(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range scores {
		if s.ScorerName == "slop" {
			return s
		}
	}
	t.Fatalf("no slop score among %+v", scores)
	return store.EvalScore{}
}

func TestASkillCheckFailsWithTheCountOfCandidatesAndARescoreAgrees(t *testing.T) {
	t.Parallel()
	f := newSkillCheckFixture(t)
	ctx := context.Background()
	cell := f.trial(t, func(dir string) {
		writeAt(t, dir, "src/App.css", ".app { background: linear-gradient(red, blue) }\n.hero { background: radial-gradient(red, blue) }\n")
		writeAt(t, dir, "src/new.css", ".x { color: red }\n")
		if err := os.Remove(filepath.Join(dir, "src/old.css")); err != nil {
			t.Fatal(err)
		}
	})
	score := f.score(t, *cell.RunID)
	if score.Status != workflowengine.ScoreScored || score.Pass == nil || *score.Pass || !strings.HasPrefix(score.Reason, "2 candidate(s): V1 (2)") {
		t.Fatalf("score %s pass %v: %q", score.Status, score.Pass, score.Reason)
	}
	// The world is gone; the check ran on its kept files, in a folder of
	// their own, given each by its path, read-only from the skills folder.
	if !f.worlds.tornDown(cell.ID) {
		t.Fatal("the world was not torn down")
	}
	plan := f.backend.plans[len(f.backend.plans)-1]
	if !plan.NoNetwork || !slices.ContainsFunc(plan.Mounts, func(m sandbox.Mount) bool {
		return m.Path == f.skillDir && m.Dest == skillMount && m.Kind == sandbox.ReadOnly
	}) {
		t.Fatalf("the check's sandbox: network off %v, mounts %+v", plan.NoNetwork, plan.Mounts)
	}

	// A re-score on the kept files gives the same, with no world left.
	if err := os.RemoveAll(f.worlds.made[cell.ID].Dir); err != nil {
		t.Fatal(err)
	}
	loaded := f.pure.opts.Evals(ctx)
	var gate workflowengine.LoadedEval
	for _, l := range loaded {
		if l.Name == "gate" {
			gate = l
		}
	}
	again := f.scoring.kind(workflowengine.ScorerKindSkillCheck)(ctx, EvalScoreRequest{Eval: gate, Scorer: gate.Eval.Scorers[0], Run: store.WorkflowRun{ID: *cell.RunID}})
	if again.Status != score.Status || *again.Pass != *score.Pass || again.Reason != score.Reason {
		t.Fatalf("a re-score gave %s %v %q", again.Status, again.Pass, again.Reason)
	}
}

func TestAPureEvalIsReScoredOnItsTrialsKeptFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSkillCheckFixture(t)
	f.skills.list[0].Enabled = false
	cell := f.trial(t, func(dir string) { writeAt(t, dir, "src/App.css", ".a { background: linear-gradient(red, blue) }\n") })
	if score := f.score(t, *cell.RunID); score.Status != workflowengine.ScoreUnknown {
		t.Fatalf("with the skill off: %s %q", score.Status, score.Reason)
	}
	f.skills.list[0].Enabled = true
	plan, err := f.scoring.PreviewRescore(ctx, EvalRescoreRequest{Eval: "gate", RetryErrors: true})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Runs != 1 || plan.RunIDs[0] != *cell.RunID || plan.Scores != 1 {
		t.Fatalf("plan = %+v; want the trial's run to score again", plan)
	}
	result, err := f.scoring.Rescore(ctx, EvalRescoreRequest{Eval: "gate", RetryErrors: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Scored != 1 {
		t.Fatalf("result = %+v", result)
	}
	if score := f.score(t, *cell.RunID); score.Status != workflowengine.ScoreScored || score.Pass == nil || *score.Pass {
		t.Fatalf("after the re-score: %s %v %q", score.Status, score.Pass, score.Reason)
	}
}

func TestASkillCheckWithNoCandidatesPasses(t *testing.T) {
	t.Parallel()
	f := newSkillCheckFixture(t)
	cell := f.trial(t, func(dir string) { writeAt(t, dir, "src/App.css", ".app { color: navy }\n") })
	score := f.score(t, *cell.RunID)
	if score.Status != workflowengine.ScoreScored || score.Pass == nil || !*score.Pass {
		t.Fatalf("score %s pass %v: %q", score.Status, score.Pass, score.Reason)
	}
}

func TestASkillCheckIsUnknownWhenNothingWasCheckedOrTheSkillIsOff(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		set    func(f *skillCheckFixture)
		reason string
	}{
		"nothing checked": {func(f *skillCheckFixture) {
			// The stub reads its switch from a file beside it.
			writeAt(t, f.skillDir, "nothing", "")
			writeAt(t, f.skillDir, "scripts/scan.sh", strings.Replace(stubScan, `"$SKILL_SAYS_NOTHING"`, `"`+filepath.Join(f.skillDir, "nothing")+`"`, 1))
		}, EvalSkillCheckNothingChecked},
		"skill off":     {func(f *skillCheckFixture) { f.skills.list[0].Enabled = false }, EvalSkillCheckSkill},
		"skill broken":  {func(f *skillCheckFixture) { f.skills.list[0].Err = "SKILL.md has no name" }, EvalSkillCheckSkill},
		"skill missing": {func(f *skillCheckFixture) { f.skills.list = nil }, EvalSkillCheckSkill},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSkillCheckFixture(t)
			c.set(f)
			cell := f.trial(t, func(dir string) { writeAt(t, dir, "src/App.css", ".a { background: linear-gradient(red, blue) }\n") })
			if score := f.score(t, *cell.RunID); score.Status != workflowengine.ScoreUnknown || score.Pass != nil || !strings.HasPrefix(score.Reason, c.reason+":") {
				t.Fatalf("score %s pass %v: %q", score.Status, score.Pass, score.Reason)
			}
		})
	}
}

func TestASkillCheckOfATrialThatChangedNoFileIsUnknown(t *testing.T) {
	t.Parallel()
	f := newSkillCheckFixture(t)
	cell := f.trial(t, func(string) {})
	if score := f.score(t, *cell.RunID); score.Status != workflowengine.ScoreUnknown || score.Pass != nil || !strings.HasPrefix(score.Reason, EvalSkillCheckNothingChecked) {
		t.Fatalf("score %s pass %v: %q", score.Status, score.Pass, score.Reason)
	}
}

func TestAfterATrialItsArtifactsAreKeptAndItsWorldCleanedUp(t *testing.T) {
	t.Parallel()
	f := newSkillCheckFixture(t)
	ctx := context.Background()
	cell := f.trial(t, func(dir string) {
		writeAt(t, dir, "src/App.css", ".app { color: navy }\n")
		writeAt(t, dir, "src/new.css", ".x {}\n")
		if err := os.Remove(filepath.Join(dir, "src/old.css")); err != nil {
			t.Fatal(err)
		}
		// The trial asked the Reeve a question.
		if _, err := f.db.RecordEvalReeveQuestion(ctx, store.EvalReeveQuestion{TrialID: f.cells(t, "gate")[0].ID, Question: "Which colour?", Matched: store.EvalReeveUnanswered}); err != nil {
			t.Fatal(err)
		}
	})
	view, err := f.artifacts.Of(ctx, cell.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !view.Kept() || !view.Set.FilesComplete || view.Set.Base == "" || view.Diff == nil || !strings.Contains(string(view.Diff.Content), "+.app { color: navy }") {
		t.Fatalf("kept %+v, diff %+v", view.Set, view.Diff)
	}
	files := map[string]store.EvalTrialArtifactFile{}
	for _, file := range view.Files {
		files[file.Path] = file
	}
	if string(files["src/App.css"].Content) != ".app { color: navy }\n" || string(files["src/new.css"].Content) != ".x {}\n" ||
		files["src/old.css"].Status != string(gitrepo.FileDeleted) || len(files) != 3 {
		t.Fatalf("files kept %+v", view.Files)
	}
	if len(view.ReeveQuestions) != 1 || view.ReeveQuestions[0].Question != "Which colour?" {
		t.Fatalf("reeve questions %+v", view.ReeveQuestions)
	}
	if !f.worlds.tornDown(cell.ID) || !slices.Contains(f.engrams.removed, cell.ID) {
		t.Fatal("the world or the engram copy was left")
	}
}

// In a real sandbox the script sees the skill and the kept files, and
// counts what they hold.
func TestASkillCheckRunsInARealSandbox(t *testing.T) {
	t.Parallel()
	f := newSkillCheckFixture(t, withBwrap(t))
	cell := f.trial(t, func(dir string) { writeAt(t, dir, "src/App.css", ".a { background: linear-gradient(red, blue) }\n") })
	score := f.score(t, *cell.RunID)
	if score.Status != workflowengine.ScoreScored || score.Pass == nil || *score.Pass || !strings.HasPrefix(score.Reason, "1 candidate(s): V1 (1)") {
		t.Fatalf("score %s pass %v: %q", score.Status, score.Pass, score.Reason)
	}
}

// The slop scan's own words, as it prints them.
func TestSkillCheckOutcomeReadsTheSlopScansOutput(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, stdout string
		exit         int
		status       string
		pass         bool
		reason       string
	}{
		{"candidates", "slop-scan: 2 file(s) scanned with ripgrep 14.1.0.\n\n== C2 Hype words (3) ==\na.tsx:1:seamless\n\n== V1 Decorative gradient (1) ==\nb.css:2:linear-gradient(\n\nslop-scan: candidates for C2 V1. Judge each against references/slop.md.\n",
			0, workflowengine.ScoreScored, false, "4 candidate(s): C2 (3), V1 (1)"},
		{"no candidates", "slop-scan: 1 file(s) scanned with ripgrep 14.1.0.\n\nslop-scan: no candidates. Run the manual checks in references/slop.md.\n",
			0, workflowengine.ScoreScored, true, "no candidates"},
		{"no UI files", "slop-scan: no UI files to scan.\n", 0, workflowengine.ScoreUnknown, false, EvalSkillCheckNothingChecked},
		{"no ripgrep", "slop-scan: ripgrep (rg) is not on PATH, so NO signal was checked.\nslop-scan: install ripgrep, or check every signal in references/slop.md by hand.\n",
			0, workflowengine.ScoreUnknown, false, EvalSkillCheckNothingChecked},
		{"checks not run", "slop-scan: 1 file(s) scanned with ripgrep 11.0.\n\nslop-scan: ripgrep failed on these checks, so they were NOT run; check them by hand:\n  C6: regex parse error\nslop-scan: no candidates. Run the manual checks in references/slop.md.\n",
			0, workflowengine.ScoreUnknown, false, EvalSkillCheckNothingChecked},
		{"failed", "", 2, workflowengine.ScoreUnknown, false, EvalSkillCheckScript},
		{"other words", "all good\n", 0, workflowengine.ScoreUnknown, false, EvalSkillCheckScript},
	} {
		got := SkillCheckOutcome(&PluginRun{Stdout: c.stdout, ExitCode: c.exit})
		if got.Status != c.status || !strings.HasPrefix(got.Reason, c.reason) {
			t.Errorf("%s: %s %q", c.name, got.Status, got.Reason)
			continue
		}
		if c.status == workflowengine.ScoreScored && (got.Pass == nil || *got.Pass != c.pass) {
			t.Errorf("%s: pass %v", c.name, got.Pass)
		}
		if c.status != workflowengine.ScoreScored && got.Pass != nil {
			t.Errorf("%s: an unknown with a pass", c.name)
		}
	}
}

// A shadow's end runs the after-trial hooks before its engram copy goes.
func TestAShadowsEndRunsTheAfterTrialHooksBeforeItsCopyGoes(t *testing.T) {
	t.Parallel()
	engrams := &fakeTrialEngrams{}
	type told struct {
		trial       string
		copyRemoved bool
	}
	var hooks []told
	f := newShadowStartFixtureOpts(t, true, func(_ *shadowStartFixture, opts *EvalShadowOptions) {
		opts.Engrams = engrams
		opts.Ended = []EvalTrialEnded{func(_ context.Context, trial store.EvalTrial) {
			engrams.mu.Lock()
			defer engrams.mu.Unlock()
			hooks = append(hooks, told{trial.ID, slices.Contains(engrams.removed, trial.ID)})
		}}
	})
	ctx := context.Background()
	f.due(t, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))
	f.shadows.StartPending(ctx)
	trial := f.only(t)
	if !WorkflowRunTerminal(f.runOf(t, trial).Run.Status) {
		t.Fatalf("the shadow's run did not end: %s", f.runOf(t, trial).Run.Status)
	}
	if len(hooks) == 0 || hooks[0].trial != trial.ID || hooks[0].copyRemoved {
		t.Fatalf("hooks told %+v", hooks)
	}
	if !slices.Contains(engrams.removed, trial.ID) {
		t.Fatal("the copy was not removed after the hooks")
	}
	// Its artifacts: no checkout of its own to read.
	artifacts := NewEvalArtifacts(f.db, nil)
	artifacts.Keep(ctx, trial)
	if view, err := artifacts.Of(ctx, trial.ID); err != nil || !view.Kept() || view.Set.Reason != EvalArtifactsNoCheckout {
		t.Fatalf("kept %+v, %v", view.Set, err)
	}
}
