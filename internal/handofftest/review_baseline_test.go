package handofftest

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// LEG-1067: a pass's baseline is decided once, when it starts, by the
// loop's Baseline module, and recorded with the pass and its preset's
// digest; the brief reads what was recorded.

// toPassTwo runs a handoff's pass 1 to a posted blocking finding, then the
// author's fix to pass 2.
func toPassTwo(t *testing.T, r reviewed) {
	t.Helper()
	toPassTwoAfter(t, r, nil)
}

// toPassTwoAfter is toPassTwo, calling afterStart (when set) once pass 1
// has started.
func toPassTwoAfter(t *testing.T, r reviewed, afterStart func()) {
	t.Helper()
	r.finish(t)
	if afterStart != nil {
		afterStart()
	}
	result, err := r.submit(t, service.ReviewSubmission{Summary: "A bug.", Findings: []service.SubmittedFinding{
		{PR: 7, Severity: "blocking", Title: "Retries never stop", Body: "The loop has no bound.", FailureScenario: "A login while the server is down never returns.", Place: &service.ReviewPlace{Path: "login.go", Line: 20}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	r.tick()
	for _, id := range r.feedbackIDs(t) {
		if id == result.Findings[0] {
			r.answer(t, id, service.AnswerFixed, "bounded the retries")
		} else {
			r.answer(t, id, service.AnswerSkipped, "")
		}
	}
	r.worker.Checkout.Commit(r.branch, "bbb222")
	r.worker.ReviewGitHub.OpenPR(7, r.branch, "bbb222")
	r.tick()
	r.finish(t)
	if loop := r.loop(t); loop.Pass != 2 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("loop %+v; want pass 2 reviewing", loop)
	}
}

func TestEachPassRecordsItsBaselineAndItsPresetsDigest(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	toPassTwo(t, r)
	v1, err := service.BuiltinReviewModules().Resolve(service.LegatoV1ReviewPreset())
	if err != nil {
		t.Fatal(err)
	}
	for n, want := range map[int]int{1: 0, 2: 1} {
		p := r.pass(t, n)
		if p.BaselinePass == nil || *p.BaselinePass != want {
			t.Errorf("pass %d recorded baseline %v, want %d", n, p.BaselinePass, want)
		}
		if p.PresetDigest == nil || *p.PresetDigest != v1.Digest() {
			t.Errorf("pass %d recorded digest %v, want legato-v1's %s", n, p.PresetDigest, v1.Digest())
		}
	}
	if brief := lastBrief(t, r.worker); !strings.Contains(brief, "## Since the last pass") {
		t.Fatalf("pass 2's brief does not review since pass 1:\n%s", brief)
	}
}

// fullBaseline is a Baseline module that reviews every pass in full.
type fullBaseline struct{}

func (fullBaseline) Baseline(context.Context, service.ReviewBaselineInput) (service.ReviewBaseline, error) {
	return service.ReviewBaseline{}, nil
}

func TestTheBriefReadsTheBaselineTheLoopsModuleDecided(t *testing.T) {
	t.Parallel()
	modules := service.NewReviewModuleRegistry()
	for _, m := range service.BuiltinReviewModules().Modules() {
		if m.Stage == service.ReviewBaselineStage {
			m.Impl = fullBaseline{}
		}
		if err := modules.Register(m); err != nil {
			t.Fatal(err)
		}
	}
	r := newReviewed(t, ReviewPassOptions{Runtime: func(o service.ReviewPassOptions) service.ReviewPassOptions {
		o.Config, o.Advert = ReviewPassOptions{}.config, ReviewPassOptions{}.advert
		o.ReviewModules = modules
		return o
	}})
	toPassTwo(t, r)
	if p := r.pass(t, 2); p.BaselinePass == nil || *p.BaselinePass != 0 {
		t.Fatalf("pass 2 recorded baseline %v, want 0", p.BaselinePass)
	}
	if brief := lastBrief(t, r.worker); strings.Contains(brief, "## Since the last pass") {
		t.Fatalf("pass 2's brief reviews since an earlier pass, not in full:\n%s", brief)
	}
}
