package service

import (
	"context"
	"slices"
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
		{ID: "r", SignalKind: AttentionSignalWorkBringHome, Actions: openPrimary},
		{ID: "m", SignalKind: AttentionSignalWorkMerge, Actions: openPrimary},
		{ID: "u", SignalKind: AttentionSignalRestartRolledBack, Actions: openPrimary},
	}
	ids := func(rail config.RailConfig) string {
		out := ""
		for _, item := range RailView(items, rail) {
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

// One wait is one item, in every client's list: while an agent's execution has
// a pending question approval, its operator questions say nothing more. What
// it asks besides does, and so does a question of another agent.
func TestAQuestionAskedTwiceIsListedOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newServiceTestStore(t)
	for _, a := range []store.Approval{
		{ID: "ap-q", Source: ApprovalSourceAgentQuestion, SourceKey: "q", ExecutionID: "e-question", TaskID: "T1", Title: "Which index?", Status: store.ApprovalPending},
		{ID: "ap-p", Source: ApprovalSourceAgentPermission, SourceKey: "p", ExecutionID: "e-permission", TaskID: "T2", Title: "Run rm", Status: store.ApprovalPending},
	} {
		if _, _, err := db.InsertApproval(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range []store.OperatorItem{
		{ID: "oi-q", TaskID: "T1", ExecutionID: "e-question", Kind: OperatorItemQuestion, Title: "Which index?"},
		{ID: "oi-a", TaskID: "T1", ExecutionID: "e-question", Kind: OperatorItemAction, Title: "Run the migration"},
		{ID: "oi-p", TaskID: "T2", ExecutionID: "e-permission", Kind: OperatorItemQuestion, Title: "And then?"},
	} {
		if _, err := db.PostOperatorItem(ctx, item, nil); err != nil {
			t.Fatal(err)
		}
	}
	attention := NewAttentionService(db, nil)
	for _, producer := range []AttentionProducer{NewApprovalAttentionAdapter(NewApprovalService(db, ApprovalServiceOptions{})), NewOperatorItemsAttentionAdapter(db)} {
		if err := attention.RegisterProducer(producer); err != nil {
			t.Fatal(err)
		}
	}
	if err := attention.ReconcileAll(ctx); err != nil {
		t.Fatal(err)
	}
	listed := func() (keys []string) {
		items, err := attention.List(ctx, AttentionFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if n, err := attention.Count(ctx); err != nil || n != len(items) {
			t.Errorf("counted %d of %d, %v", n, len(items), err)
		}
		for _, item := range items {
			keys = append(keys, item.SourceKey)
		}
		slices.Sort(keys)
		return keys
	}
	if got := listed(); !slices.Equal(got, []string{"ap-p", "ap-q", "oi-a", "oi-p"}) {
		t.Fatalf("listed %v", got)
	}
	// Answered, the agent's own question is the only one there is.
	if _, err := db.CloseApproval(ctx, "ap-q", store.ApprovalClose{Status: store.ApprovalAnswered}); err != nil {
		t.Fatal(err)
	}
	if err := attention.ReconcileAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := listed(); !slices.Equal(got, []string{"ap-p", "oi-a", "oi-p", "oi-q"}) {
		t.Fatalf("once answered, listed %v", got)
	}
}
