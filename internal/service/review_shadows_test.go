package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// Shadow reviews (LEG-1091): a live shadow eval of review-loop rides along
// with each real loop, one shadow pass per real pass, at its pins and
// baseline, under the variant's preset and reviewer, never posting.

type fakeShadowReviewer struct {
	runs []ShadowPassRun
	err  error
}

func (f *fakeShadowReviewer) StartShadowPass(_ context.Context, run ShadowPassRun) (string, error) {
	f.runs = append(f.runs, run)
	if f.err != nil {
		return "", f.err
	}
	return "ex-" + run.Pass.ID, nil
}

type reviewShadowFixture struct {
	db       *store.Store
	shadows  *ReviewShadows
	reviewer *fakeShadowReviewer
	loopID   string
	runID    string
	asks     []ReviewShadowAsk
	max      int
	sandbox  bool
	checks   []EvalTrialCheck
	decided  error
}

func reviewShadowEvalOf(variants ...workflowengine.Variant) workflowengine.LoadedEval {
	return workflowengine.LoadedEval{Name: "presets", Valid: true, Digest: "sha256:e", Eval: &workflowengine.Eval{Name: "presets",
		Kind: workflowengine.EvalLive, Mode: workflowengine.EvalModeShadow, Subject: workflowengine.EvalSubject{Workflow: workflowengine.ReviewLoopWorkflowName},
		Variants: append([]workflowengine.Variant{{Name: "baseline"}}, variants...)}}
}

func newReviewShadowFixture(t *testing.T, evals ...workflowengine.LoadedEval) *reviewShadowFixture {
	t.Helper()
	ctx := context.Background()
	db := storetest.New(t)
	f := &reviewShadowFixture{db: db, reviewer: &fakeShadowReviewer{}, max: 2, sandbox: true, runID: "wr-1"}
	createTask(t, db, "task-wr-1")
	if err := db.CreateWorkflowRun(ctx, store.WorkflowRun{ID: f.runID, WorkflowName: workflowengine.ReviewLoopWorkflowName, WorkflowTitle: "Review loop",
		DefinitionJSON: "{}", InputsJSON: "{}", Status: "running", TaskID: "task-wr-1"}, nil); err != nil {
		t.Fatal(err)
	}
	loop, _, err := db.OpenReviewLoop(ctx, store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun, RunID: f.runID,
		StepPath: "open", HostTask: "task-wr-1", Repo: "acme/widget", CreatedAt: time.Now().Format(time.RFC3339)},
		PRs: []store.ReviewLoopPR{{Number: 7}}})
	if err != nil {
		t.Fatal(err)
	}
	f.loopID = loop.ID
	if len(evals) == 0 {
		evals = []workflowengine.LoadedEval{reviewShadowEvalOf(workflowengine.Variant{Name: "scoped", ReviewPreset: "scoped"})}
	}
	f.shadows = NewReviewShadows(db, ReviewShadowOptions{
		Evals:         func(context.Context) []workflowengine.LoadedEval { return evals },
		SandboxOn:     func(context.Context) bool { return f.sandbox },
		MaxConcurrent: func(context.Context) int { return f.max },
		PreStart: []EvalTrialCheck{func(ctx context.Context, c EvalTrialCandidate) (string, error) {
			return runTrialChecks(ctx, f.checks, c), nil
		}},
		Reviewer: f.reviewer,
	})
	return f
}

// start is real pass n starting, reviewing since baseline, at head.
func (f *reviewShadowFixture) start(n, baseline int, head string) ReviewShadowStart {
	return ReviewShadowStart{LoopID: f.loopID, TaskID: "task-wr-1", Repo: "acme/widget", Pass: n, Baseline: baseline,
		Pins: []store.HandoffReviewPR{{TaskID: "task-wr-1", Pass: n, Repo: "acme/widget", Number: 7, HeadSHA: head, BaseSHA: "b0"}},
		decide: func(_ context.Context, ask ReviewShadowAsk) (ReviewShadowPlan, error) {
			f.asks = append(f.asks, ask)
			if f.decided != nil {
				return ReviewShadowPlan{}, f.decided
			}
			return ReviewShadowPlan{Preset: legatoV1Resolved(), SettingsJSON: `{"agent":"codex"}`, ManifestJSON: `{"preset":"legato-v1"}`,
				Prompt: "Review #7 at " + head + "."}, nil
		}}
}

func (f *reviewShadowFixture) pass(t *testing.T, variant string, n int) store.ReviewShadowPass {
	t.Helper()
	ctx := context.Background()
	trial, err := f.db.ReviewShadowTrialOf(ctx, "presets", f.loopID, variant)
	if err != nil {
		t.Fatalf("no shadow review of %s: %v", variant, err)
	}
	p, err := f.db.ReviewShadowPassOf(ctx, trial.ID, n)
	if err != nil {
		t.Fatalf("no shadow pass %d of %s: %v", n, variant, err)
	}
	return p
}

func (f *reviewShadowFixture) capture(t *testing.T, p store.ReviewShadowPass) {
	t.Helper()
	if err := f.db.CaptureReviewShadowReview(context.Background(), p.ID, `{"event":"COMMENT"}`); err != nil {
		t.Fatal(err)
	}
}

// Acceptance: with one shadow variant, each real pass gets one shadow pass
// at the same pins; its reviewer starts on the prompt decided under the
// variant's preset, and the shadow review is one trial tied to the run.
func TestEachRealPassGetsOneShadowPassAtTheSamePins(t *testing.T) {
	t.Parallel()
	f := newReviewShadowFixture(t)
	ctx := context.Background()
	first := f.start(1, 0, "h1")
	f.shadows.PassStarted(ctx, first)

	p1 := f.pass(t, "scoped", 1)
	var pins []ReviewShadowPin
	if err := json.Unmarshal([]byte(p1.Pins), &pins); err != nil || !reflect.DeepEqual(pins, []ReviewShadowPin{{Number: 7, HeadSHA: "h1", BaseSHA: "b0"}}) {
		t.Fatalf("pins %s, %v; want the real pass's %+v", p1.Pins, err, first.Pins)
	}
	if p1.State != store.ReviewShadowReviewing || p1.ExecutionID != "ex-"+p1.ID || shadowText(p1.Prompt) != "Review #7 at h1." ||
		shadowText(p1.Manifest) != `{"preset":"legato-v1"}` || p1.ReviewerSettings != `{"agent":"codex"}` || p1.BaselinePass != 0 {
		t.Fatalf("shadow pass 1 = %+v", p1)
	}
	if len(f.asks) != 1 || !reflect.DeepEqual(f.asks[0], ReviewShadowAsk{Preset: "scoped", Eval: "presets", Variant: "scoped"}) {
		t.Fatalf("asked %+v", f.asks)
	}
	if len(f.reviewer.runs) != 1 || f.reviewer.runs[0].Prompt != "Review #7 at h1." || f.reviewer.runs[0].TaskID != "task-wr-1" {
		t.Fatalf("reviewer runs %+v", f.reviewer.runs)
	}
	trial, err := f.db.ReviewShadowTrialOf(ctx, "presets", f.loopID, "scoped")
	if err != nil || trial.PrimaryRunID != f.runID || trial.RunID != nil || trial.Mode != store.EvalTrialReviewShadow ||
		trial.Status != store.EvalTrialApplied || trial.ReviewPreset != "legato-v1" || trial.ReviewPresetDigest != legatoV1Resolved().Digest() {
		t.Fatalf("trial %+v, %v", trial, err)
	}

	f.capture(t, p1)
	second := f.start(2, 1, "h2")
	f.shadows.PassStarted(ctx, second)
	f.shadows.PassStarted(ctx, second) // told twice: one shadow pass
	p2 := f.pass(t, "scoped", 2)
	if p2.BaselinePass != 1 || p2.State != store.ReviewShadowReviewing || !strings.Contains(p2.Pins, `"head_sha":"h2"`) {
		t.Fatalf("shadow pass 2 = %+v", p2)
	}
	if len(f.asks) != 2 || f.asks[1].Baseline != 1 {
		t.Fatalf("asked %+v; want pass 2 since pass 1, once", f.asks)
	}
	trials, err := f.db.ListEvalTrials(ctx, store.EvalTrialFilter{EvalName: "presets"})
	if err != nil || len(trials) != 1 {
		t.Fatalf("trials %+v, %v; want one shadow review of the loop", trials, err)
	}
}

// Acceptance: with max_concurrent 0 every shadow pass is skipped, nothing
// is decided and no reviewer starts. A variant that skipped pass N reviews
// pass N+1 in full.
func TestASkippedShadowPassMakesTheNextAFullReview(t *testing.T) {
	t.Parallel()
	f := newReviewShadowFixture(t)
	ctx := context.Background()
	f.max = 0
	f.shadows.PassStarted(ctx, f.start(1, 0, "h1"))
	if p := f.pass(t, "scoped", 1); p.State != store.ReviewShadowSkipped || p.Reason != EvalSkipMaxConcurrent || p.Prompt != nil {
		t.Fatalf("shadow pass 1 = %+v", p)
	}
	if len(f.asks) != 0 || len(f.reviewer.runs) != 0 {
		t.Fatalf("asked %+v, started %+v", f.asks, f.reviewer.runs)
	}
	f.max = 2
	f.shadows.PassStarted(ctx, f.start(2, 1, "h2"))
	if p := f.pass(t, "scoped", 2); p.BaselinePass != 0 || p.State != store.ReviewShadowReviewing {
		t.Fatalf("shadow pass 2 = %+v; want a full review", p)
	}
	if len(f.asks) != 1 || f.asks[0].Baseline != 0 {
		t.Fatalf("asked %+v", f.asks)
	}
}

// A shadow pass is skipped with its reason by the sandbox, a pre-start
// check (the budget, a meter), a check that cannot tell, and a variant
// whose earlier shadow pass still reviews.
func TestAShadowPassIsSkippedWithItsReason(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		setup func(*reviewShadowFixture)
		want  string
	}{
		{"sandbox off", func(f *reviewShadowFixture) { f.sandbox = false }, EvalSkipSandboxOff},
		{"over budget", func(f *reviewShadowFixture) {
			f.checks = []EvalTrialCheck{func(context.Context, EvalTrialCandidate) (string, error) { return "budget: trials_per_day 2 of 2", nil }}
		}, "budget: trials_per_day 2 of 2"},
		{"a check that cannot tell", func(f *reviewShadowFixture) {
			f.checks = []EvalTrialCheck{func(context.Context, EvalTrialCandidate) (string, error) { return "", errors.New("quota unreadable") }}
		}, EvalSkipCheckFailed + ": quota unreadable"},
	} {
		f := newReviewShadowFixture(t)
		tc.setup(f)
		f.shadows.PassStarted(ctx, f.start(1, 0, "h1"))
		if p := f.pass(t, "scoped", 1); p.State != store.ReviewShadowSkipped || p.Reason != tc.want {
			t.Errorf("%s: %+v", tc.name, p)
		}
	}

	f := newReviewShadowFixture(t)
	f.shadows.PassStarted(ctx, f.start(1, 0, "h1")) // still reviewing
	f.shadows.PassStarted(ctx, f.start(2, 1, "h2"))
	if p := f.pass(t, "scoped", 2); p.State != store.ReviewShadowSkipped || p.Reason != "busy: pass 1 still reviews" {
		t.Fatalf("pass 2 = %+v", p)
	}
}

// Each non-baseline variant rides along with its own shadow review; the
// baseline is the real loop and gets none.
func TestEachVariantRidesAlongAsItsOwnShadowReview(t *testing.T) {
	t.Parallel()
	f := newReviewShadowFixture(t, reviewShadowEvalOf(workflowengine.Variant{Name: "scoped", ReviewPreset: "scoped"},
		workflowengine.Variant{Name: "careful", Agent: "codex", Tier: "careful"}))
	f.shadows.PassStarted(context.Background(), f.start(1, 0, "h1"))
	f.pass(t, "scoped", 1)
	f.pass(t, "careful", 1)
	if len(f.asks) != 2 || f.asks[1].Preset != "" || !reflect.DeepEqual(f.asks[1].Reviewer, &ReviewPassOverride{Agent: "codex", Tier: "careful"}) {
		t.Fatalf("asked %+v", f.asks)
	}
	if _, err := f.db.ReviewShadowTrialOf(context.Background(), "presets", f.loopID, "baseline"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the baseline has a shadow review: %v", err)
	}
}

// A pass that cannot be decided, or whose reviewer cannot start, fails with
// why and holds no place; with no shadow reviewer it is decided, then
// fails.
func TestAShadowPassThatCannotRunFailsWithWhy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReviewShadowFixture(t)
	f.decided = errors.New("no such preset")
	f.shadows.PassStarted(ctx, f.start(1, 0, "h1"))
	if p := f.pass(t, "scoped", 1); p.State != store.ReviewShadowFailed || p.Reason != ReviewShadowFailedDecide+": no such preset" {
		t.Fatalf("undecided: %+v", p)
	}

	g := newReviewShadowFixture(t)
	g.reviewer.err = errors.New("slot taken")
	g.shadows.PassStarted(ctx, g.start(1, 0, "h1"))
	if p := g.pass(t, "scoped", 1); p.State != store.ReviewShadowFailed || p.Reason != ReviewShadowFailedStart+": slot taken" {
		t.Fatalf("unstarted: %+v", p)
	}
	if n, err := g.db.ActiveEvalTrials(ctx); err != nil || n != 0 {
		t.Fatalf("active = %d, %v", n, err)
	}

	h := newReviewShadowFixture(t)
	h.shadows.opts.Reviewer = nil
	h.shadows.PassStarted(ctx, h.start(1, 0, "h1"))
	if p := h.pass(t, "scoped", 1); p.State != store.ReviewShadowFailed || !strings.HasPrefix(p.Reason, ReviewShadowFailedNoReviewer+": ") || p.Prompt == nil {
		t.Fatalf("no reviewer: %+v", p)
	}
}

// A shadow review's preset never changes: a later pass whose preset
// resolves to another digest is skipped.
func TestAShadowReviewKeepsThePresetItStartedWith(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReviewShadowFixture(t)
	f.shadows.PassStarted(ctx, f.start(1, 0, "h1"))
	f.capture(t, f.pass(t, "scoped", 1))
	trial, _ := f.db.ReviewShadowTrialOf(ctx, "presets", f.loopID, "scoped")
	if err := f.db.SetEvalTrialReviewPresetOf(ctx, trial.ID, "scoped", "sha256:before"); err != nil {
		t.Fatal(err)
	}
	f.shadows.PassStarted(ctx, f.start(2, 1, "h2"))
	if p := f.pass(t, "scoped", 2); p.State != store.ReviewShadowSkipped || !strings.HasPrefix(p.Reason, ReviewShadowSkipPresetChanged+": ") {
		t.Fatalf("pass 2 = %+v", p)
	}
}

// No shadow rides a loop an eval's run owns (a trial is never shadowed),
// and the real pass never waits: with Run, PassStarted returns before any
// shadow pass is written.
func TestAShadowNeverRidesAnEvalsLoopNorHoldsUpTheRealPass(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReviewShadowFixture(t)
	if err := MarkEval(ctx, f.db, "task-wr-1", EvalMark{Eval: "other", Trial: "et-x"}); err != nil {
		t.Fatal(err)
	}
	f.shadows.PassStarted(ctx, f.start(1, 0, "h1"))
	if trials, err := f.db.ListEvalTrials(ctx, store.EvalTrialFilter{}); err != nil || len(trials) != 0 {
		t.Fatalf("an eval's loop was shadowed: %+v, %v", trials, err)
	}

	g := newReviewShadowFixture(t)
	var later []func()
	g.shadows.opts.Run = func(fn func()) { later = append(later, fn) }
	g.shadows.PassStarted(ctx, g.start(1, 0, "h1"))
	if trials, _ := g.db.ListEvalTrials(ctx, store.EvalTrialFilter{}); len(trials) != 0 || len(later) != 1 {
		t.Fatalf("the shadow ran in the real pass: trials %+v", trials)
	}
	later[0]()
	g.pass(t, "scoped", 1)
}

// A shadow eval of review-loop never re-runs the whole workflow: a run of
// review-loop gets no shadow trial (EvalShadows.RunCreated).
func TestAReviewLoopShadowEvalMakesNoShadowRun(t *testing.T) {
	t.Parallel()
	f := newReviewShadowFixture(t)
	ctx := context.Background()
	shadows := NewEvalShadows(f.db, nil, EvalShadowOptions{
		Evals: func(context.Context) []workflowengine.LoadedEval {
			return []workflowengine.LoadedEval{reviewShadowEvalOf(workflowengine.Variant{Name: "scoped", ReviewPreset: "scoped"})}
		},
		Enabled:   func() bool { return true },
		SandboxOn: func(context.Context) bool { return true },
	})
	view, err := f.db.GetWorkflowRun(ctx, f.runID)
	if err != nil {
		t.Fatal(err)
	}
	shadows.RunCreated(ctx, WorkflowRunCreated{Run: view.Run})
	if trials, err := f.db.ListEvalTrials(ctx, store.EvalTrialFilter{}); err != nil || len(trials) != 0 {
		t.Fatalf("trials %+v, %v; want none", trials, err)
	}
}

func shadowText(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// A shadow pass an earlier process left starting (it stopped while the
// pass was decided) is failed as interrupted when this process takes over
// the shadow passes, even one built before the pass was left: it no longer holds an evals.max_concurrent place, nor
// makes the variant's next pass busy.
func TestAShadowPassLeftStartingByAnEarlierProcessIsSwept(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReviewShadowFixture(t)
	// The next process is built, standing by, before the holder leaves its
	// pass starting: it sweeps when it takes the engine over, not when built.
	next := NewReviewShadows(f.db, f.shadows.opts)
	f.shadows.PassStarted(ctx, f.start(1, 0, "h1"))
	left := f.pass(t, "scoped", 1)
	if err := f.db.SetReviewShadowPassState(ctx, left.ID, store.ReviewShadowStarting, ""); err != nil {
		t.Fatal(err)
	}
	if n, err := f.db.ActiveEvalTrials(ctx); err != nil || n != 1 {
		t.Fatalf("active before = %d, %v", n, err)
	}
	// This process's own starting pass is never swept.
	if err := f.shadows.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if p := f.pass(t, "scoped", 1); p.State != store.ReviewShadowStarting {
		t.Fatalf("swept its own: %+v", p)
	}
	// The next process takes over.
	f.shadows = next
	if err := f.shadows.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if p := f.pass(t, "scoped", 1); p.State != store.ReviewShadowFailed || p.Reason != ReviewShadowFailedInterrupted {
		t.Fatalf("left starting: %+v", p)
	}
	if n, err := f.db.ActiveEvalTrials(ctx); err != nil || n != 0 {
		t.Fatalf("active after = %d, %v", n, err)
	}
	f.shadows.PassStarted(ctx, f.start(2, 0, "h2"))
	if p := f.pass(t, "scoped", 2); strings.HasPrefix(p.Reason, ReviewShadowSkipBusy) {
		t.Fatalf("pass 2 still busy: %+v", p)
	}
}

// A variant's preset modules run only in its shadow pass: one that panics
// fails that pass, and the real pass, and the process, go on.
func TestAPanickingShadowModuleFailsItsPassWithoutCrashing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReviewShadowFixture(t)
	start := f.start(1, 0, "h1")
	start.decide = func(context.Context, ReviewShadowAsk) (ReviewShadowPlan, error) { panic("module blew up") }
	f.shadows.PassStarted(ctx, start)
	p := f.pass(t, "scoped", 1)
	if p.State != store.ReviewShadowFailed || !strings.HasPrefix(p.Reason, ReviewShadowFailedPanic+": ") || !strings.Contains(p.Reason, "module blew up") {
		t.Fatalf("panicked: %+v", p)
	}
	if n, err := f.db.ActiveEvalTrials(ctx); err != nil || n != 0 {
		t.Fatalf("active = %d, %v", n, err)
	}
}

// A shadow pass whose reviewer exited without submitting is failed by the
// watch (LEG-1092), so it holds no place and its variant's next pass is not
// busy; one whose reviewer runs, and one still starting, are left alone.
func TestAShadowPassWhoseReviewerExitedIsFailedByTheWatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReviewShadowFixture(t)
	f.shadows.PassStarted(ctx, f.start(1, 0, "h1"))
	p := f.pass(t, "scoped", 1)
	now := time.Now().UTC()
	if err := f.db.CreateExecution(ctx, store.Execution{ID: p.ExecutionID, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := f.shadows.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.pass(t, "scoped", 1); got.State != store.ReviewShadowReviewing {
		t.Fatalf("a live reviewer's pass = %+v", got)
	}
	if err := f.db.TerminalizeExecution(ctx, p.ExecutionID, store.ExecutionLost); err != nil {
		t.Fatal(err)
	}
	if err := f.shadows.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.pass(t, "scoped", 1); got.State != store.ReviewShadowFailed || got.Reason != ReviewShadowFailedReviewerExited {
		t.Fatalf("an exited reviewer's pass = %+v", got)
	}
	f.shadows.PassStarted(ctx, f.start(2, 1, "h2"))
	if got := f.pass(t, "scoped", 2); got.State != store.ReviewShadowReviewing || got.BaselinePass != 0 {
		t.Fatalf("pass 2 = %+v; want it reviewing in full", got)
	}
}
