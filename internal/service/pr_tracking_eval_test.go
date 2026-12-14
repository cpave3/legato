package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// PR tracking never reads an eval's worlds: a pure trial's review loop
// names a trial repository (eval.<run>/<name>) that GitHub has not, and a
// trial's task is no one's work. It used to log a not_found every minute.
func TestPRTrackingSkipsEvalWorlds(t *testing.T) {
	t.Parallel()
	gh := &mockGitHub{}
	db := newTestPRStore(t)
	svc := newTestPRTrackingService(t, db, events.New(), gh, time.Hour, time.Hour).(*prTrackingService)
	ctx := context.Background()
	trial := TrialReviewRepo("wr-1", "cpave3/legato")
	if err := db.CreateTask(ctx, store.Task{ID: "trial-loop", Title: "A trial's loop", Status: "Todo"}); err != nil {
		t.Fatal(err)
	}
	if err := SetTaskCodeContext(ctx, db, "trial-loop", &store.CodeContext{Repo: trial, Branch: "legato/7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := AddTaskBranches(ctx, db, "trial-loop", trial, []string{"legato/7"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTaskBranchPR(ctx, "trial-loop", trial, "legato/7", &store.PRMeta{PRNumber: 7, State: "OPEN", Repo: trial, Branch: "legato/7"}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(ctx, store.Task{ID: "trial-world", Title: "A trial's world", Status: "Todo"}); err != nil {
		t.Fatal(err)
	}
	if err := MarkEval(ctx, db, "trial-world", EvalMark{Eval: "review-presets", Trial: "et-1"}); err != nil {
		t.Fatal(err)
	}
	if err := SetTaskCodeContext(ctx, db, "trial-world", &store.CodeContext{Repo: "cpave3/legato", Branch: "eval/fixture"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	svc.refreshDueStatuses(ctx, time.Now().Add(2*time.Minute))
	if err := svc.readStatuses(ctx, trial, []int{7}); err != nil {
		t.Fatalf("reading a trial repository: %v, want nothing read", err)
	}
	if len(gh.readRepos) != 0 || len(gh.repositoryCalls) != 0 || len(gh.queriedBranches) != 0 {
		t.Fatalf("PR tracking read GitHub for an eval: reads %v, listings %v, branches %v", gh.readRepos, gh.repositoryCalls, gh.queriedBranches)
	}
}
