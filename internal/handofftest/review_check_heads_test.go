package handofftest

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/service"
)

// A check item belongs to the head it failed on (LEG-719): a check that
// passes at a later head closes its item, whether the author answered it by
// a fix, a reply or not at all, and the Shipping page's Refresh reads the
// checks of an open loop's heads too, so its CI state is the current
// head's. Seen on cpave3/legato#470 and #486: a reply to main's go failure,
// then a rebase that passed, and the page said CI failing for good.

// failingCheckAwaitingAuthor is an agent-authored loop whose first pass
// posted a blocking finding on a head that fails go: open, waiting for its
// author with two items, the finding and k-12-go.
func failingCheckAwaitingAuthor(t *testing.T) (reviewRun, string) {
	t.Helper()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	r.worker.ReviewGitHub.SetChecks("bbb222", failingGo)
	view := r.start(t, agentAuthored)
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "One problem.", Findings: []service.SubmittedFinding{blockingFinding}})
	r.tick()
	if item := r.item(t, view.Run.TaskID, "k-12-go"); item.Closed {
		t.Fatalf("check item %+v", item)
	}
	got := oneShippingLoop(t, r.shipping(t))
	if !got.Open || got.Checks != service.ShippingChecksFailing || !slices.Equal(got.Layers[0].FailingChecks, []string{"go"}) {
		t.Fatalf("before the push: open %v, checks %q, layer %+v", got.Open, got.Checks, got.Layers[0])
	}
	return r, view.Run.TaskID
}

func TestARepliedCheckThatPassesAtANewHeadClosesOnRefresh(t *testing.T) {
	t.Parallel()
	r, task := failingCheckAwaitingAuthor(t)
	if err := service.AnswerReviewItem(context.Background(), r.worker.Store, "board-1", "k-12-go", service.AnswerReplied, "main's duplicate migration, fixed there.", r.worker.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.worker.ReviewGitHub.Push(12, "ccc333")
	r.worker.ReviewGitHub.SetChecks("ccc333", service.CheckResult{Name: "go", State: service.CheckPassing})

	got := oneShippingLoop(t, r.refreshShipping(t).ShippingView)
	if !got.Open || got.Checks == service.ShippingChecksFailing || len(got.Layers[0].FailingChecks) != 0 {
		t.Fatalf("after the refresh: open %v, checks %q, layer %+v", got.Open, got.Checks, got.Layers[0])
	}
	if item := r.item(t, task, "k-12-go"); !item.Closed {
		t.Fatalf("check item still open: %+v", item)
	}
	if again := oneShippingLoop(t, r.shipping(t)); again.Checks == service.ShippingChecksFailing {
		t.Fatalf("listed again: checks %q", again.Checks)
	}
}

// The loop's own read of the checks closes a replied item too, without a
// refresh.
func TestARepliedCheckThatPassesAtANewHeadClosesOnTheNextPoll(t *testing.T) {
	t.Parallel()
	r, task := failingCheckAwaitingAuthor(t)
	if err := service.AnswerReviewItem(context.Background(), r.worker.Store, "board-1", "k-12-go", service.AnswerReplied, "main's failure.", r.worker.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.worker.ReviewGitHub.Push(12, "ccc333")
	r.worker.ReviewGitHub.SetChecks("ccc333", service.CheckResult{Name: "go", State: service.CheckPassing})
	r.worker.Clock.Advance(5 * time.Minute)
	r.tick()
	r.tick()
	if item := r.item(t, task, "k-12-go"); !item.Closed {
		t.Fatalf("check item still open: %+v", item)
	}
	if got := oneShippingLoop(t, r.shipping(t)); got.Checks == service.ShippingChecksFailing {
		t.Fatalf("checks %q, layer %+v", got.Checks, got.Layers[0])
	}
}

func TestAnUnansweredCheckFixedByAPushClosesOnRefresh(t *testing.T) {
	t.Parallel()
	r, task := failingCheckAwaitingAuthor(t)
	r.worker.ReviewGitHub.Push(12, "ccc333")
	r.worker.ReviewGitHub.SetChecks("ccc333", service.CheckResult{Name: "go", State: service.CheckPassing})

	if got := oneShippingLoop(t, r.refreshShipping(t).ShippingView); got.Checks == service.ShippingChecksFailing {
		t.Fatalf("after the refresh: checks %q, layer %+v", got.Checks, got.Layers[0])
	}
	if item := r.item(t, task, "k-12-go"); !item.Closed {
		t.Fatalf("check item still open: %+v", item)
	}
}

func TestACheckStillFailingAtTheNewHeadStaysOpenOnRefresh(t *testing.T) {
	t.Parallel()
	r, task := failingCheckAwaitingAuthor(t)
	if err := service.AnswerReviewItem(context.Background(), r.worker.Store, "board-1", "k-12-go", service.AnswerReplied, "flaky.", r.worker.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.worker.ReviewGitHub.Push(12, "ccc333")
	r.worker.ReviewGitHub.SetChecks("ccc333", failingGo)

	got := oneShippingLoop(t, r.refreshShipping(t).ShippingView)
	if got.Checks != service.ShippingChecksFailing || !slices.Equal(got.Layers[0].FailingChecks, []string{"go"}) {
		t.Fatalf("after the refresh: checks %q, layer %+v", got.Checks, got.Layers[0])
	}
	if item := r.item(t, task, "k-12-go"); item.Closed {
		t.Fatalf("check item closed: %+v", item)
	}
}

// A check the new head fails and its base fails too is the base's
// (LEG-711): Refresh notes it on the base, and the page says the checks
// pass.
func TestACheckFailingOnTheBaseAtTheNewHeadIsNotedOnRefresh(t *testing.T) {
	t.Parallel()
	r, task := failingCheckAwaitingAuthor(t)
	r.worker.ReviewGitHub.Push(12, "ccc333")
	r.worker.ReviewGitHub.SetChecks("ccc333", failingGo)
	r.worker.ReviewGitHub.SetBaseChecks("main", failingGo)

	got := oneShippingLoop(t, r.refreshShipping(t).ShippingView)
	if got.Checks == service.ShippingChecksFailing || len(got.Layers[0].FailingChecks) != 0 || !slices.Equal(got.Layers[0].ChecksOnBase, []string{"go"}) {
		t.Fatalf("after the refresh: checks %q, layer %+v", got.Checks, got.Layers[0])
	}
	if item := r.item(t, task, "k-12-go"); !item.Closed || item.Answer != service.AnswerOnBase {
		t.Fatalf("check item %+v", item)
	}
}
