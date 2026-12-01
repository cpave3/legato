package handofftest

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// Where a pull request stands, as every API reports it (LEG-725): one read
// of GitHub, one verdict.

// trackLayer makes the board author's card track the loop's pull request.
func trackLayer(t *testing.T, r reviewRun) {
	t.Helper()
	ctx, meta := context.Background(), &store.PRMeta{Repo: "acme/widget", Branch: "feature", PRNumber: 12, State: "OPEN"}
	if _, err := service.AddTaskBranches(ctx, r.worker.Store, "board-1", "acme/widget", []string{"feature"}); err != nil {
		t.Fatal(err)
	}
	if err := r.worker.Store.SetTaskBranchPR(ctx, "board-1", "acme/widget", "feature", meta); err != nil {
		t.Fatal(err)
	}
	raw, err := store.MarshalPRMeta(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.worker.Store.UpdatePRMeta(ctx, "board-1", raw); err != nil {
		t.Fatal(err)
	}
}

func (r reviewRun) get(t *testing.T, path string, out any) {
	t.Helper()
	resp := r.worker.Do(http.MethodGet, path, r.worker.WebToken(), "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d", path, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatal(err)
	}
}

// The board card, the task panel, the Reeve's summary, the Shipping page,
// the run page and Mission Control say the same of one pull request after one
// read: #2202's, checks running and blocked by a required review, never CI
// failing nor ready to merge.
func TestEveryAPISaysTheSameOfAPullRequest(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	r.worker.ReviewGitHub.SetChecks("bbb222", service.CheckResult{Name: "go", State: service.CheckPassing})
	view := r.stewarded(t, stewardInputs)
	trackLayer(t, r)
	r.worker.ReviewGitHub.SetChecks("bbb222", service.CheckResult{Name: "go", State: service.CheckPassing},
		service.CheckResult{Name: "Native Playwright E2E", State: service.CheckPending})
	r.worker.ReviewGitHub.SetMergeable(12, "MERGEABLE", "BLOCKED")
	r.worker.ReviewGitHub.SetReviewDecision(12, "REVIEW_REQUIRED")
	loop := oneShippingLoop(t, r.refreshShipping(t).ShippingView)

	const want = "Checks running (Native Playwright E2E) · Blocked: needs a required review"
	same := func(surface string, got service.PRStatusView) {
		t.Helper()
		if got.Text() != want || got.ReadAt == "" || got.ReadAt != loop.ReadAt {
			t.Errorf("%s says %q as of %q; want %q as of %q", surface, got.Text(), got.ReadAt, want, loop.ReadAt)
		}
	}
	same("Shipping", loop.Layers[0].Status)
	if loop.Ready || loop.NeedsYou || loop.Work.State != service.WorkLanding || loop.Checks != service.ShippingChecksPending {
		t.Errorf("Shipping: ready %v, needs you %v, checks %q", loop.Ready, loop.NeedsYou, loop.Checks)
	}
	same("the run page", r.pageDetails(t, view.Run.ID).Layers[0].Status)

	type prs struct {
		PullRequests []struct {
			Status service.PRStatusView `json:"status"`
		} `json:"pull_requests"`
	}
	var board struct {
		Columns []struct {
			Cards []struct {
				ID string `json:"id"`
				prs
			} `json:"cards"`
		} `json:"columns"`
	}
	if columns, err := r.worker.Store.ListColumnMappings(context.Background()); err != nil || len(columns) == 0 {
		if err := r.worker.Store.CreateColumnMapping(context.Background(), store.ColumnMapping{ColumnName: "Doing", SortOrder: 1}); err != nil {
			t.Fatal(err)
		}
	}
	r.get(t, "/api/board", &board)
	found := false
	for _, column := range board.Columns {
		for _, card := range column.Cards {
			if card.ID == "board-1" {
				found = true
				same("the board card", card.PullRequests[0].Status)
			}
		}
	}
	if !found {
		t.Error("the board has no board-1")
	}
	var detail, summary prs
	r.get(t, "/api/tasks/board-1", &detail)
	same("the task panel", detail.PullRequests[0].Status)
	r.get(t, "/api/tasks/board-1?view=summary", &summary)
	same("the Reeve's summary", summary.PullRequests[0].Status)

	if got := service.BriefPullRequests(context.Background(), r.worker.Store, "acme/widget", map[string]string{"12": "bbb222"}); len(got) == 1 {
		same("the review brief", got["12"])
	} else {
		t.Errorf("the review brief has %+v", got)
	}
	engine := r.workOut(t)
	item, err := engine.Show(context.Background(), "board-1")
	if err != nil || len(item.PRs) != 1 {
		t.Fatalf("Mission Control has %+v, %v", item, err)
	}
	same("Mission Control", item.PRs[0].Status)
	// Nothing of it is the operator's, so the stream has no entry of it.
	attention := service.NewAttentionService(r.worker.Store, nil)
	attention.SetWork(engine)
	if err := attention.RegisterProducer(service.NewWorkAttentionAdapter(engine, r.worker.Store)); err != nil {
		t.Fatal(err)
	}
	if err := attention.ReconcileAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if items, err := attention.List(context.Background(), service.AttentionFilter{TaskID: "board-1"}); err != nil || len(items) != 0 {
		t.Errorf("the stream: %+v, %v", items, err)
	}
}

// #502: an open loop under its steward whose last poll before approval
// counted a check pending, since re-run green. Refresh reads the checks of
// an open loop's heads, and the page says they pass.
func TestRefreshReadsAnOpenLoopsChecksAgain(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	withBoardAuthor(t, r)
	r.worker.ReviewGitHub.SetChecks("bbb222", service.CheckResult{Name: "go", State: service.CheckPassing})
	r.stewarded(t, stewardInputs)
	loop := oneShippingLoop(t, r.shipping(t))
	rec, err := r.worker.Store.GetReviewLoop(context.Background(), loop.LoopID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.worker.Store.UpdateReviewLoop(context.Background(), rec.ID, rec.Rev, func(tx *store.ReviewLoopTx) error {
		tx.Loop.ChecksPending = 2
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := oneShippingLoop(t, r.refreshShipping(t).ShippingView); !got.Open || got.Checks != service.ShippingChecksPassing || !got.Ready {
		t.Fatalf("after the refresh: open %v, checks %q, ready %v", got.Open, got.Checks, got.Ready)
	}
	r.worker.ReviewGitHub.SetChecks("bbb222", service.CheckResult{Name: "go", State: service.CheckPending})
	r.worker.Clock.Advance(service.ShippingRefreshGap)
	if got := oneShippingLoop(t, r.refreshShipping(t).ShippingView); got.Checks != service.ShippingChecksPending || got.Ready {
		t.Fatalf("running again: checks %q, ready %v", got.Checks, got.Ready)
	}
}

// A loop whose pull requests were never read is not ready to merge, and
// says it was not read.
func TestAnUnreadLoopIsNotReady(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	parent := r.startFile(t, shipWithoutSteward, map[string]string{"repo": "acme/widget", "pr_number": "12"})
	_ = parent
	r.runs.Open(context.Background())
	if got := oneShippingLoop(t, r.shipping(t)); got.Ready || got.ReadAt != "" || got.Layers[0].Status.State != service.PRUnread {
		t.Fatalf("ready %v, read %q, %+v", got.Ready, got.ReadAt, got.Layers[0].Status)
	}
}
