package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// streamOf is Attention over a fixture's engine, as a running Legato has it:
// the work, and the records it has of its own.
func streamOf(t *testing.T, db *store.Store, work AttentionWork) *AttentionService {
	t.Helper()
	return streamAt(t, db, work, time.Now)
}

// streamAt is streamOf on a clock of the test's: what the work adapter
// lists for a while (a failed run, a week) is measured from now.
func streamAt(t *testing.T, db *store.Store, work AttentionWork, now func() time.Time) *AttentionService {
	t.Helper()
	attention := NewAttentionService(db, nil)
	attention.SetWork(work)
	approvals := NewApprovalService(db, ApprovalServiceOptions{})
	adapter := NewWorkAttentionAdapter(work, db)
	adapter.Now = now
	for _, producer := range []AttentionProducer{adapter, NewApprovalAttentionAdapter(approvals), NewOperatorItemsAttentionAdapter(db)} {
		if err := attention.RegisterProducer(producer); err != nil {
			t.Fatal(err)
		}
	}
	return attention
}

// workOn is the state engine on a store, its every item worked out now.
func workOn(t *testing.T, db *store.Store) *WorkEngine {
	t.Helper()
	ctx := context.Background()
	engine := NewWorkEngine(db, WorkEngineOptions{})
	links := NewWorkLinks(db, nil)
	links.After = engine.Linked
	links.SweepNow(ctx)
	return engine
}

func reconciled(t *testing.T, attention *AttentionService) []AttentionItem {
	t.Helper()
	ctx := context.Background()
	if err := attention.ReconcileAll(ctx); err != nil {
		t.Fatal(err)
	}
	items, err := attention.List(ctx, AttentionFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// streamFixture is an engine with its stream.
type streamFixture struct {
	*engineFixture
	attention *AttentionService
}

func newStreamFixture(t *testing.T) *streamFixture {
	t.Helper()
	f := newEngineFixture(t)
	return &streamFixture{engineFixture: f, attention: streamAt(t, f.db, f.engine, func() time.Time { return f.now })}
}

// stream is what is listed after a sweep.
func (f *streamFixture) stream() []AttentionItem {
	f.t.Helper()
	f.sweepAll()
	return reconciled(f.t, f.attention)
}

// wantStream says what is listed, each as its signal and its source key.
func (f *streamFixture) wantStream(want ...string) []AttentionItem {
	f.t.Helper()
	items := f.stream()
	if got := saidOf(items); !slices.Equal(got, want) {
		f.t.Fatalf("the stream has %q, want %q", got, want)
	}
	return items
}

func saidOf(items []AttentionItem) []string {
	out := []string{}
	for _, item := range items {
		out = append(out, item.SignalKind+" "+item.SourceKey)
	}
	return out
}

// away puts a card away on the worker vm-1, which last sent summary.
func (f *streamFixture) away(card, handoff, summary string) {
	f.t.Helper()
	f.exec(`INSERT OR IGNORE INTO workers (instance_id, address, name, main_name, token_secret, paired_at, last_pull_at) VALUES ('inst-vm1', 'https://vm-1', 'vm-1', 'desk', 's', '2026-11-30T05:00:00Z', '2026-11-30T06:00:00Z')`)
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, last_summary, created_at, updated_at)
		VALUES (?, ?, 'inst-vm1', 'away', 'make-change', 'new-branch', 'acme/widget', 'b', 'Doing', ?, '2026-11-30T05:00:00Z', '2026-11-30T05:00:00Z')`, handoff, card, summary)
}

func (f *streamFixture) plan(id, card string) {
	f.t.Helper()
	f.exec(`INSERT INTO plans (id, task_id, title, status) VALUES (?, ?, 'The plan', 'proposed')`, id, card)
	f.run("wr-"+id, card, "")
}

// One set of items: for each row of Mission Control's Needs you the stream has
// one entry, with the same state, reason and decision, in the same order; a
// question with a record of its own is that record's entry, asked first. The
// web UI's tests draw both. LEGATO_UPDATE_GOLDEN=1 writes them again.
func TestTheStreamSaysWhatMissionControlSays(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, items := surfaceFixture(t)
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title, created_at, updated_at) VALUES ('oi-asks', 'asks', 'asks', 'ex-asks', 'question', 'Which key?', '2026-11-30 05:48:00', '2026-11-30 05:48:00')`)
	attention := streamOf(t, f.db, f.engine)
	_, err := attention.Upsert(ctx, AttentionInput{Producer: "restart", SignalKind: AttentionSignalRestartRolledBack, SourceKey: "restart-1", SourceRevision: "1", Title: "A restart was rolled back",
		Reason: "Legato was not healthy within 30 seconds", Category: "maintenance", Urgency: "high", Navigation: AttentionNavigation{Kind: "settings", Target: "updates"}, Actions: openPrimary})
	f.ok(err)
	_, err = attention.Upsert(ctx, AttentionInput{Producer: "updates", SignalKind: AttentionSignalUpdateAvailable, SourceKey: "update", SourceRevision: "1", Title: "An update", Reason: "v1.2.3",
		Category: "maintenance", Urgency: "normal", Navigation: AttentionNavigation{Kind: "settings", Target: "updates"}, Actions: openPrimary})
	f.ok(err)
	reconciled(t, attention)
	// As stored, with nothing of the moment it was stored in.
	f.exec(`UPDATE attention_items SET id = 'att-' || source_key, created_at = '2026-11-30 05:50:00', updated_at = '2026-11-30 05:50:00'`)
	listed, err := attention.List(ctx, AttentionFilter{})
	f.ok(err)
	stream := RailView(listed, config.RailConfig{})

	view, err := f.engine.View(ctx)
	f.ok(err)
	rows := slices.Concat(view.NeedsYou.Items, view.NeedsYou.MayNeedYou)
	entries := map[string][]AttentionItem{}
	var order []string
	for _, item := range stream {
		if item.Work != nil {
			entries[item.Work.TaskID] = append(entries[item.Work.TaskID], item)
			order = append(order, item.Work.TaskID)
		}
	}
	if len(entries) != len(rows) || len(rows) < 5 {
		t.Errorf("the stream has the work of %v, Mission Control %v", slices.Sorted(maps.Keys(entries)), rows)
	}
	for _, id := range rows {
		item := items[id]
		if len(entries[id]) != 1 {
			t.Fatalf("%s has %d entries", id, len(entries[id]))
		}
		got := entries[id][0]
		if got.Work.State != item.State || got.Work.Reason != item.Reason || got.Work.Lane != item.Lane || got.Decision == nil || got.Decision.ID != item.Decision.ID || got.Decision.Verb != item.Decision.Verb {
			t.Errorf("%s: the stream says %+v %+v, Mission Control %s: %s", id, got.Work, got.Decision, item.State, item.Reason)
		}
		if got.Producer == WorkAttentionProducer && (got.Reason != item.why(item.Decision) || got.SourceKey != workEntryKey(id, id == "away", item.Decision) || got.WorkHref != "/mission/"+id) {
			t.Errorf("%s's entry %+v", id, got)
		}
		if !got.NoDismiss || got.Tier != AttentionTierNeedsYou || got.TaskKey != item.Key {
			t.Errorf("%s's entry: no_dismiss %v, tier %s, key %q", id, got.NoDismiss, got.Tier, got.TaskKey)
		}
		if primary, ok := PrimaryAction(got.Actions); !ok || primary.Kind != "navigate" {
			t.Errorf("%s's primary action %+v", id, primary)
		}
	}
	// What is asked first, then the rows as they rank, then the alert; what is
	// for information is in the whole list alone.
	asked := func(id string) bool { return items[id].Decision.asked() == 0 }
	want := slices.Concat(slices.DeleteFunc(slices.Clone(rows), func(id string) bool { return !asked(id) }), slices.DeleteFunc(slices.Clone(rows), asked))
	if !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}
	if last := stream[len(stream)-1]; last.SourceKey != "restart-1" || last.Rank != len(stream) || listed[len(listed)-1].SourceKey != "update" {
		t.Errorf("last %+v", last)
	}
	webFixture(t, "attention-stream", map[string]any{"mission": view, "rail": map[string]any{"items": stream, "total": len(stream), "hidden_groups": 0, "hidden_names": []string{}, "fyi": len(listed) - len(stream), "snooze_seconds": 0}})
}

// Acting where the stream's entry is and acting on Mission Control clear both:
// they are one record.
func TestActingInEitherPlaceClearsBoth(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	f.task("card", "other")
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, store.ActivityWorking)
	f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceAgentPermission, SourceKey: "ex-1/1", TaskID: "card", ExecutionID: "ex-1", Status: store.ApprovalPending, OptionsJSON: `[]`})
	f.plan("pl-1", "other")
	items := f.wantStream("approval ap-1", "work_plan plan:pl-1")
	if items[0].Decision == nil || items[0].Decision.ID != "approval:ap-1" || items[0].Work.Reason != "Waits for your approval: May it?" {
		t.Errorf("the approval's entry is %+v of %+v", items[0].Decision, items[0].Work)
	}
	// Decided in the stream: its row goes.
	_, err := f.db.CloseApproval(ctx, "ap-1", store.ApprovalClose{Status: store.ApprovalApproved})
	f.ok(err)
	f.wantStream("work_plan plan:pl-1")
	if item := f.item("card"); item.Decision != nil {
		t.Errorf("Mission Control still asks %+v", item.Decision)
	}
	// Decided on Mission Control (the plan's own page): its entry goes, and
	// is back as another for a new revision.
	f.exec(`UPDATE plans SET status = 'approved'`)
	f.wantStream()
	f.exec(`UPDATE plans SET status = 'proposed', latest_revision = 1`)
	f.wantStream("work_plan plan:pl-1@1")
}

// Never two entries for one question: an operator item, an approval of it and
// the agent's own prompt are one ask, and an item has one entry of the work.
func TestAQuestionHasOneEntry(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t)
	f.task("card")
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, store.ActivityWaiting)
	f.opened("card", 7, "feat-7", "main")
	items := f.wantStream("work_question question:ex-1")
	if d := items[0].Decision; d.On.TaskID != "card" || items[0].Actions[0].Href != "/agents?task=card" {
		t.Errorf("asked of %+v", items[0])
	}
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title) VALUES ('op-1', 'card', 'card', 'ex-1', 'question', 'Which one?')`)
	items = f.wantStream("operator_question op-1")
	if items[0].Decision == nil || items[0].Decision.ID != "question:op-1" || !items[0].NoDismiss {
		t.Errorf("entry %+v", items[0])
	}
	f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceAgentQuestion, SourceKey: "ex-1/1", TaskID: "card", ExecutionID: "ex-1", Status: store.ApprovalPending})
	f.wantStream("approval ap-1")
	// Answered: the merge leads.
	f.exec(`UPDATE approval_requests SET status = 'answered'`)
	f.exec(`UPDATE operator_items SET status = 'closed'`)
	f.exec(`UPDATE agent_sessions SET activity = 'working'`)
	f.wantStream("work_merge merge:acme/widget#7")
}

// An away card's decision is its worker's: one whose ID is a decision's here
// too, or an approval's, is an entry of its own, joined to its own card.
func TestAWorkersDecisionIsNeverOneHere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	f.task("here", "there", "asks", "afar")
	f.opened("here", 7, "feat-7", "main")
	f.session(store.Execution{ID: "ex-1", TaskID: "asks", ExecutionTaskID: "asks"}, store.ActivityWorking)
	f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceAgentPermission, SourceKey: "ex-1/1", TaskID: "asks", ExecutionID: "ex-1", Status: store.ApprovalPending})
	asked := func(state, decision string) string {
		return `{"state":"in_progress","work":{"state":"` + state + `","lane":"needs_you","rule":"x","reason":"there","as_of":"2026-11-30T06:00:00Z","conditions":[],"decision":` + decision + `}}`
	}
	f.away("there", "hf-1", asked("ready_to_merge", `{"id":"merge:acme/widget#7","kind":"merge","verb":"Merge #7","target":"https://github.com/acme/widget/pull/7","since":"2026-11-30T05:00:00Z","cleared_when":"merged_or_not_ready"}`))
	f.away("afar", "hf-2", asked("needs_decision", `{"id":"approval:ap-1","kind":"approval","verb":"Answer","target":"/agents?approval=ap-1","since":"2026-11-30T05:00:00Z","cleared_when":"decided","on":{"id":"ap-1"}}`))
	of := map[string]string{}
	for _, item := range f.stream() {
		if item.Work == nil || item.Decision == nil {
			t.Fatalf("%s is joined to nothing: %+v", item.SourceKey, item)
		}
		of[item.Producer+" "+item.SourceKey] = item.Work.TaskID + " " + item.Decision.ID
	}
	want := map[string]string{
		"work merge:acme/widget#7": "here merge:acme/widget#7", "work away:there:merge:acme/widget#7": "there merge:acme/widget#7",
		"approvals ap-1": "asks approval:ap-1", "work away:afar:approval:ap-1": "afar approval:ap-1",
	}
	if !maps.Equal(of, want) {
		t.Errorf("entries %v, want %v", of, want)
	}
	// Decided here, the worker's stays.
	_, err := f.db.CloseApproval(ctx, "ap-1", store.ApprovalClose{Status: store.ApprovalApproved})
	f.ok(err)
	if got := saidOf(f.stream()); !slices.Contains(got, "work_approval away:afar:approval:ap-1") || len(got) != 3 {
		t.Errorf("once decided: %q", got)
	}
}

// What the stream asks first: an ask frees what waits for its item, and one of
// no work item is asked too; then the decisions; then the alerts.
func TestTheOrderOfTheStream(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	f.task("merge", "waiter", "asks", "free")
	f.opened("merge", 7, "feat-7", "main")
	f.plan("pl-1", "free")
	f.run("wr-w", "waiter", "")
	f.sweepAll()
	_, err := f.engine.DeclareCondition(ctx, OperatorCaller(), "waiter", "merged:acme/widget#7", "its schema first")
	f.ok(err)
	f.session(store.Execution{ID: "ex-1", TaskID: "asks", ExecutionTaskID: "asks"}, store.ActivityWaiting)
	f.exec(`INSERT INTO approval_requests (id, source, source_key, task_id, title, created_at) VALUES ('ap-old', 'reeve_change_set', 'x', 'no-such-task', 'Change settings', '2026-11-29 05:00:00')`)
	_, err = f.attention.Upsert(ctx, AttentionInput{Producer: "devices", SignalKind: AttentionSignalDevicesReset, SourceKey: "reset", SourceRevision: "1", Title: "Devices reset", Reason: "At the host",
		Category: "security", Urgency: "high", Navigation: AttentionNavigation{Kind: "settings", Target: "devices"}})
	f.ok(err)
	_, err = f.attention.Upsert(ctx, AttentionInput{Producer: "triggers", SignalKind: AttentionSignalWorkflowTriggerInput, SourceKey: "tr-1", SourceRevision: "1", Title: "Needs input", Reason: "Which branch?",
		Category: "workflow", Urgency: "high", Navigation: AttentionNavigation{Kind: "workflows", Target: "x"}})
	f.ok(err)
	f.wantStream("work_question question:ex-1", "approval ap-old", "work_merge merge:acme/widget#7", "work_plan plan:pl-1", "devices_reset reset", "workflow_trigger_input tr-1")
	for i, item := range reconciled(t, f.attention) {
		if item.Rank != i+1 {
			t.Errorf("%s ranks %d", item.SourceKey, item.Rank)
		}
	}
	// A filter keeps the ranks; what rests on a source behind comes after.
	f.now = f.now.Add(13 * time.Minute)
	items := f.stream()
	if got := saidOf(items); got[2] != "work_plan plan:pl-1" || got[3] != "work_merge merge:acme/widget#7" || !items[3].Decision.LastKnown {
		t.Errorf("with GitHub behind: %q", got)
	}
	plans, err := f.attention.List(ctx, AttentionFilter{TaskID: "free"})
	f.ok(err)
	if len(plans) != 1 || plans[0].Rank != 3 {
		t.Errorf("filtered: %+v", plans)
	}
}

// A run older than the newest 100 that waits is listed.
func TestAnOldRunThatWaitsIsListed(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t)
	f.task("card", "busy")
	f.run("wr-old", "card", "")
	f.run("wr-older", "", "")
	f.exec(`UPDATE workflow_runs SET created_at = '2026-01-01 00:00:00', status = 'waiting', current_step_id = 'work'`)
	f.stepStatus("wr-old", "work", "gate", "waiting", `{}`)
	f.stepStatus("wr-older", "work", "agent.run", "paused", `{}`)
	for i := range 101 {
		f.run(fmt.Sprintf("wr-%d", i), "busy", "")
	}
	f.wantStream("work_gate gate:wr-old:work", "work_untied untied:run:wr-older")
}

// A loop on a pull request that no card tracks raises the same decision as one
// that a card tracks.
func TestALoopOnAnUntrackedPullRequestRaisesTheSameDecision(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t)
	f.task("tracked", "untracked")
	for i, card := range []string{"tracked", "untracked"} {
		number := 7 + i
		f.run("wr-"+card, card, "")
		loop := f.loop(store.ReviewLoop{RunID: "wr-" + card, HostTask: "own-wr-" + card, AuthorTask: card}, store.ReviewLoopPR{Number: number, AuthorTask: card})
		f.exec(`UPDATE review_loops SET phase = 'stuck', reason = 'pass 3 did not converge' WHERE id = ?`, loop)
		f.status(number, "open", "sha", f.now)
	}
	f.track("tracked", "feat-7", 7)
	items := f.stream()
	if len(items) != 2 {
		t.Fatalf("the stream has %q", saidOf(items))
	}
	for _, item := range items {
		if item.SignalKind != AttentionSignalWorkStuck || item.Reason != items[0].Reason || item.Decision.Verb != "Decide" || item.Work.State != items[0].Work.State {
			t.Errorf("%s: %s %s", item.TaskID, item.SignalKind, item.Reason)
		}
	}
}

// A review brief that holds its loop's gate is one entry, the brief's
// decision, until it is worked through: with its card's ready tour, which
// carries the brief, too.
func TestAGatedBriefIsOneEntry(t *testing.T) {
	t.Parallel()
	for _, gate := range []string{HumanGateReady, HumanGateMerge} {
		t.Run(gate, func(t *testing.T) {
			t.Parallel()
			f := newStreamFixture(t)
			queue := []ReviewQueueItem{{Kind: ReviewQueueTour, TourID: "rt-1", TaskID: "card", Title: "The change", Unreviewed: 2, BriefID: "rb-1", BriefCount: 1}, {Kind: ReviewQueueBrief, BriefID: "rb-1", TaskID: "card", BriefCount: 1}}
			source := &fakeReviewAttentionSource{items: queue}
			f.ok(f.attention.RegisterProducer(NewReviewAttentionAdapter(source)))
			f.task("card")
			f.run("wr-1", "card", "")
			loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card", Brief: true, HumanGate: gate}, store.ReviewLoopPR{Number: 7, AuthorTask: "card"})
			f.exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state, ended_at) VALUES ('rb-1', ?, 'card', 1, 'ready', '2026-11-30T05:40:00Z')`, loop)
			if gate == HumanGateReady {
				// Waiting at the gate, with the brief taken out of the queue.
				f.stepStatus("wr-1", "work", ReviewWaitStepType, "waiting", `{"mode":"brief"}`)
				f.exec(`UPDATE review_briefs SET queue_done_at = '2026-11-30T05:45:00Z'`)
			} else {
				// Shown before the wait for the merge.
				f.stepStatus("wr-1", "work", PRWaitStepType, "waiting", `{}`)
			}
			f.exec(`INSERT INTO review_brief_items (brief_id, id, seq, key, kind, severity) VALUES ('rb-1', 'i-1', 1, 'k', 'decision', 'high')`)
			items := f.wantStream("work_brief brief:rb-1")
			if item := items[0]; item.Decision.Verb != "Work through brief" || item.Actions[0].Href != "/review/brief/"+loop || item.Tier != AttentionTierNeedsYou {
				t.Errorf("entry %+v", item)
			}
			f.exec(`UPDATE review_brief_items SET outcome = 'acknowledged'`)
			source.items = []ReviewQueueItem{{Kind: ReviewQueueTour, TourID: "rt-1", TaskID: "card", Title: "The change", Unreviewed: 2, BriefID: "rb-1"}}
			items = f.wantStream("review_ready rt-1")
			if items[0].Tier != AttentionTierFYI {
				t.Errorf("a plain ready tour is %s", items[0].Tier)
			}
		})
	}
}

// A decision has no Dismiss, whichever record it is; an alert, what is for
// information and an ask that is no decision keep theirs.
func TestADecisionIsNotDismissed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	f.task("card", "free")
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, store.ActivityWorking)
	f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceAgentPermission, SourceKey: "ex-1/1", TaskID: "card", ExecutionID: "ex-1", Status: store.ApprovalPending})
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title) VALUES ('op-1', 'card', 'card', 'ex-1', 'action', 'Run it'), ('op-2', 'card', 'card', 'ex-1', 'done', 'It ran'), ('op-3', 'gone', 'gone', 'ex-9', 'action', 'Run that')`)
	f.plan("pl-1", "free")
	f.run("wr-untied", "", "")
	f.exec(`UPDATE workflow_runs SET status = 'waiting', current_step_id = 'work' WHERE id = 'wr-untied'`)
	f.stepStatus("wr-untied", "work", "gate", "waiting", `{}`)
	for _, item := range f.stream() {
		decision := item.Decision != nil
		err := f.attention.Dismiss(ctx, item.ID, item.SourceRevision)
		if decision != item.NoDismiss || errors.Is(err, ErrAttentionDecision) != decision || (err != nil && !decision) {
			t.Errorf("%s %s: no_dismiss %v, dismissed with %v", item.SignalKind, item.SourceKey, item.NoDismiss, err)
		}
	}
	if got := saidOf(f.stream()); len(got) != 3 {
		t.Errorf("after: %q", got)
	}
}

// The first start: what the retired producers left open or dismissed is gone,
// what of it is true is a decision, and one dismissed before is back.
func TestTheUpgradeOfEachRetiredProducer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	f.task("card", "gate", "pr")
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, store.ActivityWorking)
	f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceAgentPermission, SourceKey: "ex-1/1", TaskID: "card", ExecutionID: "ex-1", Status: store.ApprovalPending})
	f.run("wr-1", "gate", "")
	f.stepStatus("wr-1", "work", "gate", "waiting", `{}`)
	f.opened("pr", 7, "feat-7", "main")
	stored := func(producer, signal, key, status string) {
		f.exec(`INSERT INTO attention_items (id, producer, source_key, source_revision, title, reason, category, urgency, signal_kind, navigation_json, actions_json, status, dismissed_revision)
			VALUES (?, ?, ?, '1', 'Look', 'why', 'c', 'normal', ?, '{"kind":"task","target":"x"}', '[]', ?, CASE WHEN ? = 'dismissed' THEN '1' ELSE '' END)`, producer+key, producer, key, signal, status, status)
	}
	for _, of := range [][3]string{
		{"workflows", AttentionSignalWorkflowGate, "wr-1:work"}, {"pull_requests", AttentionSignalPRNeedsYou, "pr:7"}, {"agents", AttentionSignalAgentWaiting, "ex-1"},
		{"interrupted_agents", AttentionSignalAgentsInterrupted, "agents-interrupted"}, {"plans", AttentionSignalPlanDecision, "pl-9"},
		{HandoffAttentionProducer, AttentionSignalHandoffDone, "hf-1"}, {"reviews", AttentionSignalReviewReady, "rt-9"},
	} {
		stored(of[0], of[1], of[2], "open")
		stored(of[0], of[1], of[2]+"-d", "dismissed")
	}
	stored("approvals", AttentionSignalApproval, "ap-1", "dismissed")
	f.exec(`UPDATE attention_items SET source_revision = (SELECT revision FROM approval_requests WHERE id = 'ap-1'), dismissed_revision = (SELECT revision FROM approval_requests WHERE id = 'ap-1') WHERE producer = 'approvals'`)
	stored("updates", AttentionSignalUpdateAvailable, "update", "dismissed")
	f.ok(f.attention.RegisterProducer(NewHandoffAttentionAdapter(f.db, HandoffAttentionOptions{})))
	f.ok(f.attention.RegisterProducer(NewReviewAttentionAdapter(&fakeReviewAttentionSource{})))

	f.ok(f.attention.Retire(ctx))
	want := []string{"approval ap-1", "work_gate gate:wr-1:work", "work_merge merge:acme/widget#7"}
	f.wantStream(want...)
	var left int
	f.ok(f.db.DB().Get(&left, `SELECT COUNT(*) FROM attention_items WHERE status <> 'resolved' AND producer NOT IN ('work', 'approvals')`))
	if left != 1 {
		t.Errorf("%d items stand, want the dismissed update alone", left)
	}
	// Asked again at each start, it changes nothing.
	f.ok(f.attention.Retire(ctx))
	f.wantStream(want...)

	// An older Legato on the database makes its items again, and dismisses a
	// decision: nothing of the former is listed nor counted, the latter is back,
	// and the sweep resolves what it made.
	f.exec(`UPDATE attention_items SET status = 'open', resolved_at = NULL WHERE producer IN ('workflows', 'plans', 'agents', 'pull_requests', 'interrupted_agents', 'handoff')`)
	f.exec(`UPDATE attention_items SET status = 'dismissed', dismissed_revision = source_revision WHERE source_key = 'gate:wr-1:work'`)
	items, err := f.attention.List(ctx, AttentionFilter{})
	f.ok(err)
	if n, err := f.attention.Count(ctx); err != nil || n != len(items) || len(items) != 2 {
		t.Errorf("beside an older Legato: %d counted, %q", n, saidOf(items))
	}
	f.attention.sweep(ctx)
	f.wantStream(want...)
	f.ok(f.db.DB().Get(&left, `SELECT COUNT(*) FROM attention_items WHERE status <> 'resolved' AND producer NOT IN ('work', 'approvals')`))
	if left != 1 {
		t.Errorf("%d items stand after the sweep", left)
	}
}

// Work that cannot be read is no empty snapshot: the items stay.
func TestWorkThatCannotBeReadKeepsItsItems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	f.task("card")
	f.plan("pl-1", "card")
	f.stream()
	unread := NewAttentionService(f.db, nil)
	f.ok(unread.RegisterProducer(NewWorkAttentionAdapter(failingWork{}, f.db)))
	if err := unread.Reconcile(ctx, WorkAttentionProducer); err == nil {
		t.Error("a failed read is a snapshot")
	}
	none := NewAttentionService(f.db, nil)
	f.ok(none.RegisterProducer(NewWorkAttentionAdapter(nil, f.db)))
	if err := none.Reconcile(ctx, WorkAttentionProducer); err == nil {
		t.Error("no engine is a snapshot")
	}
	if got := saidOf(reconciled(t, f.attention)); len(got) != 1 {
		t.Errorf("kept %q", got)
	}
	// Another process that computes nothing gives the same snapshot.
	reading := NewWorkEngine(f.db, WorkEngineOptions{Now: func() time.Time { return f.now.Add(time.Hour) }})
	mine, err := NewWorkAttentionAdapter(f.engine, f.db).Snapshot(ctx)
	f.ok(err)
	theirs, err := NewWorkAttentionAdapter(reading, f.db).Snapshot(ctx)
	f.ok(err)
	if fmt.Sprint(mine) != fmt.Sprint(theirs) {
		t.Errorf("snapshots %+v and %+v", mine, theirs)
	}
}

type failingWork struct{}

func (failingWork) List(context.Context) (WorkItems, error) {
	return WorkItems{}, errors.New("the database is locked")
}

// A live thread tied to no card that waits is one entry, an alert, from what
// is recorded of it; a run that failed is for information, for a week.
func TestUntiedThreadsThatWait(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t)
	for _, run := range []string{"wr-gate", "wr-manual", "wr-paused", "wr-works", "wr-failed", "wr-failed-old", "wr-loop", "wr-held"} {
		f.run(run, "", "")
	}
	f.exec(`UPDATE workflow_runs SET status = 'waiting', current_step_id = 'work'`)
	f.stepStatus("wr-gate", "work", "gate", "waiting", `{}`)
	f.stepStatus("wr-manual", "work", "worktree.remove", "waiting_manual", `{}`)
	f.stepStatus("wr-paused", "work", "agent.run", "paused", `{}`)
	f.exec(`UPDATE workflow_runs SET status = 'failed', error = 'exit 1', completed_at = datetime('now', '-1 day') WHERE id = 'wr-failed'`)
	// From the fixture's clock, not the database's: a real now drifts into
	// the 7 days the fixture's clock lists.
	f.exec(`UPDATE workflow_runs SET status = 'failed', completed_at = ? WHERE id = 'wr-failed-old'`, f.now.Add(-17*24*time.Hour).UTC().Format("2006-01-02 15:04:05"))
	stuck := f.loop(store.ReviewLoop{RunID: "wr-loop", HostTask: "own-wr-loop"}, store.ReviewLoopPR{Number: 7})
	held := f.loop(store.ReviewLoop{RunID: "wr-held", HostTask: "own-wr-held"}, store.ReviewLoopPR{Number: 8})
	f.exec(`UPDATE review_loops SET phase = 'stuck', reason = 'pass 3 did not converge' WHERE id = ?`, stuck)
	f.exec(`UPDATE review_loops SET held = 1 WHERE id = ?`, held)
	f.exec(`INSERT INTO review_briefs (id, loop_id, revision, state, ended_at) VALUES ('rb-1', ?, 1, 'ready', '2026-11-30T05:40:00Z')`, held)
	f.exec(`INSERT INTO review_brief_items (brief_id, id, seq, key, kind, severity) VALUES ('rb-1', 'i-1', 1, 'k', 'decision', 'high')`)
	f.session(store.Execution{ID: "ex-1", ExecutionTaskID: "own-wr-works", Kind: store.ExecutionWorkflowAgent}, store.ActivityWaiting)
	f.exec(`INSERT INTO plans (id, task_id, title, status) VALUES ('pl-1', 'own-wr-works', 'The plan', 'proposed')`)
	f.sweepAll()
	f.exec(`UPDATE work_links SET task_id = NULL`)
	items := reconciled(t, streamAt(t, f.db, f.engine, func() time.Time { return f.now }))
	byKey := map[string]AttentionItem{}
	for _, item := range items {
		byKey[item.SourceKey] = item
	}
	for key, want := range map[string][2]string{
		"untied:run:wr-gate":   {"The run asks you to choose", "/workflows/runs/wr-gate"},
		"untied:run:wr-manual": {"The run waits at a manual step", "/workflows/runs/wr-manual"},
		"untied:run:wr-paused": {"The run is paused at a step that failed", "/workflows/runs/wr-paused"},
		"untied:run:wr-failed": {"The run failed", "/workflows/runs/wr-failed"},
		"untied:loop:" + stuck: {"The review stopped", "/workflows/runs/wr-loop"},
		"untied:brief:rb-1":    {"The review brief has things for you", "/review/brief/" + held},
		"untied:agent:ex-1":    {"The agent waits for your answer", "/agents?task=own-wr-works"},
		"untied:plan:pl-1":     {"The plan waits for your verdict", "/plans/pl-1"},
	} {
		item, listed := byKey[key]
		primary, _ := PrimaryAction(item.Actions)
		if !listed || item.Reason != want[0]+"; it is tied to no card" || primary.Href != want[1] || item.NoDismiss {
			t.Errorf("%s: %+v", key, item)
		}
		tier, signal := AttentionTierAlert, AttentionSignalWorkUntied
		if key == "untied:run:wr-failed" {
			tier, signal = AttentionTierFYI, AttentionSignalWorkflowFailed
		}
		if item.Tier != tier || item.SignalKind != signal {
			t.Errorf("%s is %s, %s", key, item.Tier, item.SignalKind)
		}
	}
	// A steward the operator held waits for nobody, as a tied one's.
	if len(items) != 8 {
		t.Errorf("listed %q", saidOf(items))
	}
	// Tied to a card, each is that card's.
	f.task("card")
	f.exec(`UPDATE work_links SET task_id = 'card'`)
	for _, item := range reconciled(t, f.attention) {
		if strings.HasPrefix(item.SourceKey, "untied:") {
			t.Errorf("still listed: %+v", item)
		}
	}
}

// An untied agent's question is the Reeve's while it can answer, and then the
// operator's, as a tied one's is. A loop of neither an author nor a card that
// stopped says so; the same loop tied to its author is that card's decision.
func TestUntiedQuestionsAndLoops(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t)
	f.task("card")
	f.run("wr-agent", "", "")
	f.session(store.Execution{ID: "ex-1", ExecutionTaskID: "own-wr-agent", Kind: store.ExecutionWorkflowAgent}, "")
	f.session(store.Execution{ID: "ex-2", TaskID: "card", ExecutionTaskID: "card"}, "")
	f.exec(`INSERT INTO reeve_waits (execution_id, task_id, since, told_at) VALUES ('ex-1', 'own-wr-agent', '2026-11-30T05:55:00Z', '2026-11-30T05:55:00Z'), ('ex-2', 'card', '2026-11-30T05:55:00Z', '2026-11-30T05:55:00Z')`)
	adapter := NewWorkAttentionAdapter(f.engine, f.db)
	adapter.Now, adapter.ReeveWakes = func() time.Time { return f.now }, true
	f.engine.opts.ReeveWakes = true
	entries := func() (out []string) {
		t.Helper()
		f.sweepAll()
		inputs, err := adapter.Snapshot(context.Background())
		f.ok(err)
		for _, in := range inputs {
			out = append(out, in.SourceKey+": "+in.Reason)
		}
		return out
	}
	if got := entries(); len(got) != 0 {
		t.Errorf("the Reeve has them: %q", got)
	}
	f.now = f.now.Add(ReeveAnswerWait)
	got := entries()
	if len(got) != 2 || !strings.HasPrefix(got[0], "question:ex-2: ") || !strings.HasSuffix(got[0], "asked the Reeve a question it has not answered") ||
		got[1] != "untied:agent:ex-1: The agent asked the Reeve a question it has not answered; it is tied to no card" {
		t.Errorf("unanswered: %q", got)
	}
	f.exec(`UPDATE reeve_waits SET cleared_at = '2026-11-30T06:20:00Z'`)

	f.run("wr-loop", "", "")
	f.run("wr-author", "", "")
	for number, loop := range map[int]store.ReviewLoop{7: {RunID: "wr-loop", HostTask: "own-wr-loop"}, 8: {RunID: "wr-author", HostTask: "own-wr-author", AuthorTask: "card"}} {
		id := f.loop(loop, store.ReviewLoopPR{Number: number, AuthorTask: loop.AuthorTask})
		f.exec(`UPDATE review_loops SET phase = 'stuck', reason = 'pass 3 did not converge' WHERE id = ?`, id)
	}
	got = entries()
	if len(got) != 2 || got[0] != "stuck_review:"+loopOf(t, f, "wr-author")+": The review stopped: pass 3 did not converge" ||
		got[1] != "untied:loop:"+loopOf(t, f, "wr-loop")+": The review stopped; it is tied to no card" {
		t.Errorf("loops: %q", got)
	}
}

func loopOf(t *testing.T, f *streamFixture, run string) (id string) {
	t.Helper()
	f.ok(f.db.DB().Get(&id, `SELECT id FROM review_loops WHERE run_id = ?`, run))
	return id
}

// A handoff of no card is untied too, once its worker is done with it.
func TestAnUntiedHandoffThatEndedIsListed(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t)
	f.exec(`INSERT INTO workers (instance_id, address, name, main_name, token_secret, paired_at) VALUES ('inst-vm1', 'https://vm-1', 'vm-1', 'desk', 's', '2026-11-30T05:00:00Z')`)
	f.task("gone")
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, last_summary, created_at, updated_at)
		VALUES ('hf-1', 'gone', 'inst-vm1', 'away', 'make-change', 'new-branch', 'acme/widget', 'b', 'Doing', '{"state":"in_progress"}', '2026-11-30T05:00:00Z', '2026-11-30T05:00:00Z')`)
	f.exec(`INSERT INTO work_links (kind, thread_id, task_id, via, updated_at) VALUES ('handoff', 'hf-1', NULL, '', '2026-11-30T05:00:00Z')`)
	items := reconciled(t, f.attention)
	if len(items) != 0 {
		t.Fatalf("while it is worked on: %q", saidOf(items))
	}
	for _, change := range []string{`last_summary = '{"state":"done"}'`, `last_summary = 'no json', lost_at = '2026-11-30T05:30:00Z'`} {
		f.exec(`UPDATE away_tasks SET ` + change)
		items = reconciled(t, f.attention)
		if len(items) != 1 || items[0].SourceKey != "untied:handoff:hf-1" || items[0].Navigation.Target != "gone" {
			t.Errorf("%s: %q", change, saidOf(items))
		}
	}
}

// The log of disagreements has nothing of Attention: what it lists of an item
// is that item's decision.
func TestTheStreamDisagreesInNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, items := surfaceFixture(t)
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title) VALUES ('oi-asks', 'asks', 'asks', 'ex-asks', 'question', 'Which key?')`)
	f.ok(f.db.ApplyWorkLinks(ctx, []store.WorkLink{{Kind: store.WorkLinkOperatorItem, ThreadID: "oi-asks", TaskID: "asks", Via: "test"}}, nil, workNow))
	attention := streamOf(t, f.db, f.engine)
	facts := surfaceFacts()
	hold := func() {
		t.Helper()
		var computed []WorkComputed
		for id, item := range items {
			of := facts[id]
			computed = append(computed, WorkComputed{Item: item, Facts: &of})
		}
		f.log.Compare(ctx, computed)
		f.log.compareNow(ctx)
	}
	differs := func() (out []string) {
		t.Helper()
		rows, err := f.engine.Disagreements(ctx, true)
		f.ok(err)
		for _, row := range rows {
			if row.Surface == WorkSurfaceAttention {
				out = append(out, row.TaskID+": "+row.SurfaceSays)
			}
		}
		return out
	}
	// Argus's case of a card says nothing of its work.
	_, err := attention.Upsert(ctx, AttentionInput{Producer: "argus", SignalKind: AttentionSignalArgusNeedsYou, SourceKey: "case-1", SourceRevision: "1", TaskID: "building", Title: "CI", Reason: "failing",
		Category: "merge", Urgency: "high", Navigation: AttentionNavigation{Kind: "external", Target: "https://argus"}})
	f.ok(err)
	reconciled(t, attention)
	hold()
	if got := differs(); len(got) != 0 {
		t.Errorf("Attention disagrees: %q", got)
	}
	// It is held to the decision, not to saying something.
	f.exec(`UPDATE attention_items SET source_key = 'gate:wr-gate:other' WHERE source_key = 'gate:wr-gate:choose'`)
	hold()
	if got := differs(); !slices.Equal(got, []string{"gate: needs you: gate:wr-gate:other"}) {
		t.Errorf("differs: %q", got)
	}
}

// told is a notifier that keeps what it was asked to send.
type told struct{ sent chan string }

func (n told) Notify(title, message string) error { return n.NotifyLink(title, message, "") }
func (n told) NotifyLink(title, message, link string) error {
	n.sent <- title + " | " + message + " | " + link
	return nil
}
func (told) Configured() bool      { return true }
func (told) CanNotify(string) bool { return true }

// Each decision and alert is told of once: not what stood at the upgrade, not
// twice between two processes or after a restart, and not what its own path
// tells of.
func TestEachDecisionIsToldOfOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	phone := told{make(chan string, 20)}
	ready := false
	opts := AttentionTellerOptions{Desktop: phone, Ntfy: NewNtfyNotifier("", "", ""), Handoff: true, ServerURL: func() string { return "https://desk:3080/" }, Ready: func() bool { return ready }, Now: func() time.Time { return f.now }}
	teller := NewAttentionTeller(f.db, f.attention, opts)
	told := func(want ...string) {
		t.Helper()
		f.sweepAll()
		// A second process tells beside it, and one that has just started.
		for _, each := range []*AttentionTeller{teller, NewAttentionTeller(f.db, streamOf(t, f.db, f.engine), opts), NewAttentionTeller(f.db, f.attention, opts)} {
			f.ok(each.Tell(ctx))
		}
		var got []string
		for range want {
			select {
			case said := <-phone.sent:
				got = append(got, said)
			case <-time.After(5 * time.Second):
				t.Fatalf("told %q, want %q", got, want)
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("told %q, want %q", got, want)
		}
		select {
		case said := <-phone.sent:
			t.Fatalf("told of %q too", said)
		case <-time.After(30 * time.Millisecond):
		}
	}
	f.task("card", "other", "asks")
	f.plan("pl-1", "card")
	_, err := f.attention.Upsert(ctx, AttentionInput{Producer: "restart", SignalKind: AttentionSignalRestartRolledBack, SourceKey: "r-1", SourceRevision: "1", Title: "Rolled back", Reason: "Not healthy",
		Category: "maintenance", Urgency: "high", Navigation: AttentionNavigation{Kind: "settings", Target: "updates"}})
	f.ok(err)
	// Before a sweep of this Legato nothing is told, nor taken as told.
	told()
	ready = true
	// What stood at the upgrade is never told of.
	told()
	told()

	// A decision that appears is, once, with its item's page.
	f.opened("other", 7, "feat-7", "main")
	told("Merge #7 · Test other | #7 is ready to merge | https://desk:3080/mission/other")
	f.now = f.now.Add(time.Minute)
	onBranch := func(s *PRStatus) { s.HeadBranch, s.BaseBranch = "feat-7", "main" }
	f.status(7, "open", "sha-7", f.now, onBranch)
	told()
	// What asks is told of by its own path; an alert is told of.
	f.session(store.Execution{ID: "ex-1", TaskID: "asks", ExecutionTaskID: "asks"}, store.ActivityWaiting)
	f.run("wr-untied", "", "")
	f.exec(`UPDATE workflow_runs SET status = 'waiting', current_step_id = 'work' WHERE id = 'wr-untied'`)
	f.stepStatus("wr-untied", "work", "gate", "waiting", `{}`)
	told("Flow wr-untied | The run asks you to choose; it is tied to no card | https://desk:3080/workflows/runs/wr-untied")
	f.exec(`UPDATE agent_sessions SET activity = 'working'`)
	f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceAgentPermission, SourceKey: "ex-1/1", TaskID: "asks", ExecutionID: "ex-1", Status: store.ApprovalPending})
	told()
	// Gone and true again is another decision: it is told of again.
	f.now = f.now.Add(time.Minute)
	_, err = f.db.MarkPRStatusStale(ctx, "acme/widget", "feat-7", f.now)
	f.ok(err)
	told()
	f.now = f.now.Add(time.Hour)
	f.status(7, "open", "sha-8", f.now, onBranch)
	told("Merge #7 · Test other | #7 is ready to merge | https://desk:3080/mission/other")
	// One that rests on a source behind is not told of until it is read.
	f.task("late")
	f.opened("late", 8, "feat-8", "main")
	f.exec(`UPDATE pr_status SET read_at = '2026-11-29T00:00:00Z' WHERE number = 8`)
	told()
}

// tellers are who is told of an item.
func (f *engineFixture) tellers(opts AttentionTellerOptions, item *AttentionItem) (out []Notifier) {
	f.t.Helper()
	opts.Now = func() time.Time { return f.now }
	item.CreatedAt = f.now.Format(time.RFC3339)
	parts, err := NewAttentionTeller(f.db, NewAttentionService(f.db, nil), opts).parts(context.Background(), item)
	f.ok(err)
	for _, part := range parts {
		if part.to != nil {
			out = append(out, part.to)
		}
	}
	return out
}

// headless is a desktop of a machine nobody is logged in to, broken a notifier
// that fails.
type headless struct{ told }

func (headless) CanShow() bool { return false }

type broken struct {
	told
	tries chan string
}

func (n broken) NotifyLink(title, _, _ string) error {
	n.tries <- title
	return errors.New("no route to host")
}

func (f *streamFixture) notices(like string) (out []string) {
	f.t.Helper()
	f.ok(f.db.DB().Select(&out, `SELECT notice FROM handoff_notices WHERE notice LIKE ? ORDER BY notice`, like))
	return out
}

// Two processes that tell at once tell once; each takes the channels it has: a
// headless one leaves the desktop to the other.
func TestTwoProcessesTellOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	f.task("bell")
	f.ok(f.db.UpdateTaskNotifyEnabled(ctx, "bell", true))
	phone, desktop := told{make(chan string, 40)}, told{make(chan string, 40)}
	serve := AttentionTellerOptions{Ntfy: phone, Desktop: headless{desktop}, Now: func() time.Time { return f.now }}
	tui := AttentionTellerOptions{Ntfy: phone, Desktop: desktop, Now: serve.Now}
	f.sweepAll()
	f.ok(NewAttentionTeller(f.db, f.attention, serve).Tell(ctx))
	for i := range 4 {
		card := fmt.Sprintf("card-%d", i)
		f.task(card)
		f.ok(f.db.UpdateTaskNotifyEnabled(ctx, card, true))
		f.opened(card, 20+i, fmt.Sprintf("feat-%d", i), "main")
	}
	f.sweepAll()
	reconciled(t, f.attention)
	f.ok(NewAttentionTeller(f.db, f.attention, serve).Tell(ctx))
	var all sync.WaitGroup
	start := make(chan struct{})
	for i := range 8 {
		opts := []AttentionTellerOptions{serve, tui}[i%2]
		teller := NewAttentionTeller(f.db, streamOf(t, f.db, f.engine), opts)
		all.Go(func() {
			<-start
			if err := teller.Tell(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	all.Wait()
	time.Sleep(100 * time.Millisecond)
	if len(phone.sent) != 4 || len(desktop.sent) != 4 {
		t.Errorf("the phone was told %d times, the desktop %d, want 4 of each", len(phone.sent), len(desktop.sent))
	}
}

// What cannot be sent is let go and tried again, three times in all; where who
// is told cannot be worked out, nothing is claimed.
func TestAFailedSendIsTriedAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	desktop := broken{told{make(chan string, 1)}, make(chan string, 20)}
	teller := NewAttentionTeller(f.db, f.attention, AttentionTellerOptions{Desktop: desktop, Ntfy: desktop, Handoff: true, Now: func() time.Time { return f.now }})
	f.sweepAll()
	f.ok(teller.Tell(ctx))
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	for i := range 5 {
		f.ok(teller.Tell(ctx))
		if i < attentionTellTries {
			<-desktop.tries
		}
		f.eventually("the try was not kept", func() bool { return len(f.notices("work:%desktop!%")) == min(i+1, attentionTellTries) })
	}
	if len(desktop.tries) != 0 {
		t.Errorf("tried %d times more", len(desktop.tries))
	}
	if got := f.notices("work:%#desktop"); len(got) != 1 {
		t.Errorf("given up, kept %q", got)
	}
	// The bell cannot be read: an error, and no claim of it.
	f.task("other")
	f.opened("other", 8, "feat-8", "main")
	f.exec(`ALTER TABLE task_prefs RENAME TO task_prefs_gone`)
	f.sweepAll()
	if err := teller.Tell(ctx); err == nil {
		t.Error("told although who is told cannot be read")
	}
	if got := f.notices("work:merge:acme/widget#8%"); len(got) != 0 {
		t.Errorf("claimed %q", got)
	}
}

// What stands at the upgrade is taken as told when it is last known too, and
// not at all while the work cannot be read.
func TestTheBaselineOfWhatIsTold(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	desktop := told{make(chan string, 5)}
	opts := AttentionTellerOptions{Desktop: desktop, Now: func() time.Time { return f.now }}
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.exec(`UPDATE pr_status SET read_at = '2026-11-29T00:00:00Z'`)
	if items := f.stream(); len(items) != 1 || !items[0].Decision.LastKnown {
		t.Fatalf("stream %+v", items)
	}
	unread := NewAttentionService(f.db, nil)
	unread.SetWork(failingWork{})
	if err := NewAttentionTeller(f.db, unread, opts).Tell(ctx); err == nil || len(f.notices("%")) != 0 {
		t.Errorf("with no work read: %v, kept %q", err, f.notices("%"))
	}
	teller := NewAttentionTeller(f.db, f.attention, opts)
	f.ok(teller.Tell(ctx))
	f.status(7, "open", "sha-7", f.now, func(s *PRStatus) { s.HeadBranch, s.BaseBranch = "feat-7", "main" })
	if items := f.stream(); items[0].Decision.LastKnown {
		t.Fatalf("read again: %+v", items[0].Decision)
	}
	f.ok(teller.Tell(ctx))
	time.Sleep(30 * time.Millisecond)
	if len(desktop.sent) != 0 {
		t.Errorf("told of what stood at the upgrade: %q", <-desktop.sent)
	}
}

// An alert that went and is true again is told of again, at the same revision.
// An untied agent at its prompt is told of by its own path alone.
func TestAnAlertThatRecursIsToldOfAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	desktop := told{make(chan string, 5)}
	teller := NewAttentionTeller(f.db, f.attention, AttentionTellerOptions{Desktop: desktop, Now: func() time.Time { return f.now }})
	f.sweepAll()
	f.ok(teller.Tell(ctx))
	raise := func() {
		t.Helper()
		_, err := f.attention.Upsert(ctx, AttentionInput{Producer: "credential_channels", SignalKind: AttentionSignalSSHAgentUnserved, SourceKey: "ssh-socket:ex-1", SourceRevision: "listen", Title: "Reload the agent", Reason: "Its SSH agent stopped",
			Category: "agent", Urgency: "high", Navigation: AttentionNavigation{Kind: "agent", Target: "card"}, Actions: openPrimary})
		f.ok(err)
		f.ok(teller.Tell(ctx))
		f.ok(teller.Tell(ctx))
	}
	for i := range 2 {
		// Listed again at another second.
		time.Sleep(time.Duration(i) * 1100 * time.Millisecond)
		raise()
		select {
		case <-desktop.sent:
		case <-time.After(5 * time.Second):
			t.Fatalf("time %d was not told of", i+1)
		}
		f.ok(f.attention.Resolve(ctx, "credential_channels", "ssh-socket:ex-1"))
	}
	f.run("wr-agent", "", "")
	f.session(store.Execution{ID: "ex-1", ExecutionTaskID: "own-wr-agent", Kind: store.ExecutionWorkflowAgent}, store.ActivityWaiting)
	f.wantStream("work_untied untied:agent:ex-1")
	f.ok(teller.Tell(ctx))
	time.Sleep(30 * time.Millisecond)
	if len(desktop.sent) != 0 {
		t.Errorf("told twice: %q", <-desktop.sent)
	}
}

// What was told is dropped once it is old and no longer open; the mark, and
// what is still open, stay.
func TestWhatWasToldIsPruned(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	f.task("card")
	f.plan("pl-1", "card")
	f.sweepAll()
	f.ok(NewAttentionTeller(f.db, f.attention, AttentionTellerOptions{Now: func() time.Time { return f.now }}).Tell(ctx))
	for _, notice := range []string{"hf-1@lost:x", "work:merge:gone@x#phone", "work:merge:gone@x#phone!1", "worker:w:unreachable@y"} {
		_, err := f.db.ClaimNotice(ctx, notice, f.now.Format(time.RFC3339))
		f.ok(err)
	}
	f.exec(`INSERT INTO attention_items (id, producer, source_key, source_revision, title, reason, category, urgency, signal_kind, navigation_json, actions_json, status)
		VALUES ('att-w', 'handoff', 'worker:w:unreachable', 'y', 'vm-1', 'why', 'handoff', 'high', 'worker_unreachable', '{}', '[]', 'open')`)
	told := func(after time.Duration) int {
		f.now = f.now.Add(after)
		f.sweepAll()
		f.ok(NewAttentionTeller(f.db, f.attention, AttentionTellerOptions{Now: func() time.Time { return f.now }}).Tell(ctx))
		return len(f.notices("%"))
	}
	if n := told(29 * 24 * time.Hour); n != 7 {
		t.Errorf("after 29 days %d are kept: %q", n, f.notices("%"))
	}
	if n := told(2 * 24 * time.Hour); n != 4 || len(f.notices(attentionTellMark)) != 1 || len(f.notices("worker:%")) != 1 || len(f.notices("work:plan:pl-1%")) != 2 {
		t.Errorf("after 31 days %d are kept: %q", n, f.notices("%"))
	}
}

// Of a card away on a worker, the main tells what the worker cannot, and a
// review that stopped, with notifications.handoff on.
func TestWhatAMainTellsOfItsAwayCards(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.exec(`INSERT INTO workers (instance_id, address, name, main_name, token_secret, paired_at) VALUES ('inst-vm1', 'https://vm-1', 'vm-1', 'desk', 's', '2026-11-30T05:00:00Z')`)
	item := func(kind, thread string) *AttentionItem {
		return &AttentionItem{Producer: WorkAttentionProducer, SignalKind: workDecisionSignal(kind), Decision: &WorkDecision{ID: kind + ":" + thread, Kind: kind, Since: f.now},
			Work: &CardWork{Worker: &WorkItemWorker{Name: "vm-1"}}, Tier: AttentionTierNeedsYou}
	}
	for id, summary := range map[string]string{"hf-done": `{"state":"done"}`, "hf-failed": `{"state":"failed"}`, "hf-stuck": `{"state":"in_progress","review":{"phase":"stuck"}}`} {
		f.task(id)
		f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, last_summary, created_at, updated_at)
			VALUES (?, ?, 'inst-vm1', 'away', 'make-change', 'new-branch', 'acme/widget', 'b', 'Doing', ?, '2026-11-30T05:00:00Z', '2026-11-30T05:00:00Z')`, id, id, summary)
	}
	f.task("hf-lost")
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, lost_at, created_at, updated_at)
		VALUES ('hf-lost', 'hf-lost', 'inst-vm1', 'away', 'make-change', 'new-branch', 'acme/widget', 'b', 'Doing', '2026-11-30T05:30:00Z', '2026-11-30T05:00:00Z', '2026-11-30T05:00:00Z')`)
	for _, c := range []struct {
		item *AttentionItem
		want bool
	}{
		{item(WorkDecideBringHome, "hf-done"), false}, {item(WorkDecideBringHome, "hf-failed"), true}, {item(WorkDecideBringHome, "hf-lost"), true},
		{item(WorkDecideStuck, "rl-1"), true}, {item(WorkDecideMerge, "acme/widget#7"), false}, {item(WorkDecideAway, "hf-done"), false}, {item(WorkDecideAway, "hf-stuck"), true},
	} {
		for _, on := range []bool{true, false} {
			phone, desktop := told{make(chan string, 1)}, told{make(chan string, 1)}
			tellers := f.tellers(AttentionTellerOptions{Handoff: on, Ntfy: phone, Desktop: desktop}, c.item)
			if want := c.want && on; want && !slices.Equal(tellers, []Notifier{phone}) || !want && len(tellers) > 0 {
				t.Errorf("%s, handoff %v: told with %v", c.item.Decision.ID, on, tellers)
			}
		}
	}
}

// The phone is told of a card's decisions and alerts where the operator turned
// the card's bell on, and of nothing that has no card; the desktop of both,
// where it is on. An install with a topic alone is told of none of it.
func TestTheBellDecidesWhatThePhoneIsTold(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("bell", "quiet")
	f.ok(f.db.UpdateTaskNotifyEnabled(ctx, "bell", true))
	phone, desktop := told{make(chan string, 1)}, told{make(chan string, 1)}
	for _, c := range []struct {
		task          string
		phone, screen bool
	}{{"bell", true, true}, {"quiet", false, true}, {"", false, true}} {
		for _, item := range []*AttentionItem{
			{Producer: WorkAttentionProducer, SignalKind: AttentionSignalWorkMerge, TaskID: c.task, Decision: &WorkDecision{ID: "merge:x", Kind: WorkDecideMerge}, Work: &CardWork{}},
			{Producer: "credential_channels", SignalKind: AttentionSignalSSHAgentUnserved, TaskID: c.task, Tier: AttentionTierAlert},
		} {
			tellers := f.tellers(AttentionTellerOptions{Ntfy: phone, Desktop: desktop, Handoff: true}, item)
			if slices.Contains(tellers, Notifier(phone)) != c.phone || slices.Contains(tellers, Notifier(desktop)) != c.screen {
				t.Errorf("%s of %q is told with %v", item.SignalKind, c.task, tellers)
			}
		}
	}
	// Told of with the bell off, it is not told of when the bell is turned on.
	stream := &streamFixture{engineFixture: f, attention: streamOf(t, f.db, f.engine)}
	teller := NewAttentionTeller(f.db, stream.attention, AttentionTellerOptions{Ntfy: phone, Now: func() time.Time { return f.now }})
	f.sweepAll()
	f.ok(teller.Tell(ctx))
	for i, card := range []string{"quiet", "bell"} {
		f.opened(card, 7+i, fmt.Sprintf("feat-%d", 7+i), "main")
	}
	f.sweepAll()
	f.ok(teller.Tell(ctx))
	if said := <-phone.sent; !strings.HasPrefix(said, "Merge #8") {
		t.Errorf("told %q", said)
	}
	f.ok(f.db.UpdateTaskNotifyEnabled(ctx, "quiet", true))
	f.ok(teller.Tell(ctx))
	select {
	case said := <-phone.sent:
		t.Errorf("told %q", said)
	case <-time.After(30 * time.Millisecond):
	}
}

// A live run tied to an archived card, of which the engine has no item, is
// untied: listed while it waits, and among Mission Control's untied threads.
// What the card left behind is not.
func TestAnArchivedCardsRunIsUntied(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newStreamFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	f.run("wr-failed", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'waiting', current_step_id = 'work'`)
	f.exec(`UPDATE workflow_runs SET status = 'failed', completed_at = datetime('now', '-1 day') WHERE id = 'wr-failed'`)
	f.stepStatus("wr-1", "work", "gate", "waiting", `{}`)
	f.exec(`INSERT INTO plans (id, task_id, title, status) VALUES ('pl-1', 'card', 'The plan', 'proposed')`)
	f.wantStream("work_gate gate:wr-1:work")
	f.exec(`UPDATE tasks SET archived_at = datetime('now') WHERE id = 'card'`)
	items := f.wantStream("work_untied untied:run:wr-1")
	if items[0].Reason != "The run asks you to choose; its card is archived" || items[0].NoDismiss {
		t.Errorf("entry %+v", items[0])
	}
	untied, err := f.links.Untied(ctx)
	f.ok(err)
	if len(untied) != 1 || untied[0].ThreadID != "wr-1" || !untied[0].Archived {
		t.Errorf("untied %+v", untied)
	}
}

// What is asked stays in the stream though nothing of the card runs any more,
// in Done too, until it is answered.
func TestAnAskOutlivesItsAgent(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t)
	for key, signal := range map[string]string{"plan-parked": "work_plan plan:pl-parked@1", "plan-done": "work_plan plan:pl-done@1", "question-ended": "operator_question op-ended"} {
		facts := factsOf(t, key)
		f.task(key)
		f.exec(`UPDATE tasks SET status = ? WHERE id = ?`, facts.Card.Column, key)
		for _, plan := range facts.Plans {
			f.exec(`INSERT INTO plans (id, task_id, name, title, status, latest_revision) VALUES (?, ?, ?, ?, 'proposed', 1)`, plan.ID, key, plan.ID, plan.Title)
		}
		for _, ask := range facts.Asks {
			f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title) VALUES (?, ?, ?, 'ex-gone', 'question', ?)`, ask.ID, key, key, ask.Title)
		}
		items := f.stream()
		if got := saidOf(items); !slices.Contains(got, signal) {
			t.Errorf("%s: %q, want %q", key, got, signal)
		}
	}
	if len(f.stream()) != 3 {
		t.Errorf("listed %q", saidOf(f.stream()))
	}
	// Park is still the other way out: it lists the plan it would reject.
	park, err := f.engine.Park(context.Background(), OperatorCaller(), "plan-parked", "Later", "")
	f.ok(err)
	if len(park.Stops) != 1 || park.Stops[0].ID != "pl-parked" {
		t.Errorf("Park would stop %+v", park.Stops)
	}
	f.exec(`UPDATE plans SET status = 'approved'`)
	f.exec(`UPDATE operator_items SET status = 'closed'`)
	f.wantStream()
	f.wantState("plan-parked", WorkParked)
	f.wantState("plan-done", WorkDone)
	f.wantState("question-ended", WorkParked)
}

// The engine's writes reconcile the producer.
func TestTheWorkProducerFollowsTheEngine(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newEngineFixture(t)
	bus := events.New()
	f.engine.opts.Bus = bus
	attention := NewAttentionService(f.db, bus)
	attention.SetWork(f.engine)
	f.ok(attention.RegisterProducerWithEvents(NewWorkAttentionAdapter(f.engine, f.db), WorkAttentionEvents...))
	defer attention.StartEventReconciliation(ctx)()
	f.task("card")
	f.run("wr-1", "card", "")
	f.stepStatus("wr-1", "work", "gate", "waiting", `{}`)
	f.sweepAll()
	f.eventually("the gate is not listed", func() bool {
		items, err := attention.List(ctx, AttentionFilter{})
		return err == nil && len(items) == 1 && items[0].SourceKey == "gate:wr-1:work"
	})
	f.exec(`UPDATE workflow_steps SET status = 'succeeded'`)
	f.sweepAll()
	f.eventually("the gate is still listed", func() bool {
		items, err := attention.List(ctx, AttentionFilter{})
		return err == nil && len(items) == 0
	})
}
