package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// evalEnv is one Legato's services over a store, for seeding one item of a
// kind on a task and asking each surface whether the operator is shown it.
type evalEnv struct {
	db        *store.Store
	workflows *WorkflowService
	attention *AttentionService
}

func newEvalEnv(t *testing.T) *evalEnv {
	t.Helper()
	failing := &byStepExecutor{typeName: "task.note", outputs: map[string]map[string]any{}, failures: map[string][]error{"work": {errors.New("it broke")}}}
	workflows, db := controlService(t, failing)
	for i, name := range []string{"Backlog", "Triage", "Done"} {
		if err := db.CreateColumnMapping(context.Background(), store.ColumnMapping{ColumnName: name, RemoteStatuses: `[]`, SortOrder: i}); err != nil {
			t.Fatal(err)
		}
	}
	return &evalEnv{db: db, workflows: workflows, attention: NewAttentionService(db, events.New())}
}

// task makes a task, marked with key unless key is "".
func (e *evalEnv) task(t *testing.T, id, key string) {
	t.Helper()
	evalTestTask(t, e.db, id)
	if key != "" {
		if err := markEvalTask(context.Background(), e.db, id, key, EvalMark{Eval: "an-eval", Trial: "tr-1"}); err != nil {
			t.Fatal(err)
		}
	}
}

// listed reconciles a producer and says whether Attention lists an item
// match finds.
func (e *evalEnv) listed(t *testing.T, producer AttentionProducer, match func(AttentionItem) bool) bool {
	t.Helper()
	ctx := context.Background()
	if !e.attention.HasProducer(producer.Producer()) {
		if err := e.attention.RegisterProducer(producer); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.attention.Reconcile(ctx, producer.Producer()); err != nil {
		t.Fatal(err)
	}
	items, err := e.attention.List(ctx, AttentionFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if match(item) {
			return true
		}
	}
	return false
}

// mqttCounts is what the MQTT publisher says of agents and approvals.
func (e *evalEnv) mqttCounts(t *testing.T, agents []AgentSession) map[string]string {
	t.Helper()
	approvals := NewApprovalService(e.db, ApprovalServiceOptions{})
	src := &mqttTestSources{agents: agents}
	transport := &mqttTestTransport{messages: map[string]string{}, done: make(chan struct{})}
	publisher := NewMQTTPublisher(MQTTOptions{InstanceID: "i", BaseTopic: "legato/eval", DeviceName: "Test", DiscoveryPrefix: "homeassistant"}, src, e.attention, approvals, events.New(), func(context.Context) (MQTTConnection, error) { return transport, nil })
	publisher.UseEvals(StoreEvals{DB: e.db})
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); publisher.Run(ctx) }()
	mqttAwait(t, func() bool { return transport.get("legato/eval/pending_approvals/state") != "" })
	cancel()
	<-stopped
	out := map[string]string{}
	for _, key := range []string{"agents_running", "pending_approvals", "attention_items"} {
		out[key] = transport.get("legato/eval/" + key + "/state")
	}
	return out
}

func on(target string) func(AttentionItem) bool {
	return func(item AttentionItem) bool { return item.Navigation.Target == target || item.TaskID == target }
}

const failingWorkflow = `schema_version: 2
name: breaks
title: Breaks
steps:
  - {id: work, type: task.note, with: {task: "${{ workflow.task }}", note: hi}}
`

const triageWorkflow = `schema_version: 1
name: triage
title: Triage
inputs:
  task: {type: task, required: true}
on:
  task.entered_column:
    column: Triage
    inputs: {task: "${{ event.task }}"}
steps:
  - {id: work, title: Note, type: task.note, with: {task: "${{ workflow.inputs.task }}", note: hi}}
`

// evalKinds seed one item of a kind on task (marked with key, or "") and say
// of each surface whether the operator is shown it.
var evalKinds = []struct {
	name string
	seen func(t *testing.T, e *evalEnv, key string) map[string]bool
}{
	{"failed run", func(t *testing.T, e *evalEnv, key string) map[string]bool {
		ctx := context.Background()
		if key != "" {
			ctx = WithEvalRun(ctx, key, EvalMark{Eval: "an-eval", Trial: "tr-1"})
		}
		view, err := e.workflows.Start(ctx, parseControlWorkflow(t, failingWorkflow), nil)
		if err != nil {
			t.Fatal(err)
		}
		if view.Run.Status != "failed" {
			t.Fatalf("run %s, want failed", view.Run.Status)
		}
		links := NewWorkLinks(e.db, nil)
		if _, err := links.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		engine := NewWorkEngine(e.db, WorkEngineOptions{})
		if err := engine.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		untied := func(item AttentionItem) bool { return item.SourceKey == "untied:run:"+view.Run.ID }
		return map[string]bool{
			"Attention (workflow_failed)": e.listed(t, NewWorkflowAttentionAdapter(e.workflows), on(view.Run.ID)),
			"untied thread":               e.listed(t, NewWorkAttentionAdapter(engine, e.db), untied),
		}
	}},
	{"approval", func(t *testing.T, e *evalEnv, key string) map[string]bool {
		e.task(t, "asking", key)
		told := 0
		approvals := NewApprovalService(e.db, ApprovalServiceOptions{Created: func(Approval) { told++ }})
		if _, _, err := approvals.Submit(context.Background(), ApprovalInput{Source: "test", SourceKey: "k1", Title: "May I?", TaskID: "asking"}); err != nil {
			t.Fatal(err)
		}
		return map[string]bool{
			"Attention": e.listed(t, NewApprovalAttentionAdapter(approvals), on("asking")),
			"ntfy":      told == 1,
			"MQTT":      e.mqttCounts(t, nil)["pending_approvals"] == "1",
		}
	}},
	{"approval of an eval's agent on the primary's card", func(t *testing.T, e *evalEnv, key string) map[string]bool {
		e.task(t, "card", "")
		e.task(t, "runtask", key)
		if err := e.db.CreateExecution(context.Background(), store.Execution{ID: "ex-1", Kind: store.ExecutionWorkflowAgent, Status: store.ExecutionRunning, TaskID: "card", ExecutionTaskID: "runtask", StartedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		told := 0
		approvals := NewApprovalService(e.db, ApprovalServiceOptions{Created: func(Approval) { told++ }})
		if _, _, err := approvals.Submit(context.Background(), ApprovalInput{Source: "test", SourceKey: "k1", Title: "May I?", TaskID: "card", ExecutionID: "ex-1"}); err != nil {
			t.Fatal(err)
		}
		return map[string]bool{
			"Attention": e.listed(t, NewApprovalAttentionAdapter(approvals), on("card")),
			"ntfy":      told == 1,
			"MQTT":      e.mqttCounts(t, nil)["pending_approvals"] == "1",
		}
	}},
	{"plan", func(t *testing.T, e *evalEnv, key string) map[string]bool {
		e.task(t, "planned", key)
		plans := NewPlanService(e.db, nil, nil)
		bundle := t.TempDir()
		writePlanFile(t, bundle, "plan.md", "# Add search\n\nBody.\n")
		if _, err := plans.Submit(context.Background(), "planned", "search", bundle); err != nil {
			t.Fatal(err)
		}
		list, err := plans.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		count, err := plans.QueueCount(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		queue, err := plans.Queue(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return map[string]bool{"Plans page": len(list) == 1, "plan count": count == 1, "plan queue": len(queue) == 1}
	}},
	{"engram_boot_failed", func(t *testing.T, e *evalEnv, key string) map[string]bool {
		// The agent concerns the primary's card; it runs on the eval's task.
		e.task(t, "card", "")
		e.task(t, "runtask", key)
		ctx := context.Background()
		if err := e.db.CreateExecution(ctx, store.Execution{ID: "ex-1", Kind: store.ExecutionWorkflowAgent, Status: store.ExecutionRunning, TaskID: "card", ExecutionTaskID: "runtask", TaskTitle: "Card", StartedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := e.db.SetExecutionEngramFailure(ctx, "ex-1", "mneme", "its store is missing"); err != nil {
			t.Fatal(err)
		}
		return map[string]bool{"Attention": e.listed(t, NewEngramAttentionAdapter(e.db), func(item AttentionItem) bool {
			return item.SignalKind == AttentionSignalEngramBootFailed
		})}
	}},
	{"column move", func(t *testing.T, e *evalEnv, key string) map[string]bool {
		e.task(t, "moved", key)
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "triage.yaml"), []byte(triageWorkflow), 0o600); err != nil {
			t.Fatal(err)
		}
		coordinator := NewWorkflowTriggerCoordinator(e.db, e.workflows, func() workflowengine.DiscoveryResult { return workflowengine.DiscoverPaths(dir) })
		if err := NewBoardService(e.db, events.New()).MoveCard(context.Background(), "moved", "Triage"); err != nil {
			t.Fatal(err)
		}
		if err := coordinator.CaptureLatestForTask(context.Background(), "moved"); err != nil {
			t.Fatal(err)
		}
		return map[string]bool{"column trigger": requestCount(t, e.db) == 1}
	}},
	{"Learn candidate", func(t *testing.T, e *evalEnv, key string) map[string]bool {
		e.task(t, "learned", key)
		learning := NewLearningService(e.db, nil)
		_, err := learning.Record(context.Background(), LearningRecordInput{Scope: "user", Kind: "preference", Claim: "Prefer small PRs", TaskID: "learned", SourceKind: "agent", SourceRef: "r1", Author: "agent"})
		if err != nil && !errors.Is(err, ErrEvalLearning) {
			t.Fatal(err)
		}
		count, err := learning.CandidateCount(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return map[string]bool{"Learn": count == 1}
	}},
	{"work item", func(t *testing.T, e *evalEnv, key string) map[string]bool {
		e.task(t, "fixture", key)
		engine := NewWorkEngine(e.db, WorkEngineOptions{})
		if err := engine.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
		items, err := engine.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		listed := false
		for _, item := range items.Items {
			listed = listed || item.TaskID == "fixture"
		}
		return map[string]bool{"work items": listed}
	}},
	{"agent ready", func(t *testing.T, e *evalEnv, key string) map[string]bool {
		e.task(t, "agent", key)
		notifier := &fakeNotifier{configured: true, canNotify: true}
		MaybeNotify(e.db, nil, notifier, "agent", store.ActivityWaiting)
		running := e.mqttCounts(t, []AgentSession{{TaskID: "agent", Status: "running", Activity: "working"}})["agents_running"]
		return map[string]bool{"ntfy": len(notifier.calls) == 1, "MQTT": running == "1"}
	}},
}

// One item of each kind, on a task with either mark, is shown nowhere; on
// its unmarked twin, it is shown everywhere it would be (LEG-916, AC 24).
func TestAnEvalTasksItemsAreShownNowhere(t *testing.T) {
	t.Parallel()
	for _, kind := range evalKinds {
		t.Run(strings.ReplaceAll(kind.name, " ", "_"), func(t *testing.T) {
			t.Parallel()
			for _, key := range []string{EvalMarkKey, EvalShadowMarkKey, ""} {
				seen := kind.seen(t, newEvalEnv(t), key)
				for surface, shown := range seen {
					if want := key == ""; shown != want {
						mark := "legato." + key
						if key == "" {
							mark = "the unmarked twin"
						}
						t.Errorf("%s on %s: shown in %s = %v, want %v", kind.name, mark, surface, shown, want)
					}
				}
			}
		})
	}
}
