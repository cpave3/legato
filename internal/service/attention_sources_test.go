package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

type fakeReviewAttentionSource struct {
	items []ReviewQueueItem
	err   error
}

func (f *fakeReviewAttentionSource) Queue(context.Context) ([]ReviewQueueItem, error) {
	return f.items, f.err
}

func TestReviewAttentionSnapshotProjectsReadyQueue(t *testing.T) {
	t.Parallel()
	source := &fakeReviewAttentionSource{items: []ReviewQueueItem{{
		TourID: "rt-1", TaskID: "task-1", Title: "Attention dashboard", Summary: "Review the grouped page",
		Unreviewed: 3, UpdatedAt: "2026-08-14T01:00:00Z", ActivityAt: "2026-08-14T02:00:00Z", PassID: "rp-2", HeadSHA: "abc123",
	}}}
	items, err := NewReviewAttentionAdapter(source).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].SignalKind != AttentionSignalReviewReady || items[0].Navigation != (AttentionNavigation{Kind: "review", Target: "rt-1"}) {
		t.Fatalf("items = %+v", items)
	}
	if items[0].SourceRevision != "rp-2:abc123:2026-08-14T02:00:00Z:2026-08-14T01:00:00Z:3" {
		t.Fatalf("revision = %q", items[0].SourceRevision)
	}
}

// trackPR makes a task track a pull request, read from GitHub as read says
// (its number, head and branch filled in).
func trackPR(t *testing.T, db *store.Store, taskID string, number int, read PRWatch) {
	t.Helper()
	ctx, branch := context.Background(), fmt.Sprintf("legato/%d", number)
	if _, err := db.GetTask(ctx, taskID); err != nil {
		if err := db.CreateTask(ctx, store.Task{ID: taskID, Title: "Tracked task", Status: "Todo"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := AddTaskBranches(ctx, db, taskID, "acme/widget", []string{branch}); err != nil {
		t.Fatal(err)
	}
	meta := &store.PRMeta{PRNumber: number, State: "OPEN", Repo: "acme/widget", Branch: branch}
	if err := db.SetTaskBranchPR(ctx, taskID, "acme/widget", branch, meta); err != nil {
		t.Fatal(err)
	}
	raw, err := store.MarshalPRMeta(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdatePRMeta(ctx, taskID, raw); err != nil {
		t.Fatal(err)
	}
	read.Number, read.HeadBranch, read.BaseBranch = number, branch, "main"
	if read.State == "" {
		read.State = "open"
	}
	if read.HeadSHA == "" {
		read.HeadSHA = fmt.Sprintf("head-%d", number)
	}
	if read.Mergeable == "" {
		read.Mergeable, read.MergeState = githubMergeable, firstNonEmpty(read.MergeState, "CLEAN")
	}
	recordPRStatuses(ctx, db, nil, "acme/widget", time.Now(), []PRWatch{read})
}

var (
	goPassing = []WatchCheck{{Name: "go", State: CheckPassing, Conclusion: "SUCCESS"}}
	goFailing = []WatchCheck{{Name: "go", State: CheckFailing, Conclusion: "FAILURE"}}
	goPending = []WatchCheck{{Name: "go", State: CheckPending}}
)

func TestAttentionSourceSnapshotErrorsPropagate(t *testing.T) {
	t.Parallel()
	want := errors.New("source unavailable")
	if _, err := NewReviewAttentionAdapter(&fakeReviewAttentionSource{err: want}).Snapshot(context.Background()); !errors.Is(err, want) {
		t.Fatalf("review error = %v", err)
	}
}
