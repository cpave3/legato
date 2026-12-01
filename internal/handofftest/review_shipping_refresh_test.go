package handofftest

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// The Shipping page's Refresh (LEG-714): POST /api/shipping/refresh reads
// GitHub again for every pull request the page lists, as the reviewer App
// in one read per loop, keeps what it read on the loop's records, and
// answers with the list. A loop whose pull requests have all merged or
// closed leaves the active list at once, before its loop catches up.

// refreshShipping is POST /api/shipping/refresh on the worker's web server.
func (r reviewRun) refreshShipping(t *testing.T) service.ShippingRefresh {
	t.Helper()
	r.workOut(t)
	resp := r.worker.Do(http.MethodPost, "/api/shipping/refresh", r.worker.WebToken(), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/shipping/refresh: %d", resp.StatusCode)
	}
	var refresh service.ShippingRefresh
	if err := json.NewDecoder(resp.Body).Decode(&refresh); err != nil {
		t.Fatal(err)
	}
	return refresh
}

// waitingForMerge is a loop approved without a steward whose caller waits
// at a gate for the merge.
func waitingForMerge(t *testing.T) reviewRun {
	t.Helper()
	r := newReviewRun(t, ReviewPassOptions{})
	parent := r.startFile(t, shipWithoutSteward, map[string]string{"repo": "acme/widget", "pr_number": "12"})
	r.runs.Open(context.Background())
	r.tick()
	child := r.childOf(t, r.show(t, parent.Run.ID), "review")
	r.submit(t, child.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	r.tick()
	r.tick()
	r.worker.Settle()
	if got := oneShippingLoop(t, r.shipping(t)); got.Phase != service.ShippingWaitingForMerge {
		t.Fatalf("not waiting for the merge: %+v", got)
	}
	return r
}

func TestShippingRefreshReadsGitHubAndAMergedPullRequestLeavesTheActiveList(t *testing.T) {
	t.Parallel()
	r := waitingForMerge(t)
	r.worker.ReviewGitHub.MergePR(12)

	// Without a refresh the page shows what Legato last read: no steward
	// watches this loop, so nothing has read the merge.
	if got := oneShippingLoop(t, r.shipping(t)); got.Phase != service.ShippingWaitingForMerge {
		t.Fatalf("before the refresh: %+v", got)
	}

	refreshed := r.refreshShipping(t)
	if refreshed.RefreshedAt == "" || len(refreshed.Errors) != 0 {
		t.Fatalf("refreshed at %q, errors %+v", refreshed.RefreshedAt, refreshed.Errors)
	}
	got := oneShippingLoop(t, refreshed.ShippingView)
	if got.Phase != service.ShippingEnded || got.Outcome != service.ReviewOutcomeMerged || got.Open || !got.Settling {
		t.Fatalf("after the refresh: phase %q, outcome %q, open %v, settling %v", got.Phase, got.Outcome, got.Open, got.Settling)
	}
	if got.Layers[0].State != "merged" {
		t.Fatalf("layer %+v", got.Layers[0])
	}

	// The read is kept: the list says the same without another refresh.
	if again := oneShippingLoop(t, r.shipping(t)); again.Phase != service.ShippingEnded || again.Outcome != service.ReviewOutcomeMerged {
		t.Fatalf("listed again: %+v", again)
	}
}

func TestShippingRefreshEndsAnOpenLoopWhosePullRequestClosed(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	r.startLoop(t, agentAuthored)
	r.runs.Open(context.Background())
	r.tick()
	if got := oneShippingLoop(t, r.shipping(t)); got.Phase != service.ShippingReviewing {
		t.Fatalf("not reviewing: %+v", got)
	}

	r.worker.ReviewGitHub.ClosePR(12)
	got := oneShippingLoop(t, r.refreshShipping(t).ShippingView)
	if got.Phase != service.ShippingEnded || got.Outcome != service.ReviewOutcomeClosed || !got.Settling || got.NeedsYou || len(got.Actions) != 0 {
		t.Fatalf("after the refresh: %+v", got)
	}
}

func TestShippingRefreshSaysWhenGitHubRefusedItsRead(t *testing.T) {
	t.Parallel()
	r := waitingForMerge(t)
	retry := r.worker.Clock.Now().Add(10 * time.Minute)
	r.worker.ReviewGitHub.FailWatches("acme/widget", &service.GitHubRateLimit{Installation: "github-reviewer@acme", Status: 403, Message: "API rate limit exceeded", Reset: retry, RetryAt: retry})

	refreshed := r.refreshShipping(t)
	if len(refreshed.Errors) != 1 {
		t.Fatalf("errors %+v", refreshed.Errors)
	}
	if e := refreshed.Errors[0]; e.Code != service.ShippingRefreshRateLimited || e.Repo != "acme/widget" || e.RetryAt != retry.UTC().Format(time.RFC3339) || e.Message == "" {
		t.Fatalf("error %+v", e)
	}
	// What Legato last read still stands.
	if got := oneShippingLoop(t, refreshed.ShippingView); got.Phase != service.ShippingWaitingForMerge {
		t.Fatalf("after a refused read: %+v", got)
	}

	r.worker.ReviewGitHub.FailWatches("acme/widget", &service.GitHubError{Status: 502, Message: "Bad Gateway"})
	r.worker.Clock.Advance(time.Minute)
	if e := r.refreshShipping(t).Errors; len(e) != 1 || e[0].Code != service.ShippingRefreshUnreachable {
		t.Fatalf("errors %+v", e)
	}
}

// Refresh reads GitHub at most once in ShippingRefreshGap: a second press,
// or a second phone, gets the read just made.
func TestShippingRefreshReadsGitHubAtMostOnceInItsGap(t *testing.T) {
	t.Parallel()
	r := waitingForMerge(t)
	first := r.refreshShipping(t)
	watches := r.worker.ReviewGitHub.Watches()
	second := r.refreshShipping(t)
	if r.worker.ReviewGitHub.Watches() != watches || second.RefreshedAt != first.RefreshedAt {
		t.Fatalf("read again within the gap: %d watches (was %d), at %q (was %q)", r.worker.ReviewGitHub.Watches(), watches, second.RefreshedAt, first.RefreshedAt)
	}
	r.worker.Clock.Advance(service.ShippingRefreshGap)
	if third := r.refreshShipping(t); r.worker.ReviewGitHub.Watches() == watches || third.RefreshedAt == first.RefreshedAt {
		t.Fatalf("not read after the gap: at %q", third.RefreshedAt)
	}
}

// A loop approved without a steward whose caller waits at a gate is polled
// by nothing once it closes: Refresh's read is what keeps its readiness
// true. Its checks are the steward's counted ones, and a push past the
// approved head is no longer ready to merge (review finding on #472).
func TestShippingRefreshKeepsAWaitingLoopsChecksAndHeadTrue(t *testing.T) {
	t.Parallel()
	r := waitingForMerge(t)
	ctx := context.Background()
	loop := oneShippingLoop(t, r.shipping(t))
	if layers, _ := r.worker.Store.ListReviewLoopPRs(ctx, loop.LoopID); layers[0].CleanHead != "bbb222" {
		t.Fatalf("clean head %q", layers[0].CleanHead)
	}
	// No card tracks its pull request: it says so, until its card is chosen.
	if !loop.Untied || loop.Work != nil || loop.NeedsYou || loop.Ready {
		t.Fatalf("untied: %+v", loop)
	}
	if err := r.worker.Store.CreateTask(ctx, store.Task{ID: "board-9", Title: "Ship it", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	if err := service.NewWorkEngine(r.worker.Store, service.WorkEngineOptions{}).ChooseCard(ctx, service.WorkCaller{Kind: service.WorkFromOperator}, "board-9", store.WorkLinkLoop, loop.LoopID); err != nil {
		t.Fatal(err)
	}

	r.worker.ReviewGitHub.SetChecks("bbb222", service.CheckResult{Name: "go", State: service.CheckPending})
	got := oneShippingLoop(t, r.refreshShipping(t).ShippingView)
	if got.Phase != service.ShippingWaitingForMerge || got.Checks != service.ShippingChecksPending || got.HeadMoved || got.NeedsYou || got.Ready || got.Work.State != service.WorkLanding {
		t.Fatalf("checks running: phase %q, checks %q, head moved %v, needs you %v", got.Phase, got.Checks, got.HeadMoved, got.NeedsYou)
	}

	r.worker.ReviewGitHub.SetChecks("bbb222", failingGo)
	r.worker.Clock.Advance(service.ShippingRefreshGap)
	got = oneShippingLoop(t, r.refreshShipping(t).ShippingView)
	if got.Checks != service.ShippingChecksFailing || !slices.Equal(got.Layers[0].FailingChecks, []string{"go"}) || !got.NeedsYou || got.Work.Decision.Verb != "Merge #12 despite go failing" {
		t.Fatalf("checks failing: checks %q, layer %+v, needs you %v", got.Checks, got.Layers[0], got.NeedsYou)
	}
	// The list says the same without another read.
	if again := oneShippingLoop(t, r.shipping(t)); again.Checks != service.ShippingChecksFailing {
		t.Fatalf("listed again: checks %q", again.Checks)
	}

	r.worker.ReviewGitHub.Push(12, "ccc333")
	r.worker.ReviewGitHub.SetChecks("ccc333", service.CheckResult{Name: "go", State: service.CheckPassing})
	r.worker.Clock.Advance(service.ShippingRefreshGap)
	got = oneShippingLoop(t, r.refreshShipping(t).ShippingView)
	if !got.HeadMoved || got.NeedsYou || got.Ready || got.Work.State != service.WorkBuilding || got.Checks != service.ShippingChecksPassing {
		t.Fatalf("pushed: head moved %v, needs you %v, checks %q, work %+v", got.HeadMoved, got.NeedsYou, got.Checks, got.Work)
	}
}
