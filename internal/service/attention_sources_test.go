package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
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

type fakePRAttentionSource struct {
	tasks []store.Task
	err   error
}

func (f *fakePRAttentionSource) ListPRTrackedTasks(context.Context) ([]store.Task, error) {
	return f.tasks, f.err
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

func TestPRAttentionSnapshotProjectsBlockers(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "attention-pr.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	trackPR(t, db, "both", 42, PRWatch{ReviewDecision: "CHANGES_REQUESTED", Checks: goFailing})
	trackPR(t, db, "review-only", 43, PRWatch{ReviewDecision: "CHANGES_REQUESTED", Checks: goPassing})
	trackPR(t, db, "ci-only", 44, PRWatch{ReviewDecision: "APPROVED", Checks: goFailing})
	trackPR(t, db, "ready", 45, PRWatch{ReviewDecision: "APPROVED", Checks: goPassing})
	trackPR(t, db, "draft", 46, PRWatch{Draft: true, ReviewDecision: "CHANGES_REQUESTED"})
	trackPR(t, db, "pending", 47, PRWatch{ReviewDecision: "REVIEW_REQUIRED", MergeState: "BLOCKED", Checks: goPending})
	trackPR(t, db, "closed", 48, PRWatch{State: "closed", ReviewDecision: "CHANGES_REQUESTED"})
	trackPR(t, db, "merged", 49, PRWatch{State: "merged", Checks: goFailing})
	trackPR(t, db, "running", 50, PRWatch{Checks: goPending})
	trackPR(t, db, "conflicts", 51, PRWatch{Mergeable: githubConflicting, MergeState: "DIRTY", Checks: goPassing})
	items, err := NewPRAttentionAdapter(db).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, item := range items {
		reasons[item.TaskID] = item.Reason
	}
	want := map[string]string{"both": "CI failing: go · Changes requested", "review-only": "Changes requested", "ci-only": "CI failing: go",
		"pending": "Checks running (go) · Blocked: needs a required review", "conflicts": "Conflicts"}
	if !reflect.DeepEqual(reasons, want) {
		t.Fatalf("reasons = %+v, want %+v", reasons, want)
	}
}

// A pull request pushed to since it was read raises nothing: what was read
// is another commit's.
func TestPRAttentionSaysNothingOfAPushedHead(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "attention-pr-push.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	trackPR(t, db, "task-1", 42, PRWatch{Checks: goFailing})
	InvalidatePRStatuses(context.Background(), db, nil, GitPush{Repo: "acme/widget", Refs: []string{"refs/heads/legato/42"}})
	items, err := NewPRAttentionAdapter(db).Snapshot(context.Background())
	if err != nil || len(items) != 0 {
		t.Fatalf("items %+v, %v", items, err)
	}
}

func TestPRAttentionEventReconciliationDismissesResurfacesAndResolves(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "attention-pr-events.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	trackPR(t, db, "task-1", 42, PRWatch{Checks: goFailing})

	bus := events.New()
	attention := NewAttentionService(db, bus)
	adapter := NewPRAttentionAdapter(db)
	if err := attention.RegisterProducerWithEvents(adapter, events.EventPRStatusUpdated); err != nil {
		t.Fatal(err)
	}
	stop := attention.StartEventReconciliation(context.Background())
	t.Cleanup(stop)
	bus.Publish(events.Event{Type: events.EventPRStatusUpdated})
	waitForAttentionItems(t, attention, 1)
	items, _ := attention.List(context.Background(), AttentionFilter{})
	if err := attention.Dismiss(context.Background(), items[0].ID, items[0].SourceRevision); err != nil {
		t.Fatal(err)
	}
	waitForAttentionItems(t, attention, 0)

	trackPR(t, db, "task-1", 42, PRWatch{ReviewDecision: "CHANGES_REQUESTED", Checks: goFailing})
	bus.Publish(events.Event{Type: events.EventPRStatusUpdated})
	waitForAttentionItems(t, attention, 1)
	items, _ = attention.List(context.Background(), AttentionFilter{})
	if items[0].Reason != "CI failing: go · Changes requested" {
		t.Fatalf("resurfaced item = %+v", items[0])
	}

	trackPR(t, db, "task-1", 42, PRWatch{ReviewDecision: "APPROVED", Checks: goPassing})
	bus.Publish(events.Event{Type: events.EventPRStatusUpdated})
	waitForAttentionItems(t, attention, 0)
}

func waitForAttentionItems(t *testing.T, attention *AttentionService, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		items, err := attention.List(context.Background(), AttentionFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("attention item count did not become %d", want)
}

func TestPRAttentionSnapshotFailsClosedOnInvalidPersistedMetadata(t *testing.T) {
	t.Parallel()
	bad := "not-json"
	_, err := NewPRAttentionAdapter(&fakePRAttentionSource{tasks: []store.Task{{ID: "task-1", PRMeta: &bad}}}).Snapshot(context.Background())
	if err == nil {
		t.Fatal("invalid persisted metadata did not fail the snapshot")
	}
}

type fakeAgentAttentionSource struct {
	agents []AgentSession
	err    error
}

func (f *fakeAgentAttentionSource) ListAgents(context.Context) ([]AgentSession, error) {
	return f.agents, f.err
}

func TestAgentAttentionSnapshotProjectsOnlyStandaloneIntervention(t *testing.T) {
	t.Parallel()
	source := &fakeAgentAttentionSource{agents: []AgentSession{
		{ExecutionID: "waiting", AttributionTaskID: "task-waiting", Title: "Waiting", ExecutionKind: store.ExecutionInteractive, Status: store.ExecutionRunning, Activity: store.ActivityWaiting},
		{ExecutionID: "error", AttributionTaskID: "task-error", Title: "Errored", ExecutionKind: store.ExecutionInteractive, Status: store.ExecutionRunning, Activity: store.ActivityError},
		{ExecutionID: "working", AttributionTaskID: "task-working", ExecutionKind: store.ExecutionInteractive, Status: store.ExecutionRunning, Activity: store.ActivityWorking},
		// Their glance is Needs you for what has an item of its own.
		{ExecutionID: "plan", AttributionTaskID: "task-plan", ExecutionKind: store.ExecutionInteractive, Status: store.ExecutionRunning, PlanPending: true},
		{ExecutionID: "item", AttributionTaskID: "task-item", ExecutionKind: store.ExecutionInteractive, Status: store.ExecutionRunning, Activity: store.ActivityWorking, OpenItems: 1},
		// The Reeve has it, and has not answered.
		{ExecutionID: "reeve", AttributionTaskID: "task-reeve", ExecutionKind: store.ExecutionInteractive, Status: store.ExecutionRunning, ReeveWait: ReeveWaitOpen},
		{ExecutionID: "unanswered", AttributionTaskID: "task-unanswered", ExecutionKind: store.ExecutionInteractive, Status: store.ExecutionRunning, ReeveWait: ReeveWaitUnanswered},
		{ExecutionID: "workflow", AttributionTaskID: "task-workflow", ExecutionKind: store.ExecutionWorkflowAgent, WorkflowRunID: "run-1", Status: store.ExecutionRunning, Activity: store.ActivityWaiting},
		{ExecutionID: "swarm", AttributionTaskID: "task-swarm", ExecutionKind: store.ExecutionSwarmWorker, ParentTaskID: "parent", Status: store.ExecutionRunning, Activity: store.ActivityError},
		{ExecutionID: "ended", AttributionTaskID: "task-ended", ExecutionKind: store.ExecutionInteractive, Status: store.ExecutionSucceeded, Activity: store.ActivityError},
	}}
	items, err := NewAgentAttentionAdapter(source).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].SignalKind != AttentionSignalAgentWaiting || items[1].SignalKind != AttentionSignalAgentError ||
		items[2].SourceKey != "unanswered" || items[2].SignalKind != AttentionSignalAgentWaiting {
		t.Fatalf("items = %+v", items)
	}
}

func TestAttentionSourceSnapshotErrorsPropagate(t *testing.T) {
	t.Parallel()
	want := errors.New("source unavailable")
	if _, err := NewReviewAttentionAdapter(&fakeReviewAttentionSource{err: want}).Snapshot(context.Background()); !errors.Is(err, want) {
		t.Fatalf("review error = %v", err)
	}
	if _, err := NewPRAttentionAdapter(&fakePRAttentionSource{err: want}).Snapshot(context.Background()); !errors.Is(err, want) {
		t.Fatalf("PR error = %v", err)
	}
	if _, err := NewAgentAttentionAdapter(&fakeAgentAttentionSource{err: want}).Snapshot(context.Background()); !errors.Is(err, want) {
		t.Fatalf("agent error = %v", err)
	}
}
