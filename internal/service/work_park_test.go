package service

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// parkFixture is an engine with something of each kind that park stops, of
// card, and the same of another, whose loops it gives.
func newParkFixture(t *testing.T) (*engineFixture, *actorLog, map[string]string) {
	t.Helper()
	f, did, loops := newEngineFixture(t), &actorLog{}, map[string]string{}
	acts := WorkActors{}
	for act, id := range map[string]func(WorkActOn) string{
		WorkActCancelRun: func(on WorkActOn) string { return on.RunID }, WorkActEndLoop: func(on WorkActOn) string { return on.LoopID },
		WorkActStopAgent:     func(on WorkActOn) string { return on.TaskID + " " + on.Slot + " " + on.ID },
		WorkActCloseApproval: func(on WorkActOn) string { return on.ID }, WorkActCloseItem: func(on WorkActOn) string { return on.ID },
		WorkActRejectPlan: func(on WorkActOn) string { return on.ID }, WorkActCloseBrief: func(on WorkActOn) string { return on.ID },
	} {
		acts[act] = func(_ context.Context, on WorkActOn, _ string) error {
			did.did = append(did.did, act+" "+id(on))
			return did.fail
		}
	}
	f.engine.SetActors(acts)
	f.task("card", "other")
	for _, card := range []string{"card", "other"} {
		f.run("wr-"+card, card, "")
		f.run("wr-child-"+card, "", "wr-"+card)
		f.exec(`UPDATE workflow_runs SET status = 'running' WHERE id IN (?, ?)`, "wr-"+card, "wr-child-"+card)
		f.session(store.Execution{ID: "ex-" + card, TaskID: card, ExecutionTaskID: card}, store.ActivityWorking)
		f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title) VALUES (?, ?, ?, ?, 'question', 'Which?')`, "op-"+card, card, card, "ex-"+card)
		f.exec(`INSERT INTO approval_requests (id, source, source_key, task_id, execution_id, title) VALUES (?, 'credential', ?, ?, ?, 'Push')`, "ap-"+card, "ex-"+card+"/git", card, "ex-"+card)
		rl := f.loop(store.ReviewLoop{HostTask: "own-wr-child-" + card, RunID: "wr-child-" + card, AuthorTask: card}, store.ReviewLoopPR{Number: map[string]int{"card": 7, "other": 8}[card]})
		loops[card] = rl
		f.exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state) VALUES (?, ?, ?, 1, 'ready')`, "rb-"+card, rl, card)
		f.exec(`INSERT INTO review_brief_items (brief_id, id, seq, key, kind, severity, title) VALUES (?, 'i1', 1, 'k', 'decision', 'high', 'Look')`, "rb-"+card)
		f.exec(`INSERT INTO plans (id, task_id, name, title, status, latest_revision) VALUES (?, ?, 'p', 'Do it', 'proposed', 1)`, "pl-"+card, card)
	}
	f.exec(`UPDATE workflow_runs SET created_at = '2026-11-30 05:00:00'`)
	f.exec(`UPDATE review_loops SET created_at = '2026-11-30T05:00:00Z'`)
	f.exec(`UPDATE agent_sessions SET started_at = '2026-11-30 05:00:00'`)
	f.sweepAll()
	return f, did, loops
}

// Park lists what it stops, and confirmed, stops that and nothing else.
func TestParkStopsWhatItListed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, did, loops := newParkFixture(t)
	listed, err := f.engine.Park(ctx, operator, "card", " Not now ", "")
	f.ok(err)
	var acts []string
	for _, s := range listed.Stops {
		acts = append(acts, s.Act+" "+s.ID)
		if s.Label == "" {
			t.Errorf("%s has no label", s.ID)
		}
	}
	want := []string{"cancel_run wr-card", "cancel_run wr-child-card", "end_loop " + loops["card"], "stop_agent ex-card", "close_approval ap-card", "close_item op-card", "reject_plan pl-card", "close_brief rb-card"}
	if !slices.Equal(acts, want) || listed.Parked || listed.Reason != "Not now" || len(did.did) != 0 {
		t.Fatalf("listed %v (%+v), did %v; want %v", acts, listed, did.did, want)
	}

	// What is confirmed must be what was listed.
	if _, err := f.engine.Park(ctx, operator, "card", "Not now", "yes"); !errors.Is(err, ErrParkChanged) || len(did.did) != 0 {
		t.Fatalf("another word: %v, did %v", err, did.did)
	}
	parked, err := f.engine.Park(ctx, operator, "card", "Not now", listed.Confirm)
	f.ok(err)
	did.want(t, "cancel_run wr-card", "cancel_run wr-child-card", "end_loop " + loops["card"], "stop_agent card main ex-card", "close_approval ap-card", "close_item op-card", "reject_plan pl-card", "close_brief rb-card")
	if !parked.Parked {
		t.Error("not parked")
	}

	// Once it is all stopped, the item is parked, where its card is.
	f.exec(`UPDATE workflow_runs SET status = 'cancelled' WHERE id LIKE '%-card'`)
	f.exec(`UPDATE agent_sessions SET status = 'dead' WHERE task_id = 'card'`)
	f.exec(`UPDATE operator_items SET status = 'closed' WHERE id = 'op-card'`)
	f.exec(`UPDATE plans SET status = 'rejected' WHERE id = 'pl-card'`)
	f.exec(`UPDATE approval_requests SET status = 'withdrawn' WHERE id = 'ap-card'`)
	f.exec(`UPDATE review_loops SET state = 'closed', outcome = 'cancelled', closed_at = ? WHERE id = ?`, f.now.Format(time.RFC3339), loops["card"])
	f.exec(`UPDATE review_briefs SET queue_done_at = ? WHERE id = 'rb-card'`, f.now.Format(time.RFC3339))
	f.sweepAll()
	item := f.wantState("card", WorkParked)
	if item.Rule != WorkRuleParked || item.Reason != "Parked: Not now" || item.Decision != nil {
		t.Errorf("item %+v", item)
	}
	f.wantState("other", WorkNeedsDecision)
	m, err := f.engine.Measures(ctx, 7)
	f.ok(err)
	if m.Parked != 4 || m.WithoutAct != 0 || m.Unknown != 0 {
		t.Errorf("measures %+v, want its decisions parked", m)
	}
}

// A park stands over an open pull request, until work on the item begins
// again: from then it is as any other, and stays so when that ends.
func TestAParkStandsUntilWorkBegins(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	f.wantState("card", WorkReadyToMerge)
	listed, err := f.engine.Park(ctx, operator, "card", "Superseded", "")
	f.ok(err)
	if len(listed.Stops) != 0 {
		t.Fatalf("stops %+v", listed.Stops)
	}
	_, err = f.engine.Park(ctx, operator, "card", "Superseded", listed.Confirm)
	f.ok(err)
	f.sweepAll()
	f.wantState("card", WorkParked)
	if view, err := f.engine.View(ctx); err != nil || view.Parked != 1 || view.NeedsYou.Max != 0 {
		t.Errorf("view %+v: %v", view.NeedsYou, err)
	}
	f.now = f.now.Add(time.Hour)
	f.session(store.Execution{ID: "ex-9", TaskID: "card", ExecutionTaskID: "card"}, "")
	f.exec(`UPDATE agent_sessions SET started_at = ?`, f.now.Format("2006-01-02 15:04:05"))
	f.sweepAll()
	f.wantState("card", WorkReadyToMerge)
	f.exec(`UPDATE agent_sessions SET status = 'dead'`)
	f.sweepAll()
	f.wantState("card", WorkReadyToMerge)
}

// Who may park, and what.
func TestWhoMayPark(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, did, _ := newParkFixture(t)
	for name, tc := range map[string]struct {
		by           WorkCaller
		card, reason string
		want         error
	}{
		"the Reeve":   {WorkCaller{Kind: WorkFromReeve}, "card", "why", ErrParkNotAllowed},
		"an agent":    {WorkCaller{Kind: WorkFromAgent}, "card", "why", ErrParkNotAllowed},
		"no reason":   {operator, "card", " \n ", ErrParkInvalid},
		"no such one": {operator, "nothing", "why", store.ErrNotFound},
	} {
		if _, err := f.engine.Park(ctx, tc.by, tc.card, tc.reason, ""); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	// What cannot be stopped is said, and the item is not parked.
	listed, err := f.engine.Park(ctx, operator, "card", "why", "")
	f.ok(err)
	did.fail = errors.New("tmux is gone")
	if _, err := f.engine.Park(ctx, operator, "card", "why", listed.Confirm); !errors.Is(err, ErrParkFailed) {
		t.Fatalf("a failed park: %v", err)
	}
	if parks, err := f.db.ListWorkParks(ctx, []string{"card"}); err != nil || len(parks) != 0 {
		t.Errorf("parked though it failed: %v, %v", parks, err)
	}
	// What was parked before is kept so, and nothing is stopped where not all
	// of it can be.
	f.ok(f.db.SetWorkPark(ctx, store.WorkParkRow{TaskID: "card", Reason: "first", ParkedAt: f.now.Format(time.RFC3339), Complete: true}))
	if _, err := f.engine.Park(ctx, operator, "card", "second", listed.Confirm); !errors.Is(err, ErrParkFailed) {
		t.Fatalf("a failed park: %v", err)
	}
	if parks, err := f.db.ListWorkParks(ctx, []string{"card"}); err != nil || len(parks) != 1 || parks[0].Reason != "first" || !parks[0].Complete {
		t.Errorf("kept %+v, %v", parks, err)
	}
	did.did, did.fail = nil, nil
	without := WorkActors{}
	maps.Copy(without, f.engine.actorsNow())
	delete(without, WorkActCloseBrief)
	f.engine.SetActors(without)
	if _, err := f.engine.Park(ctx, operator, "card", "why", listed.Confirm); !errors.Is(err, ErrParkFailed) || len(did.did) != 0 {
		t.Errorf("one act cannot be done: %v, did %v", err, did.did)
	}
	// A card away on a worker is parked there, one handed here by its main.
	f.exec(`INSERT INTO handoffs (main_instance_id, handoff_id, main_name, main_task_id, task_id, purpose, kind, repo, branch, agent_kind, state, failure, request_hash, created_at, updated_at)
		VALUES ('m-1', 'h-1', 'desk', 't', 'other', 'make_change', 'new_branch', 'acme/widget', 'b', 'claude-code', 'in_progress', '', 'x', ?, ?)`, f.now.Format(time.RFC3339), f.now.Format(time.RFC3339))
	if _, err := f.engine.Park(ctx, operator, "other", "why", ""); !errors.Is(err, ErrParkNotAllowed) {
		t.Errorf("a card handed here: %v", err)
	}
	away, _ := newAwayFixture(t)
	if _, err := away.engine.Park(ctx, operator, "card", "why", ""); !errors.Is(err, ErrTaskAway) {
		t.Errorf("an away card: %v", err)
	}
}

// What begins a parked item again, besides its agent: a pull request that is
// opened or pushed to, a plan, something asked. A read again begins nothing.
func TestWhatEndsAPark(t *testing.T) {
	t.Parallel()
	later := workNow.Add(time.Minute)
	parked := func(change func(*WorkFacts)) string {
		f := WorkFacts{TaskID: "card", PRs: []WorkPRFact{workPR(PRReady)}, Park: &WorkParkFact{Reason: "why", At: workNow, PRs: []string{"acme/widget#7@" + workHead}}}
		change(&f)
		return Derive(f, later).State
	}
	for name, change := range map[string]func(*WorkFacts){
		"nothing": func(*WorkFacts) {}, "a read": func(f *WorkFacts) { f.PRs[0].ChangedAt = later },
		"a push not read yet": func(f *WorkFacts) { f.PRs[0] = workPR(PRUnread); f.PRs[0].Stale = true },
		"a note": func(f *WorkFacts) {
			f.Asks = []WorkAskFact{{Kind: WorkAskOperatorItem, ID: "o", Source: "done", CreatedAt: later}}
		},
	} {
		if got := parked(change); got != WorkParked {
			t.Errorf("%s: %s, want parked", name, got)
		}
	}
	for name, change := range map[string]func(*WorkFacts){
		"a push": func(f *WorkFacts) { f.PRs[0].Head = "sha-2" },
		"another pull request": func(f *WorkFacts) {
			f.PRs = append(f.PRs, WorkPRFact{Repo: "acme/widget", Number: 9, State: "open", Head: "x"})
		},
		"a plan":     func(f *WorkFacts) { f.Plans = []WorkPlanFact{{ID: "p", Status: "proposed", UpdatedAt: later}} },
		"a question": func(f *WorkFacts) { f.Asks = []WorkAskFact{{Kind: WorkAskApproval, ID: "a", CreatedAt: later}} },
	} {
		if got := parked(change); got == WorkParked {
			t.Errorf("%s: parked still", name)
		}
	}
}

// A park that was cut short is none.
func TestAParkCutShortIsNone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.ok(f.db.SetWorkPark(ctx, store.WorkParkRow{TaskID: "card", Reason: "why", ParkedAt: f.now.Format(time.RFC3339), Decisions: "merge:acme/widget#7"}))
	f.sweepAll()
	f.wantState("card", WorkReadyToMerge)
	for after, want := range map[time.Duration]bool{time.Minute: true, time.Hour: false} {
		at := f.now
		f.now = at.Add(after)
		if parks, err := f.engine.parks(ctx, "card", "merge:acme/widget#7"); err != nil || parks != want {
			t.Errorf("after %s: %v, %v", after, parks, err)
		}
		f.now = at
	}
}
