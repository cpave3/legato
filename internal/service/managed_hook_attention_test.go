package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// The managed_hook_warning signal (LEG-701): the managed_hooks producer
// reads the recorded runs and launch records.

func newWarningStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "warnings.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	if err := s.CreateExecution(ctx, store.Execution{ID: "ex-1", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task-1", ExecutionTaskID: "task-1", TaskTitle: "Add a parser", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return s
}

func recordRuns(t *testing.T, s *store.Store, runs ...store.ManagedHookRun) {
	t.Helper()
	for i := range runs {
		runs[i].ExecutionID, runs[i].TaskID = "ex-1", "task-1"
		if runs[i].Event == "" {
			runs[i].Event = "stop"
		}
	}
	if err := s.RecordManagedHookRuns(context.Background(), runs); err != nil {
		t.Fatal(err)
	}
}

func warnings(t *testing.T, s *store.Store) []AttentionInput {
	t.Helper()
	items, err := NewManagedHookAttentionAdapter(s).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.SignalKind != AttentionSignalManagedHookWarning || !knownAttentionSignals[item.SignalKind] {
			t.Fatalf("item signal %q", item.SignalKind)
		}
		for _, word := range []string{"passed", "passes"} {
			if strings.Contains(strings.ToLower(item.Title+" "+item.Reason+" "+item.Detail), word) {
				t.Fatalf("an item says the work %s: %+v", word, item)
			}
		}
	}
	return items
}

func TestAGateThatGaveUpRaisesOneItemPerTurn(t *testing.T) {
	t.Parallel()
	s := newWarningStore(t)
	ctx := context.Background()
	attention := NewAttentionService(s, events.New())
	if err := attention.RegisterProducer(NewManagedHookAttentionAdapter(s)); err != nil {
		t.Fatal(err)
	}
	recordRuns(t, s,
		store.ManagedHookRun{Hook: "codeeval", Outcome: "block", Turn: 2, Feedback: "complexity 14 in Parse"},
		store.ManagedHookRun{Hook: "codeeval", Outcome: "capped", Turn: 2},
		store.ManagedHookRun{Hook: "codeeval", Outcome: "capped", Turn: 2},
	)
	items := warnings(t, s)
	if len(items) != 1 {
		t.Fatalf("items = %+v, want one for the turn", items)
	}
	item := items[0]
	if item.TaskID != "task-1" || !strings.Contains(item.Title, "codeeval") || !strings.Contains(item.Title, "Add a parser") ||
		item.SourceRevision != "turn:2" || item.Detail != "complexity 14 in Parse" || item.Navigation.Kind != "task" {
		t.Fatalf("item = %+v", item)
	}

	if err := attention.Reconcile(ctx, ManagedHookAttentionProducer); err != nil {
		t.Fatal(err)
	}
	open := activeManagedHookItems(t, attention)
	if len(open) != 1 {
		t.Fatalf("open = %+v", open)
	}
	if err := attention.Dismiss(ctx, open[0].ID, open[0].SourceRevision); err != nil {
		t.Fatal(err)
	}
	if err := attention.Reconcile(ctx, ManagedHookAttentionProducer); err != nil {
		t.Fatal(err)
	}
	if open := activeManagedHookItems(t, attention); len(open) != 0 {
		t.Fatalf("a dismissed turn came back: %+v", open)
	}
	recordRuns(t, s, store.ManagedHookRun{Hook: "codeeval", Outcome: "capped", Turn: 5})
	if err := attention.Reconcile(ctx, ManagedHookAttentionProducer); err != nil {
		t.Fatal(err)
	}
	if open := activeManagedHookItems(t, attention); len(open) != 1 || open[0].SourceRevision != "turn:5" {
		t.Fatalf("a cap in a later turn: %+v, want a new item", open)
	}
}

func activeManagedHookItems(t *testing.T, attention *AttentionService) []AttentionItem {
	t.Helper()
	items, err := attention.List(context.Background(), AttentionFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var out []AttentionItem
	for _, item := range items {
		if item.Producer == ManagedHookAttentionProducer {
			out = append(out, item)
		}
	}
	return out
}

func TestThreeFailuresOfOneHookRaiseAnItemAndTwoDoNot(t *testing.T) {
	t.Parallel()
	s := newWarningStore(t)
	recordRuns(t, s,
		store.ManagedHookRun{Hook: "codeeval", Outcome: "failed", Turn: 1, Feedback: "exit 1: no such file"},
		store.ManagedHookRun{Hook: "lint", Outcome: "failed", Turn: 1},
		store.ManagedHookRun{Hook: "codeeval", Outcome: "timeout", Turn: 2, Feedback: "timed out after 2m0s"},
		store.ManagedHookRun{Hook: "lint", Outcome: "timeout", Turn: 2},
	)
	if items := warnings(t, s); len(items) != 0 {
		t.Fatalf("two failures each raised %+v", items)
	}
	recordRuns(t, s, store.ManagedHookRun{Hook: "codeeval", Outcome: "failed", Turn: 3, Feedback: "exit 127: codeeval: not found"})
	items := warnings(t, s)
	if len(items) != 1 || !strings.Contains(items[0].Title, "codeeval") || strings.Contains(items[0].Title, "lint") ||
		items[0].SourceRevision != "turn:3" || items[0].Detail != "exit 127: codeeval: not found" {
		t.Fatalf("items = %+v, want one for codeeval", items)
	}
}

func TestAnUnreportedStopRaisesAnItem(t *testing.T) {
	t.Parallel()
	s := newWarningStore(t)
	recordRuns(t, s, store.ManagedHookRun{Hook: "codeeval", Outcome: "unreported", Turn: 4, StopID: "s-9"})
	items := warnings(t, s)
	if len(items) != 1 || !strings.Contains(items[0].Title, "codeeval") || items[0].SourceRevision != "stop:s-9" {
		t.Fatalf("items = %+v", items)
	}
}

func TestAHookOffForAMissingResourceRaisesAnItemAtLaunch(t *testing.T) {
	t.Parallel()
	s := newWarningStore(t)
	if err := s.RecordExecutionManagedHooks(context.Background(), store.ManagedHooksOwner{ExecutionID: "ex-1", TaskID: "task-1"}, []store.ExecutionManagedHook{
		{Name: "codeeval", Events: []string{"stop"}, Off: []string{"off:missing-resource"}},
		{Name: "lint", Events: []string{"stop"}, Off: []string{"off:global", "off:missing-resource"}},
		{Name: "fine", Events: []string{"stop"}},
		{Name: "elsewhere", Events: []string{"stop"}, Off: []string{"off:spawn"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	items := warnings(t, s)
	var titles []string
	for _, item := range items {
		titles = append(titles, item.Title)
	}
	// lint is off for the operator's own reason too: its resource is moot.
	if len(items) != 1 || !strings.Contains(titles[0], "codeeval") || items[0].SourceRevision != "launch" {
		t.Fatalf("items = %v, want codeeval only", titles)
	}
}

// Each stop the runner never answered is a warning of its own, though no
// run moved the turn on: dismissing one does not hide the next (review
// f-e069f560).
func TestEachUnreportedStopGetsAFreshRevision(t *testing.T) {
	t.Parallel()
	s := newWarningStore(t)
	recordRuns(t, s, store.ManagedHookRun{Hook: "codeeval", Outcome: "unreported", Turn: 0, StopID: "s-1"})
	first := warnings(t, s)
	recordRuns(t, s, store.ManagedHookRun{Hook: "codeeval", Outcome: "unreported", Turn: 0, StopID: "s-2"})
	second := warnings(t, s)
	if len(first) != 1 || len(second) != 1 || first[0].SourceRevision == second[0].SourceRevision {
		t.Fatalf("revisions %+v then %+v, want a new one for the second stop", first, second)
	}
}

// missingHooks is a hook source whose hooks would be off for agents started
// next for the reasons given.
type missingHooks map[string][]ManagedHookOff

func (m missingHooks) ManagedHooks(context.Context, CapabilityRequest) (ManagedHookSet, error) {
	var set ManagedHookSet
	for name, off := range m {
		set.Hooks = append(set.Hooks, ManagedHookDecision{Hook: ManagedHook{Name: name}, Off: off})
	}
	return set, nil
}

// The missing-resource item is for the agents started next: it goes once
// the hook would run for them, or is no longer a hook, and when its agent
// ends.
func TestAMissingResourceItemGoesOnceItIsThereOrTheAgentEnds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newWarningStore(t)
	if err := s.RecordExecutionManagedHooks(ctx, store.ManagedHooksOwner{ExecutionID: "ex-1", TaskID: "task-1"}, []store.ExecutionManagedHook{
		{Name: "codeeval", Events: []string{"stop"}, Off: []string{"off:missing-resource"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	attention := NewAttentionService(s, nil)
	adapter := NewManagedHookAttentionAdapter(s)
	if err := attention.RegisterProducer(adapter); err != nil {
		t.Fatal(err)
	}
	open := func(hooks HookSource) int {
		t.Helper()
		adapter.SetHooks(hooks)
		if err := attention.Reconcile(ctx, ManagedHookAttentionProducer); err != nil {
			t.Fatal(err)
		}
		return len(activeManagedHookItems(t, attention))
	}
	missing := missingHooks{"codeeval": {OffMissingResource}}
	if got := open(missing); got != 1 {
		t.Fatalf("while the resource is missing: %d items", got)
	}
	if got := open(missingHooks{"codeeval": nil}); got != 0 {
		t.Fatalf("with the resource there: %d items", got)
	}
	if got := open(missing); got != 1 {
		t.Fatalf("missing again: %d items", got)
	}
	if got := open(missingHooks{"codeeval": {OffGlobal, OffMissingResource}}); got != 0 {
		t.Fatalf("with the hook turned off: %d items", got)
	}
	if got := open(missingHooks{}); got != 0 {
		t.Fatalf("with the hook gone: %d items", got)
	}
	if err := s.TerminalizeExecutionEndingRuns(ctx, "ex-1", store.ExecutionSucceeded, store.RunExited); err != nil {
		t.Fatal(err)
	}
	if got := open(missing); got != 0 {
		t.Fatalf("with the agent ended: %d items", got)
	}
}

// The check asks as the warning's own agent tool: a hook for Claude Code
// alone still stands off for a Claude agent while its resource is missing.
func TestAMissingResourceItemIsCheckedWithItsAgentsTool(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.hook(t, "codeeval", "agent_tools: [claude-code]", "resources: [nowhere]")
	if err := f.store.CreateExecution(ctx, store.Execution{ID: "ex-1", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task-1", ExecutionTaskID: "task-1", AgentKind: "claude-code", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.RecordExecutionManagedHooks(ctx, store.ManagedHooksOwner{ExecutionID: "ex-1", TaskID: "task-1"}, []store.ExecutionManagedHook{
		{Name: "codeeval", Events: []string{"stop"}, Off: []string{"off:missing-resource"}},
	}, nil); err != nil {
		t.Fatal(err)
	}
	adapter := NewManagedHookAttentionAdapter(f.store)
	adapter.SetHooks(f.hooks)
	items, err := adapter.Snapshot(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v; want the warning, its resource still missing", items, err)
	}
}
