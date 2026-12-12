package handofftest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// LEG-1092: a shadow pass's reviewer runs in its variant's slot on the
// loop's card, marked shadow, read-only; its submit_review goes to its
// shadow pass and never to the real one; pass 2 resumes its pass-1
// conversation.

func newLiveShadowed(t *testing.T) *shadowed {
	t.Helper()
	return newShadowedWith(t, 2, func(agents service.AgentService) service.ShadowReviewer {
		return service.NewShadowReviewer(agents.(service.ShadowReviewerAgents))
	})
}

var shadowSlot = service.ReviewShadowSlot("annotated")

// shadowReviewer is the running shadow reviewer of the variant annotated.
func (s *shadowed) shadowReviewer(t *testing.T) *store.AgentSession {
	t.Helper()
	session, err := s.worker.Store.GetAgentSessionInSlot(context.Background(), s.card, shadowSlot)
	if err != nil {
		t.Fatalf("no shadow reviewer runs: %v", err)
	}
	return session
}

func (s *shadowed) submitShadow(t *testing.T, sub service.ReviewSubmission) (service.ReviewSubmitResult, error) {
	t.Helper()
	result, err := s.worker.Reviews.Submit(context.Background(), s.card, s.shadowReviewer(t).ExecutionID, sub)
	s.worker.Settle()
	return result, err
}

var shadowFinding = service.ReviewSubmission{Summary: "A bug.", Findings: []service.SubmittedFinding{{PR: 7, Severity: "blocking",
	Title: "Retries never stop", Body: "The loop has no bound.", FailureScenario: "A login while the server is down never returns.",
	Place: &service.ReviewPlace{Path: "login.go", Line: 20}}}}

// Acceptance: a shadow reviewer's submission never changes the real pass.
// It is checked by its own preset's Submission rules (a refusal noted
// nowhere on the real pass) and its review captured on its shadow pass;
// the real pass still reviews, posts nothing and records no finding, and
// the real reviewer's own submission still completes it.
func TestAShadowReviewersSubmissionNeverChangesTheRealPass(t *testing.T) {
	t.Parallel()
	s := newLiveShadowed(t)
	ctx := context.Background()
	s.finish(t)
	shadow := s.shadowReviewer(t)
	if mark, err := s.worker.Store.ExecutionEvalMark(ctx, shadow.ExecutionID); err != nil || mark != store.ExecutionEvalShadow {
		t.Fatalf("the shadow reviewer's mark = %q, %v", mark, err)
	}
	if readOnly, err := s.worker.Store.ExecutionReadOnly(ctx, shadow.ExecutionID); err != nil || !readOnly {
		t.Fatalf("the shadow reviewer is read-only %v, %v", readOnly, err)
	}
	if passes := s.shadowPasses(t); len(passes) != 1 || passes[0].State != store.ReviewShadowReviewing || passes[0].ExecutionID != shadow.ExecutionID {
		t.Fatalf("shadow passes %+v; want pass 1 reviewing as %s", passes, shadow.ExecutionID)
	}
	before := s.pass(t, 1)

	bad := shadowFinding
	bad.Findings = []service.SubmittedFinding{{PR: 7, Severity: "blocking", Title: "No scenario", Body: "x"}}
	var refused *service.ReviewSubmissionError
	if _, err := s.submitShadow(t, bad); !errors.As(err, &refused) {
		t.Fatalf("a shadow submission its rules refuse: %v", err)
	}
	if _, err := s.submitShadow(t, shadowFinding); err != nil {
		t.Fatal(err)
	}

	after := s.pass(t, 1)
	if after.State != service.ReviewPassReviewing || after.Verdict != before.Verdict || after.Summary != before.Summary ||
		after.ExecutionID != before.ExecutionID || shadowText(after.Manifest) != shadowText(before.Manifest) {
		t.Fatalf("the real pass changed:\nbefore %+v\nafter  %+v", before, after)
	}
	if findings, err := s.worker.Store.ListHandoffReviewFindings(ctx, s.card); err != nil || len(findings) != 0 {
		t.Fatalf("the real loop has findings %+v, %v", findings, err)
	}
	if posted := s.worker.ReviewGitHub.Posted(); len(posted) != 0 {
		t.Fatalf("posted %+v", posted)
	}
	if loop := s.loop(t); loop.Phase != service.ReviewPhaseReviewing || loop.Pass != 1 {
		t.Fatalf("loop = %+v", loop)
	}
	captured := s.shadowPasses(t)[0]
	if captured.State != store.ReviewShadowCaptured || !strings.Contains(shadowText(captured.Review), "Retries never stop") ||
		!strings.Contains(shadowText(captured.Submission), "Retries never stop") {
		t.Fatalf("shadow pass = %+v", captured)
	}
	if _, err := s.worker.Store.GetAgentSessionInSlot(ctx, s.card, shadowSlot); err == nil {
		t.Fatal("the shadow reviewer still runs after its review was captured")
	}
	// A second submission of a captured shadow pass is refused.
	if _, err := s.worker.Reviews.Submit(ctx, s.card, shadow.ExecutionID, shadowFinding); err == nil {
		t.Fatal("a captured shadow pass took a second submission")
	}

	if _, err := s.submit(t, shadowFinding); err != nil {
		t.Fatalf("the real reviewer's submission: %v", err)
	}
	if posted := s.worker.ReviewGitHub.Posted(); len(posted) != 1 {
		t.Fatalf("posted %d reviews; want the real pass's", len(posted))
	}
}

// Acceptance: the shadow reviewer's slot and execution appear in no agent
// list; the real reviewer's do.
func TestAShadowReviewerIsInNoAgentList(t *testing.T) {
	t.Parallel()
	s := newLiveShadowed(t)
	s.finish(t)
	shadow := s.shadowReviewer(t)
	agents, err := s.worker.Agents.ListAgents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var reviewer bool
	for _, a := range agents {
		if service.IsShadowReviewerSlot(a.Slot) || a.ExecutionID == shadow.ExecutionID {
			t.Fatalf("the agent list shows the shadow reviewer: %+v", a)
		}
		reviewer = reviewer || a.Slot == service.SlotReviewer
	}
	if !reviewer {
		t.Fatalf("the real reviewer is not listed: %+v", agents)
	}
}

// Acceptance: shadow pass 2 resumes the pass-1 conversation of its
// variant's reviewer, as the real reviewer does.
func TestShadowPassTwoResumesThePassOneConversation(t *testing.T) {
	t.Parallel()
	s := newLiveShadowed(t)
	ctx := context.Background()
	toPassTwoAfter(t, s.reviewed, func() {
		shadow := s.shadowReviewer(t)
		cwd := s.worker.Tmux.Spawned()[0].WorkDir
		if _, err := s.worker.Store.RecordTaskNativeSession(ctx, s.card, shadow.ID, shadow.ExecutionID, shadow.AgentKind, "shadow-conversation", cwd, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.submitShadow(t, shadowFinding); err != nil {
			t.Fatal(err)
		}
	})
	passes := s.shadowPasses(t)
	if len(passes) != 2 || passes[1].State != store.ReviewShadowReviewing || passes[1].BaselinePass != 1 {
		t.Fatalf("shadow passes %+v", passes)
	}
	var resumed bool
	for _, spawn := range s.worker.Tmux.Spawned() {
		if spawn.Name == service.AgentTmuxSession(s.card, shadowSlot) && strings.Contains(strings.Join(spawn.Env, "\n"), "LEGATO_RESUME_SESSION_ID=shadow-conversation") {
			resumed = true
		}
	}
	if !resumed {
		t.Fatalf("shadow pass 2 did not resume the pass-1 conversation: %+v", s.worker.Tmux.Spawned())
	}
	if s.shadowReviewer(t).ExecutionID != passes[1].ExecutionID {
		t.Fatal("shadow pass 2 does not name its reviewer's execution")
	}
}

func shadowText(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
