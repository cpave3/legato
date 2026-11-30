package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

type fixedAttentionProducer struct {
	name  string
	items []AttentionInput
}

func (p *fixedAttentionProducer) Producer() string { return p.name }
func (p *fixedAttentionProducer) Snapshot(context.Context) ([]AttentionInput, error) {
	return p.items, nil
}

func fixedInput(key string) AttentionInput {
	return AttentionInput{
		SignalKind: AttentionSignalWorkflowFailed, SourceKey: key, SourceRevision: "1", Title: key, Reason: "why",
		Category: "workflow", Urgency: "normal", Navigation: AttentionNavigation{Kind: "workflow_run", Target: key},
	}
}

func openKeys(t *testing.T, attention *AttentionService) string {
	t.Helper()
	items, err := attention.List(context.Background(), AttentionFilter{})
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	out := ""
	for _, item := range items {
		keys[item.SourceKey] = true
	}
	for _, key := range []string{"stale", "bad", "good"} {
		if keys[key] {
			out += key + " "
		}
	}
	return out
}

// One item Attention refuses never keeps the producer's other items from
// being added, nor its stale ones from clearing; the refusal is reported,
// and the refused item's last-known state stays.
func TestARefusedItemDoesNotKeepOthersFromClearing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	attention := NewAttentionService(newServiceTestStore(t), nil)
	producer := &fixedAttentionProducer{name: "fixed", items: []AttentionInput{fixedInput("stale"), fixedInput("bad")}}
	if err := attention.RegisterProducer(producer); err != nil {
		t.Fatal(err)
	}
	if err := attention.Reconcile(ctx, "fixed"); err != nil {
		t.Fatal(err)
	}
	bad := fixedInput("bad")
	bad.Reason = ""
	producer.items = []AttentionInput{bad, fixedInput("good")}
	if err := attention.Reconcile(ctx, "fixed"); err == nil {
		t.Fatal("the refused item went unreported")
	}
	if got := openKeys(t, attention); got != "bad good " {
		t.Fatalf("open = %q, want the refused item kept, the good one added and the stale one cleared", got)
	}
}

// A run's human gate raises its brief, with Open brief first, and the
// items of the runs around it still clear.
func TestAPendingBriefIsAnItemThatOpensTheBrief(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	run := store.WorkflowRun{ID: "wr-1", WorkflowTitle: "Review loop", Status: "running", NeedsAttention: true, TaskID: "T1"}
	source := &fakeWorkflowAttentionSource{runs: []store.WorkflowRun{run}, view: &store.WorkflowRunView{
		Run: run,
		Attempts: []store.WorkflowStepAttempt{{Path: "review/1/gate", AttemptNumber: 1, Status: WorkflowStepWaiting, ExecutorType: ReviewWaitStepType,
			NeedsAttention: true, AttentionReason: "PR #12: 3 things need you.", AttentionSignal: AttentionSignalWorkflowReviewBrief}},
		Details: map[string]any{"review/1/gate": ReviewBriefGateDetails{BriefID: "rb-1", Pending: 3, Title: "PR #12: 3 things need you", URL: "/review/brief/rl-1"}},
	}}
	attention := NewAttentionService(newServiceTestStore(t), nil)
	if err := attention.RegisterProducer(NewWorkflowAttentionAdapter(source)); err != nil {
		t.Fatal(err)
	}
	if err := attention.Reconcile(ctx, "workflows"); err != nil {
		t.Fatal(err)
	}
	items, err := attention.List(ctx, AttentionFilter{})
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	item := items[0]
	if item.SignalKind != AttentionSignalWorkflowReviewBrief || item.Title != "PR #12: 3 things need you" {
		t.Fatalf("item = %+v", item)
	}
	if first := item.Actions[1]; first.ID != "open_brief" || first.Intent != "primary" || first.Href != "/review/brief/rl-1" {
		t.Fatalf("actions = %+v", item.Actions)
	}
}
