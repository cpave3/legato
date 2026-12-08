package handofftest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// usageNow records one model request of a slot's running agent, made now,
// and returns the attribution it got. It is how a transcript's request or a
// Chimera report lands, whichever step the agent is on.
func (r reviewRun) usageNow(t *testing.T, taskID, slot string) store.UsageSpan {
	t.Helper()
	ctx := context.Background()
	session, err := r.worker.Store.GetAgentSessionInSlot(ctx, taskID, slot)
	if err != nil {
		t.Fatalf("no %s agent on %s: %v", slot, taskID, err)
	}
	// A span and a request in the same millisecond are still in order.
	time.Sleep(2 * time.Millisecond)
	id := fmt.Sprintf("req-%d", time.Now().UnixNano())
	if err := r.worker.Store.RecordUsageEvents(ctx, []store.UsageEvent{{ExecutionID: session.ExecutionID, At: time.Now(), Tool: "claude-code",
		Model: id, RequestID: id, InputTokens: 1}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	sums, err := r.worker.Store.QueryUsage(ctx, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	spans, err := r.worker.Store.UsageSpans(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, sum := range sums {
		if sum.Model == id {
			return spans[sum.SpanID]
		}
	}
	t.Fatal("the request was not recorded")
	return store.UsageSpan{}
}

// One delivery-core run: the card's agent builds, a reviewer reviews in the
// nested review-loop, the same agent fixes the findings, another pass
// approves, and the same agent answers the steward. Each lands on its own
// workflow, step, role and task, and rolls up to the step that called it.
func TestADeliveryRunsUsageIsAttributedToItsSteps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := launchShip(t, ReviewPassOptions{})
	type want struct{ workflow, step, root, rootStep, role string }
	check := func(what string, got store.UsageSpan, want want) {
		t.Helper()
		if got.Workflow != want.workflow || service.FoldUsageStep(got.StepPath) != want.step || got.RootWorkflow != want.root ||
			got.RootStepPath != want.rootStep || got.Role != want.role || got.TaskID != "LEG-7" || got.TaskKey != "LEG-7" || got.Repo != "acme/widget" ||
			got.RootRunID != s.parent.Run.ID || got.Digest == "" || got.RootDigest == "" {
			t.Fatalf("%s: %+v, want %+v", what, got, want)
		}
	}
	check("build", s.usageNow(t, "LEG-7", "main"), want{"ticket-to-merged-pr", "implement", "ticket-to-merged-pr", "implement", "author"})

	// The spawn and the step that made it are one attribution.
	if spans, err := s.worker.Store.UsageSpans(ctx); err != nil || len(spans) != 1 {
		t.Fatalf("spans = %+v, %v; want one", spans, err)
	}
	s.reportPR(t)
	s.tick()
	host := s.child(t).Run.TaskID
	// The reviewer runs on the card, LEG-7, and is still attributed to the
	// review loop's pass (LEG-774).
	if card := s.cardOf(t, host); card != "LEG-7" {
		t.Fatalf("the reviewer runs on %s, want the card LEG-7", card)
	}
	reviewer := s.usageNow(t, s.cardOf(t, host), "reviewer")
	check("pass 1", reviewer, want{"review-loop", "review/*/pass", "ticket-to-merged-pr", "review", "reviewer"})
	if reviewer.Pass != 1 || reviewer.LoopID == "" || reviewer.StepPath != "review/0/pass" || reviewer.RunID != s.child(t).Run.ID {
		t.Fatalf("pass 1 = %+v", reviewer)
	}
	s.submit(t, host, service.ReviewSubmission{Summary: "One problem.", Findings: []service.SubmittedFinding{blockingFinding}})
	s.tick()
	s.tick()
	author := s.usageNow(t, "LEG-7", "main")
	check("author's round", author, want{"review-loop", "review/*/author", "ticket-to-merged-pr", "review", "author"})
	if author.LoopID != reviewer.LoopID || author.Pass != 1 {
		t.Fatalf("author's round = %+v", author)
	}

	finding := s.findings(t, host)[0].ID
	if err := service.AnswerReviewItem(ctx, s.worker.Store, "LEG-7", finding, "fixed", "guarded", s.worker.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	s.worker.ReviewGitHub.Push(12, "ccc333")
	s.tick()
	s.worker.Clock.Advance(3 * time.Minute)
	s.tick()
	second := s.usageNow(t, s.cardOf(t, host), "reviewer")
	check("pass 2", second, want{"review-loop", "review/*/pass", "ticket-to-merged-pr", "review", "reviewer"})
	if second.Pass != 2 || second.StepPath != "review/1/pass" {
		t.Fatalf("pass 2 = %+v", second)
	}
	s.submit(t, host, service.ReviewSubmission{Summary: "Fixed.", Rulings: []service.SubmittedRuling{{Finding: finding, Status: "resolved", Reason: "guarded"}}})
	s.tick()
	s.tick()
	if child := s.child(t); !s.watching(t, child) {
		t.Fatalf("the steward is not watching: %s", stepStates(child))
	}
	s.worker.ReviewGitHub.SetChecks("ccc333", failingGo)
	s.watchTick()
	s.worker.Clock.Advance(3 * time.Minute)
	s.tick()
	check("steward", s.usageNow(t, "LEG-7", "main"), want{"review-loop", "steward/*/watch", "ticket-to-merged-pr", "review", "steward"})

	// Once the loop closed, its author's step had long ended: a kept agent's
	// later requests are not that step's (LEG-908), so they go to a span of
	// the task and role with no run.
	rec, err := s.worker.Store.CurrentReviewLoop(ctx, host)
	if err != nil || rec == nil {
		t.Fatal(err)
	}
	if _, err := s.worker.Reviews.Close(ctx, rec.ID, service.ReviewOutcomeEnded); err != nil {
		t.Fatal(err)
	}
	after := s.usageNow(t, "LEG-7", "main")
	if after.RunID != "" || after.Workflow != "" || after.StepPath != "" || after.RootRunID != "" || after.Role != "author" || after.TaskID != "LEG-7" {
		t.Fatalf("after the review: %+v, want the task's author with no run or step", after)
	}
}
