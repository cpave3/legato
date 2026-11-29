package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// settleFixture is a review loop on acme/widget#12 with check items, and a
// review engine that counts configured.
func settleFixture(t *testing.T, configured []string, items ...store.ReviewLoopItem) (*ReviewPassService, *store.Store, string) {
	t.Helper()
	db := storetest.New(t)
	loopID := briefLoop(t, db, false, "")
	for _, item := range items {
		item.LoopID = loopID
		if err := db.UpsertReviewLoopItem(context.Background(), item); err != nil {
			t.Fatal(err)
		}
	}
	s := NewReviewPassService(db, ReviewPassOptions{
		Now:    func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) },
		Config: func() ReviewPassConfig { return ReviewPassConfig{RequiredChecks: configured} },
	})
	return s, db, loopID
}

func settledItem(t *testing.T, db *store.Store, loopID, id string) store.ReviewLoopItem {
	t.Helper()
	item, err := db.GetReviewLoopItem(context.Background(), loopID, id)
	if err != nil {
		t.Fatal(err)
	}
	return *item
}

// A configured check the new head has not reported yet is pending, not
// gone: Refresh keeps its item, and its reply, while another check reports.
func TestRefreshKeepsAConfiguredCheckTheNewHeadHasNotReported(t *testing.T) {
	t.Parallel()
	s, db, loopID := settleFixture(t, []string{"go"},
		store.ReviewLoopItem{ID: "k-12-go", Kind: ItemCheck, PR: 12, SourceID: "headA", Answer: AnswerReplied, Version: 1},
		store.ReviewLoopItem{ID: "k-12-lint", Kind: ItemCheck, PR: 12, SourceID: "headA", Version: 1})
	layer := PRWatch{Number: 12, State: "open", HeadSHA: "headB", Checks: []WatchCheck{{Name: "paths", State: CheckPassing, Conclusion: "success", RunID: 1}}}
	if err := s.settleWatchedChecks(context.Background(), loopID, []PRWatch{layer}); err != nil {
		t.Fatal(err)
	}
	if item := settledItem(t, db, loopID, "k-12-go"); item.Closed || item.Answer != AnswerReplied {
		t.Fatalf("configured check not reported yet: %+v", item)
	}
	if item := settledItem(t, db, loopID, "k-12-lint"); !item.Closed {
		t.Fatalf("a check the head runs no more stays open: %+v", item)
	}
}

// A check noted as failing on the base that now passes loses the note, as
// the loop's own read does (passedCheck).
func TestRefreshClearsTheOnBaseNoteOfACheckThatPasses(t *testing.T) {
	t.Parallel()
	s, db, loopID := settleFixture(t, nil,
		store.ReviewLoopItem{ID: "k-12-go", Kind: ItemCheck, PR: 12, SourceID: "headA", Answer: AnswerOnBase, Closed: true, Delivered: true, Version: 1})
	layer := PRWatch{Number: 12, State: "open", HeadSHA: "headB", Checks: []WatchCheck{{Name: "go", State: CheckPassing, Conclusion: "success", RunID: 1}}}
	if err := s.settleWatchedChecks(context.Background(), loopID, []PRWatch{layer}); err != nil {
		t.Fatal(err)
	}
	if item := settledItem(t, db, loopID, "k-12-go"); !item.Closed || item.Answer != "" {
		t.Fatalf("passing check keeps its note: %+v", item)
	}
}
