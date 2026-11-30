package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// changedCaller records the hosts whose loops the engine says changed.
type changedCaller struct {
	ReviewCaller
	hosts []string
}

func (c *changedCaller) Changed(taskID string) { c.hosts = append(c.hosts, taskID) }

// What wakes a steward, and the start of its watch, are said to have changed
// the loop: the state engine works its card out again.
func TestAStewardsOwnWritesSayTheLoopChanged(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	id := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card", Steward: true}, store.ReviewLoopPR{Number: 7})
	caller := &changedCaller{}
	s := NewReviewPassService(f.db, ReviewPassOptions{})
	s.callers = []ReviewCaller{caller}
	rec, err := f.db.GetReviewLoop(context.Background(), id)
	f.ok(err)
	f.ok(s.beginWatch(context.Background(), rec))
	s.woke(context.Background(), "own-wr-1", StewardWokePushed)
	if len(caller.hosts) != 2 || caller.hosts[0] != "own-wr-1" || caller.hosts[1] != "own-wr-1" {
		t.Errorf("said changed: %v, want the loop's host twice", caller.hosts)
	}
	if rec, err = f.db.GetReviewLoop(context.Background(), id); err != nil || rec.LastWake != StewardWokePushed || !stewarding(rec) {
		t.Errorf("loop %+v, %v", rec, err)
	}
}
