package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// Every signal kind Attention lists has a tier, and these are the ones the
// rail may show; everything else is FYI, on the Attention page only.
func TestTheRailsTiers(t *testing.T) {
	t.Parallel()
	want := map[string]string{}
	for tier, signals := range map[string][]string{
		AttentionTierNeedsYou: {
			AttentionSignalWorkQuestion, AttentionSignalWorkApproval, AttentionSignalWorkPlan, AttentionSignalWorkDesign, AttentionSignalWorkBrief, AttentionSignalWorkGate, AttentionSignalWorkManual,
			AttentionSignalWorkStuck, AttentionSignalWorkMerge, AttentionSignalWorkReview, AttentionSignalWorkBringHome, AttentionSignalWorkStall, AttentionSignalWorkCycle, AttentionSignalWorkAway,
			AttentionSignalApproval, AttentionSignalOperatorAction, AttentionSignalOperatorQuestion,
			AttentionSignalWorkflowTriggerInput, AttentionSignalWorkflowTriggerConfirmation, AttentionSignalWorkflowTriggerLoopStop,
			AttentionSignalArgusNeedsYou, AttentionSignalReevePeer,
		},
		AttentionTierAlert: {AttentionSignalNativeSecurityIncident, AttentionSignalDevicesReset, AttentionSignalWorkerUnreachable, AttentionSignalWorkerNotAccepting,
			AttentionSignalRestartRolledBack, AttentionSignalSSHAgentUnserved, AttentionSignalWorkUntied, AttentionSignalKnowledgeSync},
	} {
		for _, signal := range signals {
			want[signal] = tier
		}
	}
	for _, signal := range defaultAttentionSignals {
		tier := want[signal]
		if tier == "" {
			tier = AttentionTierFYI
		}
		if got := AttentionTierOf(signal); got != tier {
			t.Errorf("AttentionTierOf(%s) = %q, want %q", signal, got, tier)
		}
	}
	if got := AttentionTierOf("something_new"); got != AttentionTierFYI {
		t.Errorf("a kind added later is %q, want fyi until it is given a tier", got)
	}
}

// With every group on, the rail shows only items that need the operator or
// alert them, each with a primary action.
func TestTheRailShowsOnlyWhatNeedsYou(t *testing.T) {
	t.Parallel()
	on := true
	all := config.RailConfig{Actions: &on, Questions: &on, Approvals: &on, Agents: &on, Workflows: &on, Plans: &on, Review: &on, Merge: &on, Legato: &on}
	primary := []AttentionAction{{ID: "act", Label: "Act", Kind: "execute", Intent: "primary"}}
	var items []AttentionItem
	for _, signal := range defaultAttentionSignals {
		items = append(items, AttentionItem{ID: signal, SignalKind: signal, Actions: primary})
	}
	for _, item := range RailView(items, all) {
		if tier := AttentionTierOf(item.SignalKind); tier != AttentionTierNeedsYou && tier != AttentionTierAlert {
			t.Errorf("the rail shows %s, which is %s", item.SignalKind, tier)
		}
	}
	noAction := []AttentionItem{{ID: "a", SignalKind: AttentionSignalApproval, Actions: []AttentionAction{{ID: "open", Label: "Open", Kind: "navigate"}}}}
	if got := RailView(noAction, all); len(got) != 0 {
		t.Errorf("the rail shows an item with no primary action: %+v", got)
	}
}

// The list of 2026-11-30 (LEG-733): 22 items as they were stored, most of them
// stale. The first start after the state engine took the work over clears them
// all but what is no work (LEG-747): what is still true of the work is its
// decisions' to say (TestTheUpgradeOfEachRetiredProducer).
func TestTodaysListClearsItself(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMootFixture(t)
	db := f.db
	attention := NewAttentionService(db, nil)
	hooks := NewManagedHookAttentionAdapter(db)
	hooks.SetHooks(missingHooks{"codeeval": nil})
	for _, producer := range []AttentionProducer{hooks, NewUsageAttentionAdapter(db, nil)} {
		if err := attention.RegisterProducer(producer); err != nil {
			t.Fatal(err)
		}
	}
	stored := func(producer, signal, key string) {
		t.Helper()
		if _, err := attention.Upsert(ctx, AttentionInput{Producer: producer, SignalKind: signal, SourceKey: key, SourceRevision: "stored", Title: key, Reason: "as stored",
			Category: "workflow", Urgency: "normal", Navigation: AttentionNavigation{Kind: "task", Target: key}}); err != nil {
			t.Fatal(err)
		}
	}

	// Paused "Mark ready" steps of merged pull requests: 3.
	for i, pr := range []int{506, 489} {
		run := fmt.Sprintf("wr-ready%d", i)
		f.run(run, pr, "waiting", "ready", ReviewReadyStepType, WorkflowStepPaused)
		f.loop(run, pr)
		f.pullRequest(pr, "merged")
		stored("workflows", AttentionSignalWorkflowFailed, run+":ready")
	}
	stored("workflows", AttentionSignalWorkflowFailed, "wr-ready0:old-ready") // skipped since
	// "Open the review loop" failures: one merged, one covered by a loop.
	f.run("wr-open0", 490, "failed", "open", ReviewOpenStepType, "failed")
	f.pullRequest(490, "merged")
	f.run("wr-open1", 2204, "failed", "open", ReviewOpenStepType, "failed")
	f.pullRequest(2204, "open")
	f.loop("wr-other", 2144, 2204)
	stored("workflows", AttentionSignalWorkflowFailed, "wr-open0:open")
	stored("workflows", AttentionSignalWorkflowFailed, "wr-open1:open")
	// "Agent idle / session ended before step completion": 2 whose steps
	// completed, 3 whose agents work again.
	for i := range 2 {
		run := fmt.Sprintf("wr-done%d", i)
		f.run(run, 0, "running", "review", "workflow.run", "waiting")
		stored("workflows", AttentionSignalWorkflowWaitingAgent, run+":build")
	}
	for i := range 3 {
		run, task := fmt.Sprintf("wr-busy%d", i), fmt.Sprintf("busy%d", i)
		f.run(run, 0, "running", "build", "agent.run", "pending")
		f.waitingAgent(run, task, store.ActivityWorking)
		stored("workflows", AttentionSignalWorkflowWaitingAgent, run+":build")
	}
	// "codeeval is off: missing resource", the resource there now: 4.
	for i := range 4 {
		execution := fmt.Sprintf("ex-%d", i)
		if err := db.CreateExecution(ctx, store.Execution{ID: execution, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "T", ExecutionTaskID: execution, StartedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordExecutionManagedHooks(ctx, store.ManagedHooksOwner{ExecutionID: execution, TaskID: "T"}, []store.ExecutionManagedHook{{Name: "codeeval", Events: []string{"stop"}, Off: []string{"off:missing-resource"}}}, nil); err != nil {
			t.Fatal(err)
		}
		stored(ManagedHookAttentionProducer, AttentionSignalManagedHookWarning, launchKey(execution, "missing-resource", "codeeval"))
	}
	// What is still true: 3 required reviews, a failing pull request its
	// agent is on, 2 stuck loops, an idle workflow agent, a profile switch.
	for _, n := range []int{61, 62, 63} {
		trackPR(t, db, fmt.Sprintf("review%d", n), n, PRWatch{ReviewDecision: "REVIEW_REQUIRED", MergeState: "BLOCKED", Checks: goPassing})
		stored("pull_requests", AttentionSignalPRMergeBlocked, fmt.Sprintf("review%d:%d", n, n))
	}
	for i := range 2 {
		run := fmt.Sprintf("wr-stuck%d", i)
		f.run(run, 70+i, "running", "pass", ReviewPassStepType, "pending")
		f.waiting(run, "pass", ReviewPassStepType)
		stored("workflows", AttentionSignalWorkflowReviewStuck, run+":pass")
	}
	f.run("wr-idle", 0, "running", "build", "agent.run", "pending")
	f.waitingAgent("wr-idle", "idle", "")
	stored("workflows", AttentionSignalWorkflowWaitingAgent, "wr-idle:build")
	trackPR(t, db, "fixing", 64, PRWatch{Checks: goFailing})
	if err := db.InsertAgentSession(ctx, store.AgentSession{TaskID: "fixing", TmuxSession: "legato-fixing", AgentKind: "claude-code", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateAgentActivity(ctx, "fixing", store.ActivityWorking); err != nil {
		t.Fatal(err)
	}
	stored("pull_requests", AttentionSignalPRMergeBlocked, "fixing:64")
	if _, err := db.DB().Exec(`INSERT INTO usage_profile_switches(from_profile,to_profile,since,reason) VALUES('a','',?,'No usage rule matches')`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	stored("usage", AttentionSignalUsageProfileSwitched, "1")

	before, err := db.ListAttentionItems(ctx, "open", nil)
	if err != nil || len(before) != 22 {
		t.Fatalf("%d items stored, %v; want today's 22", len(before), err)
	}
	if err := attention.Dismiss(ctx, before[0].ID, before[0].SourceRevision); err != nil {
		t.Fatal(err)
	}
	if err := attention.Retire(ctx); err != nil {
		t.Fatal(err)
	}
	if err := attention.ReconcileAll(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := attention.List(ctx, AttentionFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || after[0].SignalKind != AttentionSignalUsageProfileSwitched {
		for _, item := range after {
			t.Log(item.SignalKind, item.SourceKey, item.Reason)
		}
		t.Errorf("%d items after the start, want the profile switch alone", len(after))
	}
	if rail := RailView(after, config.RailConfig{}); len(rail) != 0 {
		t.Errorf("the rail shows %+v", rail)
	}
}
