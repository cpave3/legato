package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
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

// slowProducer answers each snapshot with what is true now, as slowly as
// the test lets it.
type slowProducer struct {
	mu      sync.Mutex
	items   []AttentionInput
	calls   int
	release chan struct{}
}

func (p *slowProducer) Producer() string { return "slow" }
func (p *slowProducer) set(items ...AttentionInput) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.items = items
}
func (p *slowProducer) asked() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}
func (p *slowProducer) Snapshot(context.Context) ([]AttentionInput, error) {
	p.mu.Lock()
	items := p.items
	p.calls++
	p.mu.Unlock()
	<-p.release
	return items, nil
}

// A burst of events while a producer reconciles is one more reconcile after
// it, not a queue of them, and that one sees what the burst left.
func TestABurstOfEventsIsOneMoreReconcile(t *testing.T) {
	t.Parallel()
	bus := events.New()
	attention := NewAttentionService(newServiceTestStore(t), bus)
	producer := &slowProducer{release: make(chan struct{})}
	producer.set(fixedInput("stale"))
	if err := attention.RegisterProducerWithEvents(producer, events.EventAgentActivityChanged, events.EventAgentDied); err != nil {
		t.Fatal(err)
	}
	defer attention.StartEventReconciliation(context.Background())()
	bus.Publish(events.Event{Type: events.EventAgentActivityChanged})
	eventually(t, "the first event's reconcile", func() bool { return producer.asked() == 1 })
	producer.set()
	for range 50 {
		bus.Publish(events.Event{Type: events.EventAgentActivityChanged})
		bus.Publish(events.Event{Type: events.EventAgentDied})
	}
	close(producer.release)
	eventually(t, "the burst's one reconcile", func() bool { return producer.asked() == 2 && openKeys(t, attention) == "" })
	time.Sleep(50 * time.Millisecond)
	if asked := producer.asked(); asked != 2 {
		t.Fatalf("a burst of 100 events asked the producer %d times, want 2", asked)
	}
}

// Without any event, the sweep clears what is no longer true.
func TestTheSweepClearsWhatNoEventSaid(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	attention := NewAttentionService(newServiceTestStore(t), nil)
	producer := &slowProducer{release: make(chan struct{})}
	close(producer.release)
	producer.set(fixedInput("stale"))
	if err := attention.RegisterProducer(producer); err != nil {
		t.Fatal(err)
	}
	if err := attention.ReconcileAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := openKeys(t, attention); got != "stale " {
		t.Fatalf("open = %q", got)
	}
	producer.set()
	attention.StartSweep(ctx, 5*time.Millisecond)
	eventually(t, "the sweep to clear the item", func() bool { return openKeys(t, attention) == "" })
}
