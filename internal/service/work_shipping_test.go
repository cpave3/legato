package service

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// shippingFixture is an engine, its disagreement log, and the Shipping page
// that reads it.
type shippingFixture struct {
	*disagreeFixture
	caller *ReviewRunCaller
}

func newShippingFixture(t *testing.T) *shippingFixture {
	t.Helper()
	f := &shippingFixture{disagreeFixture: newDisagreeFixture(t)}
	f.caller = NewReviewRunCaller(NewReviewPassService(f.db, ReviewPassOptions{Now: func() time.Time { return f.now }}), ReviewRunOptions{})
	f.caller.SetWork(f.engine)
	f.log.UseShipping(f.caller)
	return f
}

// approve is a clean pass of a loop, confirmed at its layers' heads.
func (f *shippingFixture) approve(loop, head string) {
	f.t.Helper()
	f.exec(`UPDATE review_loops SET phase = 'clean', pass = 1, clean_pass = 1, confirmed_at = '2026-11-30T05:50:00Z' WHERE id = ?`, loop)
	f.exec(`UPDATE review_loop_prs SET clean_head = ? WHERE loop_id = ?`, head, loop)
}

func (f *shippingFixture) shipping() map[string]ShippingLoop {
	f.t.Helper()
	view, err := f.caller.Shipping(context.Background())
	f.ok(err)
	out := map[string]ShippingLoop{}
	for _, loop := range view.Loops {
		out[loop.LoopID] = loop
	}
	return out
}

func (f *shippingFixture) wantNoDisagreement() {
	f.t.Helper()
	f.compare()
	for _, row := range f.all() {
		if row.Surface == WorkSurfaceShipping {
			f.t.Errorf("Shipping says %s of %s, which is %s", row.SurfaceSays, row.TaskID, row.ItemSays)
		}
	}
}

// A loop on a pull request no card tracks asks for the same as one on a
// tracked one, while the loop is open and, once it closed approved, while its
// caller waits for the merge.
func TestALoopOnAnUntrackedPullRequestAsksForTheSameMerge(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	f.task("tracked", "untracked")
	f.track("tracked", "feat", 7)
	loops := map[string]string{}
	for number, card := range map[int]string{7: "tracked", 8: "untracked"} {
		f.run("wr-"+card, card, "")
		f.exec(`UPDATE workflow_runs SET status = 'running' WHERE id = ?`, "wr-"+card)
		loops[card] = f.loop(store.ReviewLoop{RunID: "wr-" + card, HostTask: "own-wr-" + card, LinkedTask: card}, store.ReviewLoopPR{Number: number})
		f.status(number, "open", "sha", f.now)
		f.approve(loops[card], "sha")
	}
	want := func(stage string) {
		t.Helper()
		f.sweepAll()
		page := f.shipping()
		for card, number := range map[string]string{"tracked": "7", "untracked": "8"} {
			loop, item := page[loops[card]], f.wantState(card, WorkReadyToMerge)
			if !loop.Ready || loop.NeedsYou || loop.Untied || loop.Work == nil || loop.Work.State != item.State || loop.Work.Reason != item.Reason || loop.Work.Decision == nil || loop.Work.Decision.ID != "merge:acme/widget#"+number {
				t.Errorf("%s, %s: %+v, work %+v", stage, card, loop, loop.Work)
			}
		}
		f.wantNoDisagreement()
	}
	want("open")
	f.exec(`UPDATE review_loops SET state = 'closed', outcome = 'approved', closed_at = '2026-11-30T05:55:00Z'`)
	if got := f.shipping()[loops["untracked"]].Phase; got != ShippingWaitingForMerge {
		t.Fatalf("phase %q", got)
	}
	want("waiting for the merge")

	// Nothing waits for it any more: it is listed as ended, with no work.
	f.exec(`UPDATE workflow_runs SET status = 'succeeded'`)
	f.sweepAll()
	if ended := f.shipping()[loops["untracked"]]; ended.Phase != ShippingEnded || ended.Work != nil || ended.Ready || ended.NeedsYou || ended.Untied {
		t.Errorf("ended: %+v", ended)
	}
	f.wantNoDisagreement()
}

// Loops of one item all show the item's state, each with its own pull
// requests and the decisions that are its own.
func TestTheLoopsOfOneItemShowItsStateAndTheirOwnThreads(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	f.task("card")
	loop := func(run string, number int) string {
		f.run(run, "card", "")
		f.exec(`UPDATE workflow_runs SET status = 'running' WHERE id = ?`, run)
		f.exec(`UPDATE workflow_steps SET status = 'running' WHERE run_id = ?`, run)
		f.status(number, "open", "sha", f.now)
		return f.loop(store.ReviewLoop{RunID: run, HostTask: "own-" + run, LinkedTask: "card"}, store.ReviewLoopPR{Number: number})
	}
	moving, stuck := loop("wr-1", 7), loop("wr-2", 8)
	f.exec(`UPDATE review_loops SET phase = 'reviewing', pass = 1 WHERE id = ?`, moving)
	f.exec(`UPDATE review_loops SET phase = 'stuck', pass = 3, reason = 'out of passes' WHERE id = ?`, stuck)
	f.sweepAll()
	item := f.wantState("card", WorkNeedsDecision)
	page := f.shipping()
	for id, number := range map[string]int{moving: 7, stuck: 8} {
		got := page[id]
		if !got.NeedsYou || got.Ready || got.Work == nil || got.Work.State != item.State || got.Work.Reason != item.Reason || len(got.Layers) != 1 || got.Layers[0].Number != number {
			t.Errorf("%d: %+v, work %+v", number, got, got.Work)
		}
	}
	if page[moving].Phase != ShippingReviewing || page[stuck].Phase != ShippingStuck {
		t.Errorf("phases %s, %s", page[moving].Phase, page[stuck].Phase)
	}
	f.wantNoDisagreement()

	// Two decisions: one leads on both rows, the other is its own loop's.
	f.exec(`UPDATE review_loops SET phase = 'stuck', pass = 2, reason = 'out of passes' WHERE id = ?`, moving)
	f.sweepAll()
	page = f.shipping()
	lead := page[moving].Work.Decision.ID
	for id, loop := range page {
		own := "stuck_review:" + id
		also := loop.Work.Also
		if loop.Work.Decision.ID != lead || (own == lead) != (len(also) == 0) || own != lead && also[0].ID != own {
			t.Errorf("%s leads %s, also %+v", id, loop.Work.Decision.ID, also)
		}
	}
}

// A loop tied to no work says so and claims nothing, until its card is
// chosen.
func TestALoopTiedToNoWorkClaimsNothing(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	f.task("card")
	f.run("wr-1", "", "")
	f.exec(`UPDATE workflow_runs SET status = 'running'`)
	id := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"}, store.ReviewLoopPR{Number: 7})
	f.status(7, "open", "sha", f.now)
	f.exec(`UPDATE review_loops SET phase = 'stuck', reason = 'out of passes'`)
	f.sweepAll()
	if got := f.shipping()[id]; !got.Untied || got.Task != nil || got.Work != nil || got.NeedsYou || got.Ready || got.Phase != ShippingStuck {
		t.Fatalf("untied: %+v", got)
	}
	f.ok(f.engine.ChooseCard(context.Background(), WorkCaller{Kind: WorkFromOperator}, "card", store.WorkLinkLoop, id))
	f.sweepAll()
	if got := f.shipping()[id]; got.Untied || got.Work == nil || !got.NeedsYou || got.Work.Decision.ID != "stuck_review:"+id {
		t.Fatalf("tied: %+v", got)
	}
	f.wantNoDisagreement()
}

// A process that hears no engine says what is kept, as last known.
func TestShippingOfAnEngineNobodyHearsIsLastKnown(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	id := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card"}, store.ReviewLoopPR{Number: 7})
	f.status(7, "open", "sha", f.now)
	f.approve(id, "sha")
	f.sweepAll()
	if got := f.shipping()[id]; got.Work.LastKnown() {
		t.Fatalf("heard: %+v", got.Work)
	}
	f.now = f.now.Add(3 * time.Minute)
	if got := f.shipping()[id]; !got.Ready || !got.Work.LastKnown() || !got.Work.Decision.LastKnown {
		t.Fatalf("unheard: %+v, work %+v", got, got.Work)
	}
}

// What a refresh read is worked out again before it answers, where this
// process computes; another is told.
func TestWhatARefreshReadIsWorkedOutAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newShippingFixture(t)
	f.engine.opts.Bus = events.New()
	told := f.engine.opts.Bus.Subscribe(events.EventWorkConditionsChanged)
	f.task("card", "beside")
	f.run("wr-1", "card", "")
	id := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card"}, store.ReviewLoopPR{Number: 7}, store.ReviewLoopPR{Number: 8})
	f.track("beside", "feat", 8)
	f.status(7, "open", "sha", f.now, func(s *PRStatus) { s.Draft = true })
	f.status(8, "open", "sha", f.now, func(s *PRStatus) { s.Draft = true })
	f.approve(id, "sha")
	f.sweepAll()
	if f.shipping()[id].Ready {
		t.Fatal("a draft is ready")
	}
	f.now = f.now.Add(time.Second)
	f.status(7, "open", "sha", f.now)
	read := func() {
		t.Helper()
		f.ok(f.engine.WorkOutRead(ctx, []string{"card"}, []string{"acme/widget#7", "acme/widget#8"}))
	}

	read()
	if f.shipping()[id].Ready {
		t.Error("a process that does not compute did")
	}
	if got := drainCards(t, told); len(got) != 2 || got[0] != "beside" || got[1] != "card" {
		t.Errorf("told of %v", got)
	}
	f.engine.ComputeWhile(func() bool { return true })
	read()
	if !f.shipping()[id].Ready {
		t.Error("not worked out again")
	}
	f.wantNoDisagreement()
}

// drainCards are the cards an engine's bus was told of.
func drainCards(t *testing.T, ch <-chan events.Event) []string {
	t.Helper()
	var cards []string
	for len(ch) > 0 {
		cards = append(cards, (<-ch).Payload.(events.CardsPayload).TaskIDs...)
	}
	return cards
}

// Shipping's rows of the items Mission Control's fixture has, as the API
// serves them: the state and the reason of one item are the same on both, and
// its decision. LEGATO_UPDATE_GOLDEN=1 writes the fixture again.
func TestShippingAndMissionControlSayTheSame(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := &shippingFixture{}
	var items map[string]WorkItem
	f.disagreeFixture, items = surfaceFixture(t)
	f.caller = NewReviewRunCaller(NewReviewPassService(f.db, ReviewPassOptions{Now: func() time.Time { return f.now }}), ReviewRunOptions{})
	f.caller.SetWork(f.engine)
	f.log.UseShipping(f.caller)

	loops := []struct {
		id, card, repo string
		number         int
		phase          string
	}{
		{"rl-629", "PROP-629", "autopilot-dev/autopilot", 2203, "stuck"}, {"rl-731", "LEG-731", "cpave3/legato", 511, "clean"},
		{"rl-11041", "AG-11041", "autopilot-dev/autopilot", 2170, "clean"}, {"rl-608", "PROP-608", "autopilot-dev/autopilot", 2144, "reviewing"},
		{"rl-5", "ST-5", "cpave3/staccato", 21, "waiting_for_author"}, {"rl-untied", "", "cpave3/legato", 505, "reviewing"},
	}
	var ids []string
	var computed []WorkComputed
	for _, l := range loops {
		run := "wr-of-" + l.id
		f.run(run, l.card, "")
		f.exec(`UPDATE tasks SET title = ? WHERE id = ?`, items[l.card].Title, l.card)
		ids = append(ids, f.loop(store.ReviewLoop{ID: l.id, RunID: run, HostTask: "own-" + run, LinkedTask: l.card, Repo: l.repo, MaxPasses: 5, Reviewer: "codex"}, store.ReviewLoopPR{Number: l.number}))
		f.exec(`UPDATE review_loops SET phase = ?, pass = 2 WHERE id = ?`, l.phase, l.id)
		f.status(l.number, "open", "sha", workNow.Add(-40*time.Second), func(s *PRStatus) {
			s.Repo = l.repo
			switch l.phase {
			case "clean":
			case "waiting_for_author":
				s.Checks = []PRCheck{{Name: "test", State: CheckFailing}}
			default:
				s.Checks = []PRCheck{{Name: "E2E", State: CheckPending}}
			}
			if l.number == 2170 {
				s.MergeState, s.ReviewDecision, s.RequiredApprovals = "BLOCKED", "REVIEW_REQUIRED", 1
			}
		})
		if l.phase == "clean" {
			f.approve(l.id, "sha")
		}
		if l.card != "" {
			computed = append(computed, WorkComputed{Item: items[l.card], Facts: &WorkFacts{TaskID: l.card, Loops: []WorkLoopFact{{ID: l.id, Owner: l.card, Open: true}}}})
		}
	}
	// The rows are in this order, and the store's own clock may pass a second.
	f.exec(`UPDATE review_loops SET created_at = '2026-11-30T05:00:00Z'`)
	rows, err := f.caller.ShippingOf(ctx, ids)
	f.ok(err)
	mission := map[string]WorkItem{}
	for _, item := range f.list().Items {
		mission[item.TaskID] = item
	}
	for i := range rows {
		rows[i].UpdatedAt = "2026-11-30T05:20:00Z" // the store's own clock
		row := &rows[i]
		if row.Untied {
			continue
		}
		item := mission[row.Task.ID]
		if row.Work == nil || row.Work.State != item.State || row.Work.Reason != item.Reason || row.NeedsYou != (item.Lane == WorkLaneNeedsYou && item.State != WorkReadyToMerge) || row.Ready != (item.State == WorkReadyToMerge) {
			t.Errorf("%s shows %+v, Mission Control %s: %s", row.Task.ID, row.Work, item.State, item.Reason)
			continue
		}
		if (row.Work.Decision == nil) != (item.Decision == nil) || item.Decision != nil && (row.Work.Decision.ID != item.Decision.ID || row.Work.Decision.Verb != item.Decision.Verb || row.Work.Decision.On != item.Decision.On || len(row.Work.Decision.Choices) != len(item.Decision.Choices)) {
			t.Errorf("%s decides %+v, Mission Control %+v", row.Task.ID, row.Work.Decision, item.Decision)
		}
	}
	webFixture(t, "shipping", ShippingView{Loops: rows})

	f.log.Compare(ctx, computed)
	f.log.compareNow(ctx)
	for _, row := range f.all() {
		if row.Surface == WorkSurfaceShipping {
			t.Errorf("Shipping says %s of %s, which is %s", row.SurfaceSays, row.TaskID, row.ItemSays)
		}
	}
}

// A loop waiting at its brief gate (LEG-787) shows the brief, and names the
// step its run waits at. A report to the Reeve opens no wait (LEG-1026), so
// it never stands beside the brief; a question the Reeve has not answered
// leads, as every question does, with the brief beside it.
func TestALoopAtItsBriefGateShowsTheBriefAndItsStep(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'running', current_step_id = 'work'`)
	f.stepStatus("wr-1", "work", ReviewWaitStepType, "waiting", `{"mode":"brief"}`)
	f.exec(`INSERT INTO workflow_step_attempts (id, run_id, path, step_id, attempt_number, executor_type, task_id, status, started_at)
		VALUES ('wa-gate', 'wr-1', 'work', 'work', 1, ?, 'own-wr-1', 'waiting', '2026-11-30 05:45:00')`, ReviewWaitStepType)
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card", Brief: true, HumanGate: HumanGateReady}, store.ReviewLoopPR{Number: 7, AuthorTask: "card"})
	f.status(7, "open", "sha", f.now)
	f.approve(loop, "sha")
	f.exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state, ended_at) VALUES ('rb-1', ?, 'card', 1, 'ready', '2026-11-30T05:40:00Z')`, loop)
	f.exec(`INSERT INTO review_brief_items (brief_id, id, seq, key, kind, severity) VALUES ('rb-1', 'i-1', 1, 'k', 'decision', 'high')`)
	// The author asked the Reeve an hour ago; the Reeve never answered.
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, "")
	f.exec(`INSERT INTO reeve_waits (execution_id, task_id, since, told_at) VALUES ('ex-1', 'card', '2026-11-30T05:00:00Z', '2026-11-30T05:00:00Z')`)
	f.sweepAll()
	got := f.shipping()[loop]
	if got.Work == nil || got.Work.Decision == nil || got.Work.Decision.Kind != WorkDecideQuestion || !got.NeedsYou ||
		!slices.ContainsFunc(got.Work.Also, func(d CardDecision) bool { return d.Kind == WorkDecideBrief }) {
		t.Fatalf("an unanswered question beside the brief: work %+v", got.Work)
	}
	// Answered, the brief leads.
	f.exec(`UPDATE reeve_waits SET cleared_at = '2026-11-30T05:59:00Z', clear_reason = 'reeve_answered'`)
	f.sweepAll()
	got = f.shipping()[loop]
	if got.Work == nil || got.Work.Decision == nil || got.Work.Decision.Kind != WorkDecideBrief || !got.NeedsYou {
		t.Fatalf("work %+v", got.Work)
	}
	if got.Step != "work" || got.RunID != "wr-1" {
		t.Errorf("step %q of %q, want the run's waiting step", got.Step, got.RunID)
	}
	f.wantNoDisagreement()
}

// A loop that ends because none of its pull requests is open ends as they
// did (LEG-787: merged loops said "Closed, not merged"), and an ended
// loop's row says what became of each: merged, closed, or a mix.
func TestALoopEndsAsItsPullRequestsDid(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		states  map[int]string
		outcome string
		summary string
	}{
		"merged":  {map[int]string{7: "merged"}, ReviewOutcomeMerged, "Merged"},
		"a stack": {map[int]string{7: "merged", 8: "merged"}, ReviewOutcomeMerged, "Merged"},
		"closed":  {map[int]string{7: "closed"}, ReviewOutcomeClosed, "Closed, not merged"},
		"a mix":   {map[int]string{7: "merged", 8: "closed"}, ReviewOutcomeClosed, "#7 merged · #8 closed, not merged"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newShippingFixture(t)
			f.task("card")
			f.run("wr-1", "card", "")
			var layers []store.ReviewLoopPR
			for _, number := range []int{7, 8} {
				if state, ok := tc.states[number]; ok {
					layers = append(layers, store.ReviewLoopPR{Number: number})
					f.status(number, state, "sha", f.now)
				}
			}
			loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card"}, layers...)
			f.exec(`UPDATE review_loops SET phase = 'skipped' WHERE id = ?`, loop)
			f.caller.Stage(context.Background(), ReviewLoop{TaskID: "own-wr-1"}, ReviewStageNone)
			got := f.shipping()[loop]
			if got.Open || got.Outcome != tc.outcome || got.Summary != tc.summary {
				t.Errorf("open %v, outcome %q, summary %q; want %q, %q", got.Open, got.Outcome, got.Summary, tc.outcome, tc.summary)
			}
		})
	}
}

// Each review-loop run keeps a loop of its own, so a run again on a card's
// pull requests (LEG-787: a parent's second call, a run by hand, a pull
// request replaced) is a second loop. The card's newest loop is its row; an
// ended loop it replaced is listed under it, not as a row of its own.
// Another card's loop on the same pull requests is its own row.
func TestALoopRunAgainOnACardReplacesItsEndedLoop(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	f.task("card", "other")
	open := func(run, card, created string, numbers ...int) string {
		f.run(run, card, "")
		var layers []store.ReviewLoopPR
		for _, n := range numbers {
			layers = append(layers, store.ReviewLoopPR{Number: n})
		}
		id := f.loop(store.ReviewLoop{RunID: run, HostTask: "own-" + run, LinkedTask: card}, layers...)
		f.exec(`UPDATE review_loops SET created_at = ? WHERE id = ?`, created, id)
		return id
	}
	end := func(id, outcome, closed string) {
		_, _, err := f.db.CloseReviewLoop(context.Background(), id, outcome, "")
		f.ok(err)
		f.exec(`UPDATE review_loops SET closed_at = ? WHERE id = ?`, closed, id)
	}
	for _, n := range []int{7, 8, 9} {
		f.status(n, "merged", "sha", f.now)
	}
	first := open("wr-1", "card", "2026-11-30T01:00:00Z", 7, 8)
	end(first, ReviewOutcomeApproved, "2026-11-30T02:00:00Z")
	second := open("wr-2", "card", "2026-11-30T02:01:00Z", 7, 8)
	end(second, ReviewOutcomeMerged, "2026-11-30T04:00:00Z")
	other := open("wr-3", "other", "2026-11-30T02:30:00Z", 8, 9)
	end(other, ReviewOutcomeMerged, "2026-11-30T03:00:00Z")
	f.exec(`UPDATE workflow_runs SET status = 'succeeded'`)

	view, err := f.caller.Shipping(context.Background())
	f.ok(err)
	var ids []string
	for _, loop := range view.Loops {
		ids = append(ids, loop.LoopID)
	}
	if len(ids) != 2 || ids[0] != second || ids[1] != other {
		t.Fatalf("rows %v, want %s then %s", ids, second, other)
	}
	row := view.Loops[0]
	if len(row.Replaced) != 1 || row.Replaced[0].LoopID != first || row.Replaced[0].Outcome != ReviewOutcomeApproved || row.Replaced[0].Summary != "Approved" || row.Replaced[0].Link == "" {
		t.Errorf("replaced %+v", row.Replaced)
	}
	if len(view.Loops[1].Replaced) != 0 {
		t.Errorf("another card's loop replaced %+v", view.Loops[1].Replaced)
	}

	// The card runs it again while the last one is ended: the open one is
	// the row, with both ended ones under it.
	third := open("wr-4", "card", "2026-11-30T05:00:00Z", 7, 8)
	f.exec(`UPDATE workflow_runs SET status = 'running' WHERE id = 'wr-4'`)
	f.status(7, "open", "sha", f.now)
	page := f.shipping()
	if _, listed := page[second]; listed || len(page[third].Replaced) != 2 {
		t.Errorf("open again: %v, replaced %+v", listed, page[third].Replaced)
	}
}
