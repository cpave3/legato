package handofftest

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// LEG-1082: a preset with the config-fingerprint and base-moved Widening
// modules reviews a later pass in full when what the reviewer runs with
// changed, or a layer was retargeted, since its baseline pass, and says
// why; a plain push widens nothing.

// skillHashes is the reviewer skill's hash as a test sets it.
type skillHashes struct {
	mu   sync.Mutex
	hash string
}

func (s *skillHashes) set(hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hash = hash
}

func (s *skillHashes) get(context.Context, service.ReviewPassSettings) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hash, nil
}

// newWidened is a handoff reviewed under legato-v1 with both widening
// modules.
func newWidened(t *testing.T) (reviewed, *skillHashes) {
	t.Helper()
	spec := service.LegatoV1ReviewPreset()
	spec.Name = "widened"
	spec.Stages[service.ReviewWideningStage] = []service.ReviewModuleChoice{{Module: "config-fingerprint"}, {Module: "base-moved"}}
	preset, err := service.BuiltinReviewModules().Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	skills := &skillHashes{hash: "sha256:one"}
	r := newReviewed(t, ReviewPassOptions{
		Presets: func(context.Context, string) (service.ResolvedReviewPreset, error) { return preset, nil },
		Runtime: func(o service.ReviewPassOptions) service.ReviewPassOptions {
			o.Config, o.Advert = ReviewPassOptions{}.config, ReviewPassOptions{}.advert
			o.SkillHash = skills.get
			return o
		},
	})
	return r, skills
}

func TestAPassWhoseSkillChangedIsReviewedInFullAndSaysWhy(t *testing.T) {
	t.Parallel()
	r, skills := newWidened(t)
	finding := changesPass(t, r, "The loop has no bound.")
	r.answer(t, finding, service.AnswerFixed, "bounded the retries")
	skills.set("sha256:two")
	r.worker.Checkout.Commit(r.branch, "bbb222")
	r.worker.Checkout.Change("bbb222", "login.go", 18, 24)
	r.worker.ReviewGitHub.OpenPR(7, r.branch, "bbb222")
	r.tick()
	r.finish(t)

	why := "the skill 3-tier-review changed since pass 1"
	brief := lastBrief(t, r.worker)
	for _, want := range []string{"Legato widened it to review in full: " + why, "every pull request in full", "## Earlier blocking findings to rule on"} {
		if !strings.Contains(brief, want) {
			t.Errorf("pass 2's brief lacks %q:\n%s", want, brief)
		}
	}
	if strings.Contains(brief, "## Since the last pass") {
		t.Errorf("pass 2's brief reviews since pass 1:\n%s", brief)
	}
	m := manifestOf(t, r.pass(t, 2))
	if !m.Widening.Full || len(m.Widening.Reasons) != 1 || m.Widening.Reasons[0] != (service.ReviewManifestReason{Module: "config-fingerprint", Reason: why}) {
		t.Fatalf("widening = %+v", m.Widening)
	}
	if m.Baseline.Pass != 1 {
		t.Errorf("the manifest's baseline = %+v; the Baseline module's choice is kept", m.Baseline)
	}
	// Reviewed in full, D3 refuses nothing: a blocking finding on a line
	// that did not change since pass 1 stands.
	old := service.SubmittedFinding{PR: 7, Severity: "blocking", Title: "The session is not cleared", Body: "x",
		FailureScenario: "y", Place: &service.ReviewPlace{Path: "login.go", Line: 5}}
	result, err := r.submit(t, service.ReviewSubmission{Summary: "s", Findings: []service.SubmittedFinding{old},
		Rulings: []service.SubmittedRuling{{Finding: finding, Status: "resolved", Reason: "the retries are bounded"}}})
	if err != nil || result.Verdict != service.VerdictChanges {
		t.Fatalf("submit = %+v, %v", result, err)
	}
}

func TestARetargetedLayerWidensThePass(t *testing.T) {
	t.Parallel()
	r, _ := newWidened(t)
	finding := changesPass(t, r, "The loop has no bound.")
	r.answer(t, finding, service.AnswerFixed, "bounded the retries")
	r.worker.Checkout.Commit(r.branch, "bbb222")
	r.worker.ReviewGitHub.OpenPR(7, r.branch, "bbb222")
	r.worker.ReviewGitHub.Retarget(7, "release")
	r.tick()
	r.finish(t)
	why := "#7 was retargeted from main to release since pass 1"
	m := manifestOf(t, r.pass(t, 2))
	if !m.Widening.Full || len(m.Widening.Reasons) != 1 || m.Widening.Reasons[0] != (service.ReviewManifestReason{Module: "base-moved", Reason: why}) {
		t.Fatalf("widening = %+v", m.Widening)
	}
	if brief := lastBrief(t, r.worker); !strings.Contains(brief, why) {
		t.Fatalf("pass 2's brief does not say why:\n%s", brief)
	}
}

func TestAPlainPushWidensNothing(t *testing.T) {
	t.Parallel()
	r, _ := newWidened(t)
	finding := changesPass(t, r, "The loop has no bound.")
	r.answer(t, finding, service.AnswerFixed, "bounded the retries")
	r.worker.Checkout.Commit(r.branch, "bbb222")
	r.worker.ReviewGitHub.OpenPR(7, r.branch, "bbb222")
	r.tick()
	r.finish(t)
	p := r.pass(t, 2)
	if m := manifestOf(t, p); m.Widening.Full || len(m.Widening.Reasons) != 0 {
		t.Fatalf("widening = %+v", m.Widening)
	}
	if p.ConfigFingerprint == nil || !strings.Contains(*p.ConfigFingerprint, `"skill_hash":"sha256:one"`) {
		t.Fatalf("pass 2 recorded fingerprint %v", p.ConfigFingerprint)
	}
	if brief := lastBrief(t, r.worker); !strings.Contains(brief, "## Since the last pass") || strings.Contains(brief, "widened") {
		t.Fatalf("pass 2's brief does not review since pass 1:\n%s", brief)
	}
}
