package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// LEG-1100: a shadow pass of several parts starts every part's reviewer or
// none, and is admitted only with room for every part.

// partingShadowReviewer starts each part's reviewer but the one it fails,
// and records the slots it is told to stop.
type partingShadowReviewer struct {
	fakeShadowReviewer
	failPart int
	stopped  []string
}

func (f *partingShadowReviewer) StartShadowPass(ctx context.Context, run ShadowPassRun) (string, error) {
	if run.Part == f.failPart {
		return "", errors.New("slot taken")
	}
	execution, err := f.fakeShadowReviewer.StartShadowPass(ctx, run)
	return execution + "-" + run.Slot, err
}

func (f *partingShadowReviewer) StopShadowReviewer(_ context.Context, _, slot string) error {
	f.stopped = append(f.stopped, slot)
	return nil
}

// partedStart is real pass 1 starting, its shadow decided in three parts.
func (f *reviewShadowFixture) partedStart() ReviewShadowStart {
	st := f.start(1, 0, "h1")
	st.decide = func(_ context.Context, ask ReviewShadowAsk) (ReviewShadowPlan, error) {
		plan := ReviewShadowPlan{Preset: legatoV1Resolved(), SettingsJSON: `{}`, ManifestJSON: `{}`, Prompt: "All parts."}
		for n, dir := range []string{"api", "cli", "web"} {
			plan.Parts = append(plan.Parts, ReviewShadowPlanPart{Part: n + 1, Slot: ReviewShadowPartSlot(ask.Eval, ask.Variant, n+1),
				Group: ReviewGroup{Name: dir, PRs: []int{7}, Files: []string{dir + "/a.go"}}, Prompt: "Review " + dir + ".", Resumes: 0})
		}
		return plan, nil
	}
	return st
}

func TestEveryShadowPartStartsOrNone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReviewShadowFixture(t)
	f.max = 3
	reviewer := &partingShadowReviewer{failPart: 2}
	f.shadows.opts.Reviewer = reviewer
	f.shadows.PassStarted(ctx, f.partedStart())
	p := f.pass(t, "scoped", 1)
	if p.State != store.ReviewShadowFailed || p.Reason != ReviewShadowFailedStart+": part 2: slot taken" {
		t.Fatalf("shadow pass = %+v", p)
	}
	if want := []string{ReviewShadowPartSlot("presets", "scoped", 1), ReviewShadowPartSlot("presets", "scoped", 2)}; !reflect.DeepEqual(reviewer.stopped, want) {
		t.Fatalf("stopped %v; want the part started before it, and its own", reviewer.stopped)
	}
	if n, err := f.db.ActiveEvalTrials(ctx); err != nil || n != 0 {
		t.Fatalf("active = %d, %v", n, err)
	}

	g := newReviewShadowFixture(t)
	g.max = 3
	g.shadows.PassStarted(ctx, g.partedStart())
	q := g.pass(t, "scoped", 1)
	parts, err := g.db.ReviewShadowPassParts(ctx, q.ID)
	if q.State != store.ReviewShadowReviewing || err != nil || len(parts) != 3 || len(g.reviewer.runs) != 3 {
		t.Fatalf("shadow pass %+v, parts %+v, %v, runs %d", q, parts, err, len(g.reviewer.runs))
	}
	for i, run := range g.reviewer.runs {
		if run.Part != i+1 || run.Slot != parts[i].Slot || run.Prompt != parts[i].Prompt || !run.Fresh || parts[i].ExecutionID == "" {
			t.Fatalf("part %d: run %+v, row %+v", i+1, run, parts[i])
		}
	}
	if n, err := g.db.ActiveEvalTrials(ctx); err != nil || n != 3 {
		t.Fatalf("active = %d, %v; want a place per part", n, err)
	}
}

// The pre-start checks are asked again for every part, the shadow pass's
// own row counted once: a check that refuses them skips the whole pass.
func TestAShadowPassIsSkippedWhenItsPartsDoNotFitTheBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newReviewShadowFixture(t)
	f.max = 3
	var asked []EvalTrialCandidate
	f.checks = []EvalTrialCheck{func(_ context.Context, c EvalTrialCandidate) (string, error) {
		asked = append(asked, c)
		if c.Parts > 2 {
			return EvalBudgetSpent + ": trials_per_day 1 of 3 trials today", nil
		}
		return "", nil
	}}
	f.shadows.PassStarted(ctx, f.partedStart())
	p := f.pass(t, "scoped", 1)
	if p.State != store.ReviewShadowSkipped || !strings.HasPrefix(p.Reason, EvalBudgetSpent) || len(f.reviewer.runs) != 0 {
		t.Fatalf("shadow pass = %+v, runs %d", p, len(f.reviewer.runs))
	}
	if len(asked) != 2 || asked[0].Parts != 0 || asked[1].Parts != 3 || asked[1].Held != 1 {
		t.Fatalf("asked %+v", asked)
	}
	if parts, err := f.db.ReviewShadowPassParts(ctx, p.ID); err != nil || len(parts) != 0 {
		t.Fatalf("parts %+v, %v", parts, err)
	}
}
