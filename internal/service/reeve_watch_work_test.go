package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// itemIs keeps a work item of a card as the engine would.
func (f *watchFixture) itemIs(t *testing.T, card, state string, also ...func(*WorkItem)) {
	t.Helper()
	item := WorkItem{TaskID: card, Key: "LEG-7", Title: "Docker in the sandbox", WorkState: WorkState{State: state, Lane: workLanes[state], Rule: "test", Reason: "because of it"}, AsOf: f.now}
	for _, change := range also {
		change(&item)
	}
	if _, err := f.db.ApplyWorkItems(context.Background(), store.WorkItemsWrite{Changed: []store.WorkItemRow{rowOfWork(item)}}); err != nil {
		t.Fatal(err)
	}
}

func (f *watchFixture) itemGone(t *testing.T, card string) {
	t.Helper()
	if _, err := f.db.ApplyWorkItems(context.Background(), store.WorkItemsWrite{Gone: []string{card}}); err != nil {
		t.Fatal(err)
	}
}

// Entering Needs you, or Stalled waiting for a nudge, is told once, by a
// restarted Legato too; entering anything else is not.
func TestOnlyTwoPlacesOfAWorkItemAreTold(t *testing.T) {
	t.Parallel()
	for state, says := range map[string]string{
		WorkNeedsDecision: "T-1 LEG-7 (Docker in the sandbox) entered Needs you", WorkReadyToMerge: "entered Needs you", WorkNeedsReview: "entered Needs you",
		WorkStalledNudge:   "T-1 LEG-7 (Docker in the sandbox) stalled, and waits for a nudge",
		WorkStalledHealing: "", WorkBlocked: "", WorkInReview: "", WorkLanding: "", WorkDone: "", WorkParked: "",
	} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f := newWatchFixture(t)
			f.itemIs(t, f.task, WorkBuilding)
			if err := f.watch.Watch(context.Background(), f.reeve, f.task, nil); err != nil {
				t.Fatal(err)
			}
			f.itemIs(t, f.task, state)
			f.after(t, ReeveWatchCheckEvery) // queued, not yet told
			f.watch = f.newWatcher()
			got := strings.Join(f.settle(t), "")
			if (says == "") != (got == "") || !strings.Contains(got, says) {
				t.Fatalf("told %q, want %q", got, says)
			}
			if says != "" {
				mustContain(t, got, "[legato agent]", `because of it`, "[Open it](/mission/T-1)")
			}
			f.watch = f.newWatcher()
			if again := f.settle(t); len(again) != 0 {
				t.Fatalf("told again: %q", again)
			}
		})
	}
}

// Leaving either is told, as what it is now; from one to the other is one
// event; a watch that did not ask hears nothing.
func TestAWorkItemThatLeavesIsTold(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	f.watchAll(t, f.task, WatchWork)
	f.itemIs(t, f.task, WorkStalledNudge, func(item *WorkItem) { item.Stall = &WorkStall{Nudge: &WorkNudge{Label: "Tell the agent"}} })
	mustContain(t, strings.Join(f.settle(t), ""), "waits for a nudge: Tell the agent", "POST /api/work-items/<task>/nudge")
	f.itemIs(t, f.task, WorkNeedsDecision, func(item *WorkItem) { item.Decision = &WorkDecision{Verb: "Decide"} })
	got := strings.Join(f.settle(t), "")
	mustContain(t, got, "entered Needs you: Decide")
	if strings.Contains(got, "left") {
		t.Errorf("told twice of one change:\n%s", got)
	}
	f.itemIs(t, f.task, WorkReadyToMerge) // Needs you still
	if got := f.settle(t); len(got) != 0 {
		t.Errorf("told within Needs you: %q", got)
	}
	f.itemIs(t, f.task, WorkDone)
	mustContain(t, strings.Join(f.settle(t), ""), "left Needs you, now done")
	f.itemIs(t, f.task, WorkReadyToMerge)
	f.settle(t)
	f.itemGone(t, f.task)
	mustContain(t, strings.Join(f.settle(t), ""), "left Needs you")

	f.watchAll(t, f.task, WatchExited)
	f.itemIs(t, f.task, WorkNeedsDecision)
	if got := f.settle(t); len(got) != 0 {
		t.Errorf("a watch that did not ask: %q", got)
	}
}

// On a decision the message says whether the operator is on Mission Control
// as it is delivered: only otherwise does the Reeve speak of it.
func TestTheReeveIsToldWhetherTheOperatorSeesIt(t *testing.T) {
	t.Parallel()
	for on, says := range map[bool]string{true: "The operator is on Mission Control and sees there what needs them: say nothing of it.", false: "The operator is not on Mission Control: tell them in one line, with the item's link."} {
		f := newWatchFixture(t)
		f.watch.opts.OnMission = func() bool { return on }
		f.watchAll(t, f.task, WatchWork)
		f.itemIs(t, f.task, WorkReadyToMerge)
		mustContain(t, strings.Join(f.settle(t), ""), says)
	}
}

// An item outlives its agent: once the agent exited its watch tells of the
// item alone, until that is done, parked or gone.
func TestAWatchOutlivesItsAgentForItsWorkItem(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, end := range []func(*watchFixture, *testing.T){
		func(f *watchFixture, t *testing.T) { f.itemIs(t, f.task, WorkDone) },
		func(f *watchFixture, t *testing.T) { f.itemIs(t, f.task, WorkParked) },
		func(f *watchFixture, t *testing.T) { f.itemGone(t, f.task) },
	} {
		f := newWatchFixture(t)
		f.itemIs(t, f.task, WorkInReview)
		f.watchAll(t, f.task, ReeveWatchDefaults...)
		if err := f.db.UpdateAgentSessionStatus(ctx, f.task, "dead"); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(f.settle(t), ""); strings.Count(got, "→ exited") != 1 || strings.Contains(got, "watch has ended") {
			t.Fatalf("the exit: %q", got)
		}
		f.watch = f.newWatcher()
		f.itemIs(t, f.task, WorkReadyToMerge)
		if got := strings.Join(f.settle(t), ""); !strings.Contains(got, "entered Needs you") || strings.Contains(got, "exited") {
			t.Fatalf("after the exit: %q", got)
		}
		end(f, t)
		f.settle(t)
		if watches, _ := f.db.ListReeveWatches(ctx); len(watches) != 0 {
			t.Fatalf("still watched: %+v", watches)
		}
	}
}

// Two watched agents of one card tell of it once.
func TestAnItemOfTwoWatchedAgentsIsToldOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newWatchFixture(t)
	f.addAgent(t, "T-2", "Its other agent")
	if _, err := f.db.DB().Exec(`UPDATE executions SET task_id = 'T-1' WHERE id = 'ex-T-2'`); err != nil {
		t.Fatal(err)
	}
	f.itemIs(t, f.task, WorkBuilding)
	f.watchAll(t, f.task, WatchWork)
	f.watchAll(t, "T-2", WatchWork)
	if card := f.watch.watchedCard(ctx, "T-2", ""); card != f.task {
		t.Fatalf("the owner rules say %q", card)
	}
	f.itemIs(t, f.task, WorkReadyToMerge)
	if got := strings.Join(f.settle(t), ""); strings.Count(got, "entered Needs you") != 1 {
		t.Fatalf("told: %q", got)
	}
}

// waiting and error are the glance's: a plan and an unanswered question to
// the Reeve are waiting, an item it posted is told of itself, background work
// and a question the Reeve has are work.
func TestWaitingIsTheGlances(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		does func(*watchFixture, *testing.T)
		want string
	}{
		"background": {func(f *watchFixture, t *testing.T) { f.activity(t, f.task, store.ActivityBackground) }, ""},
		"idle":       {func(f *watchFixture, t *testing.T) { f.activity(t, f.task, "") }, ""},
		"error":      {func(f *watchFixture, t *testing.T) { f.activity(t, f.task, store.ActivityError) }, "running → error"},
		"asked the Reeve": {func(f *watchFixture, t *testing.T) {
			f.activity(t, f.task, "")
			if err := f.db.OpenReeveWait(ctx, f.task, "ex-T-1", f.now); err != nil {
				t.Fatal(err)
			}
		}, ""},
		"the Reeve did not answer": {func(f *watchFixture, t *testing.T) {
			f.activity(t, f.task, "")
			if err := f.db.OpenReeveWait(ctx, f.task, "ex-T-1", f.now.Add(-2*ReeveUntoldWait)); err != nil {
				t.Fatal(err)
			}
		}, "It waits on you for your answer"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newWatchFixture(t)
			f.watchAll(t, f.task, ReeveWatchDefaults...)
			tc.does(f, t)
			got := strings.Join(f.settle(t), "")
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Errorf("told %q, want %q", got, tc.want)
			}
		})
	}

	f := newWatchFixture(t)
	f.watchAll(t, f.task, ReeveWatchDefaults...)
	f.activity(t, f.task, "")
	if _, err := PostOperatorItem(ctx, f.db, OperatorItemInput{TaskID: f.task, ExecutionID: "ex-T-1", Kind: OperatorItemAction, Title: "Run it"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.settle(t), ""); !strings.Contains(got, "has something for the operator") || strings.Contains(got, "→ waiting") {
		t.Errorf("an item: %q", got)
	}
	f.activity(t, f.task, store.ActivityWaiting)
	mustContain(t, strings.Join(f.settle(t), ""), "→ waiting")
}

// Watches kept from before, and the names an older Reeve still asks by.
func TestRetiredWatchEvents(t *testing.T) {
	t.Parallel()
	for kept, want := range map[string]string{
		formerWatchDefaults: "work,waiting,error,exited,note", "": "work,waiting,error,exited,note",
		"exited,pr": "work,exited", "idle,background": "idle", "waiting,exited": "waiting,exited",
	} {
		if got := strings.Join(splitEvents(kept), ","); got != want {
			t.Errorf("%q is %s, want %s", kept, got, want)
		}
	}
	if got, err := parseWatchEvents([]string{"background", "pr", "stage"}); err != nil || strings.Join(got, ",") != "work,stage" {
		t.Errorf("%v, %v", got, err)
	}
}

// A watch that has seen nothing of a work item takes it as it is: an item in
// Needs you before then is no news.
func TestTheFirstLookAtAWorkItemIsNoNews(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	f.itemIs(t, f.task, WorkReadyToMerge)
	f.watchAll(t, f.task, WatchWork)
	if got := f.settle(t); len(got) != 0 {
		t.Errorf("told of what was: %q", got)
	}
	// One kept by an older Legato.
	if err := f.db.SetReeveWatchSeen(context.Background(), f.task, `{"state":"running","told":true}`); err != nil {
		t.Fatal(err)
	}
	if got := f.settle(t); len(got) != 0 {
		t.Errorf("told after an update: %q", got)
	}
}

func TestMissionPresence(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	p := NewMissionPresence(func() time.Time { return now })
	if p.On() || (*MissionPresence)(nil).On() {
		t.Fatal("nobody is there yet")
	}
	p.Set(1, true)
	p.Set(2, true)
	p.Set(1, false)
	if !p.On() {
		t.Error("the other process's operator is there")
	}
	now = now.Add(MissionPresenceKept)
	if p.On() {
		t.Error("a process that went without a word counts still")
	}
	p.Set(2, true)
	p.Set(2, false)
	if p.On() {
		t.Error("left, but counts")
	}
}

// The role prompt answers where work is from the tool, with its time, and
// tells the Reeve to report no progress.
func TestTheRolePromptReadsTheEngineAndReportsNoProgress(t *testing.T) {
	t.Parallel()
	for _, want := range []string{"work_items", "as-of time", "never work out a state from", "Never report progress", "one line", "Mission Control", "once for each stall"} {
		if !strings.Contains(ReeveRolePrompt, want) {
			t.Errorf("the role prompt lacks %q", want)
		}
	}
	for _, gone := range []string{"has a pull request opened or changed", "idle or only working in the background", "glance says whether"} {
		if strings.Contains(ReeveRolePrompt, gone) {
			t.Errorf("the role prompt still says %q", gone)
		}
	}
	for _, prompt := range []string{ReeveVoicePrompt, ReeveGlassesPrompt} {
		if !strings.Contains(prompt, "work_items") {
			t.Errorf("a spoken question is not answered from the tool: %s", prompt)
		}
	}
}

// twoOfOneCard is a fixture whose T-1 and T-2 both work on the card T-1.
func twoOfOneCard(t *testing.T) *watchFixture {
	t.Helper()
	f := newWatchFixture(t)
	f.addAgent(t, "T-2", "Its other agent")
	if _, err := f.db.DB().Exec(`UPDATE executions SET task_id = 'T-1' WHERE id = 'ex-T-2'`); err != nil {
		t.Fatal(err)
	}
	f.itemIs(t, f.task, WorkBuilding)
	f.watchAll(t, f.task, WatchWork, WatchWaiting)
	f.watchAll(t, "T-2", WatchWork, WatchWaiting)
	return f
}

// Nor twice when the item moves between the looks of one check, or Legato
// ends between them.
func TestAnItemOfTwoWatchedAgentsIsToldOnceAcrossChecks(t *testing.T) {
	t.Parallel()
	conversation := func(f *watchFixture, of string, does func()) {
		f.activity(t, of, store.ActivityWaiting)
		f.watch.opts.Conversation = func(_ context.Context, taskID string) (*ConversationTail, error) {
			if taskID == of {
				does()
			}
			return nil, ErrNoNativeEndpoint
		}
	}
	once := func(f *watchFixture) {
		t.Helper()
		if got := strings.Join(f.settle(t), ""); strings.Count(got, "entered Needs you") != 1 {
			t.Errorf("told: %q", got)
		}
	}
	f := twoOfOneCard(t)
	conversation(f, "T-1", func() { f.itemIs(t, f.task, WorkReadyToMerge) })
	once(f)

	f = twoOfOneCard(t)
	f.itemIs(t, f.task, WorkReadyToMerge)
	conversation(f, "T-2", func() { panic("Legato ends") })
	func() {
		defer func() { _ = recover() }()
		f.after(t, ReeveWatchCheckEvery)
		t.Error("it did not end")
	}()
	f.watch = f.newWatcher()
	once(f)
}

// An agent that moves to a card another watch tells of brings no news of it.
func TestAnAgentThatJoinsAWatchedCardIsNoNews(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	f.addAgent(t, "T-2", "Another")
	f.watchAll(t, f.task, WatchWork)
	f.watchAll(t, "T-2", WatchWork)
	f.itemIs(t, f.task, WorkReadyToMerge)
	mustContain(t, strings.Join(f.settle(t), ""), "entered Needs you")
	if _, err := f.db.DB().Exec(`UPDATE executions SET task_id = 'T-1' WHERE id = 'ex-T-2'`); err != nil {
		t.Fatal(err)
	}
	if got := f.settle(t); len(got) != 0 {
		t.Errorf("told again: %q", got)
	}
}

// The call to act is of where an item is as the message is delivered.
func TestATransitionThatPassedCallsForNothing(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	f.watchAll(t, f.task, WatchWork)
	f.activity(t, f.reeve, store.ActivityWorking) // in a turn: nothing is delivered
	f.itemIs(t, f.task, WorkReadyToMerge, func(item *WorkItem) { item.Decision = &WorkDecision{Verb: "Merge"} })
	f.settle(t)
	f.itemIs(t, f.task, WorkStalledNudge, func(item *WorkItem) { item.Stall = &WorkStall{Nudge: &WorkNudge{Label: "Tell the agent"}} })
	f.settle(t)
	f.itemGone(t, f.task)
	f.settle(t)
	f.activity(t, f.reeve, "")
	got := strings.Join(f.settle(t), "")
	mustContain(t, got, "entered Needs you, and has left since", "waits for a nudge, and has left since", "left Stalled")
	for _, call := range []string{"Merge", "Tell the agent", "/nudge", "Mission Control"} {
		if strings.Contains(got, call) {
			t.Errorf("calls for %q still:\n%s", call, got)
		}
	}
}

// Whatever concerns the operator is spoken of, or not, by one rule.
func TestOneRuleSaysWhetherToSpeakToTheOperator(t *testing.T) {
	t.Parallel()
	asks := WatchEvent{TaskID: "T-1", Kind: WatchWaiting, To: WatchWaiting, Asks: "permission to use Bash: rm x"}
	for name, events := range map[string][]WatchEvent{
		"a question":             {asks},
		"an item for them":       {{TaskID: "T-1", Kind: WatchOperatorItem, Detail: "action: Run it"}},
		"a question on its card": {asks, {TaskID: "T-1", Kind: WatchWork, To: WorkLaneNeedsYou, State: WorkNeedsDecision}},
	} {
		on, off := WatchMessage(events, true), WatchMessage(events, false)
		if !strings.Contains(on, "say nothing of it") || strings.Contains(on, "tell the operator") || strings.Contains(on, "tell them") {
			t.Errorf("%s, on Mission Control:\n%s", name, on)
		}
		if strings.Contains(off, "say nothing") || strings.Count(off, "tell them in one line") != 1 {
			t.Errorf("%s, elsewhere:\n%s", name, off)
		}
		if strings.Contains(name, "question") {
			mustContain(t, on, "Never answer a permission prompt yourself")
			mustContain(t, off, "Never answer a permission prompt yourself: tell the operator what it asks.")
		}
	}
	for _, e := range []WatchEvent{{Kind: WatchNote}, {Kind: WatchWaiting, To: WatchWaiting, Asks: waitsOnReeve}, {Kind: WatchWork, From: WorkLaneNeedsYou}} {
		if got := WatchMessage([]WatchEvent{e}, true); strings.Contains(got, "Mission Control") {
			t.Errorf("none of the operator's: %s", got)
		}
	}
}

// What an older Legato queued and this one no longer tells of.
func TestEventsQueuedByAnOlderLegato(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newWatchFixture(t)
	queue := func(body string) {
		t.Helper()
		if err := f.db.QueueReeveWatchEvent(ctx, f.task, body); err != nil {
			t.Fatal(err)
		}
	}
	queue(`{"task_id":"T-1","title":"One","kind":"background","from":"running","to":"background","at":"2026-11-12T08:00:00Z"}`)
	if got := f.settle(t); len(got) != 0 {
		t.Errorf("told: %q", got)
	}
	queue(`{"task_id":"T-1","title":"One","kind":"background","from":"running","to":"background","at":"2026-11-12T08:00:00Z"}`)
	queue(`{"task_id":"T-1","title":"One","kind":"pr","detail":"opened pull request #7 (o/r): open","at":"2026-11-12T08:00:00Z"}`)
	got := strings.Join(f.settle(t), "")
	mustContain(t, got, "An agent you watch:", "- T-1 (One) opened pull request #7 (o/r): open\n")
	if strings.Contains(got, "→") {
		t.Errorf("an event with nothing to say:\n%s", got)
	}
	if left, _ := f.db.ListReeveWatchEvents(ctx, 10); len(left) != 0 {
		t.Errorf("kept: %+v", left)
	}
}

// A watch kept only for its work item tells of nothing else.
func TestAnExitedAgentsWatchTellsOnlyOfItsWork(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newWatchFixture(t)
	f.itemIs(t, f.task, WorkInReview)
	f.watchAll(t, f.task)
	if err := f.db.UpdateAgentSessionStatus(ctx, f.task, "dead"); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	if _, err := AddTaskNote(ctx, f.db, f.task, "A note after it", "agent"); err != nil {
		t.Fatal(err)
	}
	if _, err := PostOperatorItem(ctx, f.db, OperatorItemInput{TaskID: f.task, ExecutionID: "ex-T-1", Kind: OperatorItemAction, Title: "Run it"}); err != nil {
		t.Fatal(err)
	}
	if got := f.settle(t); len(got) != 0 {
		t.Errorf("told: %q", got)
	}
	f.itemIs(t, f.task, WorkReadyToMerge)
	mustContain(t, strings.Join(f.settle(t), ""), "entered Needs you")
}

// Defaults are for a watch that asked for nothing.
func TestAWatchOfRetiredEventsAloneTellsOfNone(t *testing.T) {
	t.Parallel()
	if got := splitEvents("background"); got == nil || len(got) != 0 {
		t.Errorf("a kept one: %v", got)
	}
	f := newWatchFixture(t)
	if err := f.watch.Watch(context.Background(), f.reeve, f.task, []string{"background"}); err == nil || !strings.Contains(err.Error(), "watch any of work") {
		t.Errorf("asked for now: %v", err)
	}
	if watches, _ := f.db.ListReeveWatches(context.Background()); len(watches) != 0 {
		t.Errorf("watched: %+v", watches)
	}
}
