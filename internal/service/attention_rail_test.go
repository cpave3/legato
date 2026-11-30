package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// Every signal kind the rail can show belongs to one of the rail's groups,
// and a kind with no group of its own falls into Legato's.
func TestEveryKnownSignalHasARailGroup(t *testing.T) {
	t.Parallel()
	groups := map[string]bool{}
	for _, group := range config.RailGroups {
		groups[group] = true
	}
	for signal := range knownAttentionSignals {
		if AttentionTierOf(signal) != AttentionTierFYI && !groups[RailGroupOf(signal)] {
			t.Errorf("%s is in rail group %q, which is not one", signal, RailGroupOf(signal))
		}
	}
	for signal, want := range map[string]string{
		AttentionSignalOperatorAction: "actions", AttentionSignalOperatorQuestion: "questions",
		AttentionSignalApproval: "approvals", AttentionSignalReevePeer: "legato",
		AttentionSignalAgentWaiting: "agents", AttentionSignalAgentError: "agents",
		AttentionSignalWorkflowFailed: "workflows", AttentionSignalWorkflowTriggerLoopStop: "workflows", AttentionSignalWorkflowReviewStuck: "workflows",
		AttentionSignalWorkflowReviewAuthor: "workflows", AttentionSignalWorkflowReviewSteward: "workflows",
		AttentionSignalPlanDecision: "plans",
		AttentionSignalReviewReady:  "review", AttentionSignalHandoffDone: "review",
		AttentionSignalPRMergeBlocked: "merge", AttentionSignalPRNeedsYou: "merge", AttentionSignalArgusCase: "merge", AttentionSignalArgusNeedsYou: "merge",
		AttentionSignalUpdateAvailable: "legato", AttentionSignalAgentsInterrupted: "legato", AttentionSignalHandoffFailed: "legato",
		"something_new": "legato",
	} {
		if got := RailGroupOf(signal); got != want {
			t.Errorf("RailGroupOf(%s) = %q, want %q", signal, got, want)
		}
	}
}

// openPrimary is an item's action that resolves it.
var openPrimary = []AttentionAction{{ID: "open", Label: "Open", Kind: "navigate", Intent: "primary"}}

func TestTheRailViewFollowsEachSetting(t *testing.T) {
	t.Parallel()
	items := []AttentionItem{
		{ID: "a", SignalKind: AttentionSignalOperatorAction, Actions: openPrimary},
		{ID: "r", SignalKind: AttentionSignalReviewReady, Actions: openPrimary},
		{ID: "m", SignalKind: AttentionSignalPRNeedsYou, Actions: openPrimary},
		{ID: "u", SignalKind: AttentionSignalRestartRolledBack, Actions: openPrimary},
	}
	ids := func(rail config.RailConfig) string {
		out := ""
		for _, item := range RailView(items, rail, RailAsks{}) {
			out += item.ID + ":" + item.RailGroup + " "
		}
		return out
	}
	if got := ids(config.RailConfig{}); got != "a:actions r:review m:merge u:legato " {
		t.Fatalf("by default the rail shows %q", got)
	}
	on, off := true, false
	if got := ids(config.RailConfig{Review: &on, Merge: &off, Actions: &off}); got != "r:review u:legato " {
		t.Fatalf("with merge and actions off, the rail shows %q", got)
	}
	if items[0].RailGroup != "" {
		t.Fatal("the rail view changed the items it was given")
	}
}

// One wait is one rail item: while an agent's execution has a pending
// approval or an open operator item, its Waiting item is not in the rail,
// and while it has a pending question approval, neither are its operator
// questions. An agent waiting with nothing else still shows Waiting.
func TestTheRailShowsOneItemForOneWait(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newServiceTestStore(t)
	// e-question asks with AskUserQuestion and posted the same question
	// with for_operator, and a command to run too.
	if _, _, err := db.InsertApproval(ctx, store.Approval{ID: "ap-q", Source: ApprovalSourceAgentQuestion, SourceKey: "q", ExecutionID: "e-question", TaskID: "T1", Title: "Which index?", Status: store.ApprovalPending}); err != nil {
		t.Fatal(err)
	}
	question, err := db.PostOperatorItem(ctx, store.OperatorItem{ID: "oi-q", TaskID: "T1", ExecutionID: "e-question", Kind: OperatorItemQuestion, Title: "Which index?"}, []string{"SQLite", "Bleve"})
	if err != nil {
		t.Fatal(err)
	}
	action, err := db.PostOperatorItem(ctx, store.OperatorItem{ID: "oi-a", TaskID: "T1", ExecutionID: "e-question", Kind: OperatorItemAction, Title: "Run the migration"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// e-permission waits on a permission request; e-posted on an operator
	// item; e-plain on nothing Legato knows of.
	if _, _, err := db.InsertApproval(ctx, store.Approval{ID: "ap-p", Source: ApprovalSourceAgentPermission, SourceKey: "p", ExecutionID: "e-permission", TaskID: "T2", Title: "Run rm", Status: store.ApprovalPending}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PostOperatorItem(ctx, store.OperatorItem{ID: "oi-p", TaskID: "T3", ExecutionID: "e-posted", Kind: OperatorItemAction, Title: "Approve the PR"}, nil); err != nil {
		t.Fatal(err)
	}
	// A question answered earlier no longer hides anything.
	if _, _, err := db.InsertApproval(ctx, store.Approval{ID: "ap-old", Source: ApprovalSourceAgentQuestion, SourceKey: "old", ExecutionID: "e-plain", TaskID: "T4", Title: "Old", Status: store.ApprovalPending}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CloseApproval(ctx, "ap-old", store.ApprovalClose{Status: store.ApprovalAnswered}); err != nil {
		t.Fatal(err)
	}

	attention := NewAttentionService(db, nil)
	asks, err := attention.RailAsks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waiting := func(execution string) AttentionItem {
		return AttentionItem{ID: "w-" + execution, Producer: "agents", SignalKind: AttentionSignalAgentWaiting, SourceKey: execution}
	}
	items := []AttentionItem{
		{ID: "approval-q", Producer: "approvals", SignalKind: AttentionSignalApproval, SourceKey: "ap-q"},
		waiting("e-question"),
		{ID: "op-q", Producer: OperatorItemsAttentionProducer, SignalKind: AttentionSignalOperatorQuestion, SourceKey: question.ID},
		{ID: "op-a", Producer: OperatorItemsAttentionProducer, SignalKind: AttentionSignalOperatorAction, SourceKey: action.ID},
		{ID: "error-q", Producer: "agents", SignalKind: AttentionSignalAgentError, SourceKey: "e-question"},
		waiting("e-permission"),
		waiting("e-posted"),
		waiting("e-plain"),
	}
	for i := range items {
		items[i].Actions = openPrimary
	}
	got := ""
	for _, item := range RailView(items, config.RailConfig{}, asks) {
		got += item.ID + " "
	}
	if want := "approval-q op-a w-e-plain "; got != want {
		t.Fatalf("the rail shows %q, want %q", got, want)
	}
	// Without what the agents ask, the rail filters by group alone.
	if got := len(RailView(items, config.RailConfig{}, RailAsks{})); got != len(items)-1 {
		t.Fatalf("with no asks the rail shows %d of %d, less the error, which is FYI", got, len(items))
	}
}

// Finished work and other notes are FYI, so they never stand for an agent's
// wait, a workflow agent's included.
func TestAnFYINoteDoesNotHideItsAgentsWait(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newServiceTestStore(t)
	for execution, kind := range map[string]string{"e-done": OperatorItemDone, "e-other": OperatorItemOther} {
		if _, err := db.PostOperatorItem(ctx, store.OperatorItem{ID: "oi-" + execution, TaskID: "T-" + execution, ExecutionID: execution, Kind: kind, Title: kind}, nil); err != nil {
			t.Fatal(err)
		}
	}
	asks, err := NewAttentionService(db, nil).RailAsks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var items []AttentionItem
	for _, execution := range []string{"e-done", "e-other"} {
		items = append(items,
			AttentionItem{ID: "wait-" + execution, Producer: "agents", SignalKind: AttentionSignalAgentWaiting, SourceKey: execution, Actions: openPrimary},
			AttentionItem{ID: "ask-" + execution, Producer: "workflows", SignalKind: AttentionSignalWorkflowAgentAsks, TaskID: "T-" + execution, Actions: openPrimary})
	}
	if got := RailView(items, config.RailConfig{}, asks); len(got) != len(items) {
		t.Fatalf("the rail shows %+v, want every wait", got)
	}
}
