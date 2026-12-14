package handofftest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// The reviewer's brief as ReviewPassService writes it today, byte for byte
// (LEG-1064): each form a later change must keep or change on purpose.

// lastBrief is the brief the newest agent was given: a fresh reviewer's
// assignment.
func lastBrief(t *testing.T, w *Worker) string {
	t.Helper()
	spawns := w.Tmux.Spawned()
	if len(spawns) == 0 {
		t.Fatal("no agent started")
	}
	return briefOf(t, spawns[len(spawns)-1])
}

// names are the values a handoff fixture makes afresh each run.
func (r reviewed) names() map[string]string {
	return map[string]string{
		r.card: "<card>", strings.ToLower(r.card): "<card-lower>",
		r.taskID: "<main-task>", strings.ToLower(r.taskID): "<main-task-lower>",
	}
}

// runIDs are the values a review-loop run makes afresh each run.
func runIDs(view *store.WorkflowRunView) map[string]string {
	return map[string]string{view.Run.ID: "<run>", view.Run.TaskID: "<run-task>", strings.ToLower(view.Run.TaskID): "<run-task-lower>"}
}

// feedbackIDs are the IDs of every item of the handoff's feedback.
func (r reviewed) feedbackIDs(t *testing.T) []string {
	t.Helper()
	view, err := service.ReviewFeedback(context.Background(), r.worker.Store, r.card)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, item := range view.Items {
		ids = append(ids, item.ID)
	}
	return ids
}

// reviewSettings is a Runtime with the harness's review_passes, edited:
// skill is the default skill ("" for none), managed says it comes from
// Legato's skills folder (and the reviewer is Claude Code, which names
// such a skill apart), overlay gives the reviewer a writable overlay.
func reviewSettings(skill string, managed, overlay bool) func(service.ReviewPassOptions) service.ReviewPassOptions {
	return func(o service.ReviewPassOptions) service.ReviewPassOptions {
		config := func() service.ReviewPassConfig {
			c := ReviewPassOptions{}.config()
			c.Defaults.Skill = skill
			if managed {
				c.Defaults.Agent, c.Defaults.Model = "claude-code", ""
			}
			return c
		}
		o.Config = config
		o.Advert = func() *service.ReviewPassesAdvert {
			a := ReviewPassOptions{}.advert()
			a.Defaults = config().Defaults
			if managed {
				a.ManagedSkills = []string{skill}
			}
			return a
		}
		o.Overlay = func() bool { return overlay }
		return o
	}
}

func TestGoldenBriefPassOneOfAHandoff(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Describe(7, "Bound the login retries", "The retries had no bound.\n\n## Testing\n\nRan the login tests ten times.")
	r.finish(t)
	assertGolden(t, "brief-pass-1-handoff", scrub(lastBrief(t, r.worker), r.names()))
}

func TestGoldenBriefPassOneWithAManagedSkillAndAnOverlay(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{Runtime: reviewSettings("3-tier-review", true, true)})
	view := r.startLoop(t, pr12)
	r.tick()
	assertGolden(t, "brief-pass-1-managed-skill-overlay", scrub(lastBrief(t, r.worker), runIDs(view)))
}

func TestGoldenBriefPassOneWithNoSkill(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{Runtime: reviewSettings("", false, false)})
	view := r.startLoop(t, pr12)
	r.tick()
	assertGolden(t, "brief-pass-1-no-skill", scrub(lastBrief(t, r.worker), runIDs(view)))
}

func TestGoldenBriefPassOneOfAStackOfThree(t *testing.T) {
	t.Parallel()
	r := newStackRun(t)
	view := r.startLoop(t, middleOfStack)
	r.tick()
	assertGolden(t, "brief-pass-1-stack-of-three", scrub(lastBrief(t, r.worker), runIDs(view)))
}

func TestGoldenBriefPassOneOfAPRScopeLoop(t *testing.T) {
	t.Parallel()
	r := newStackRun(t)
	view := r.startLoop(t, map[string]string{"repo": "acme/widget", "pr_number": "22", "scope": "pr"})
	r.tick()
	assertGolden(t, "brief-pass-1-pr-scope", scrub(lastBrief(t, r.worker), runIDs(view)))
}

// A later pass: comments from people and bots, the author's answers to
// them, and two earlier blocking findings to rule on, one answered with a
// note and one without.
func TestGoldenBriefALaterPass(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.finish(t)
	result, err := r.submit(t, service.ReviewSubmission{Summary: "Two bugs.", Findings: []service.SubmittedFinding{
		{PR: 7, Severity: "blocking", Title: "Retries never stop", Body: "The loop has no bound.", FailureScenario: "A login while the server is down never returns.", Place: &service.ReviewPlace{Path: "login.go", Line: 20}},
		{PR: 7, Severity: "blocking", Title: "The session is not cleared", Body: "Logout keeps the cookie.", FailureScenario: "The next person at the machine is signed in."},
		{PR: 7, Severity: "nit", Title: "Name it", Body: "Call it maxRetries."},
	}})
	if err != nil {
		t.Fatal(err)
	}
	r.tick()
	r.worker.ReviewGitHub.SetComments(7, ownersReview, botComment)
	r.tick()
	r.worker.Clock.Advance(3 * time.Minute)
	r.tick()
	r.answer(t, result.Findings[0], service.AnswerFixed, "bounded the retries")
	r.answer(t, result.Findings[1], service.AnswerFixed, "")
	r.answer(t, "c-r-1", service.AnswerFixed, "split it into retry.go")
	r.answer(t, "c-i-501", service.AnswerReplied, "a nil name cannot reach it")
	for _, id := range r.feedbackIDs(t) {
		if id != result.Findings[0] && id != result.Findings[1] && id != "c-r-1" && id != "c-i-501" {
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
	names := r.names()
	names[result.Findings[0]], names[result.Findings[1]], names[result.Findings[2]] = "<finding-1>", "<finding-2>", "<finding-3>"
	assertGolden(t, "brief-pass-2-later", scrub(lastBrief(t, r.worker), names))
}
