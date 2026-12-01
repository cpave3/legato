package service

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// surfaceFacts are cards in the states the 30 November ones are not, each by
// the plainest facts of it, with the old surfaces' own cases among them: a
// stuck steward of a loop on its host task, an agent that asks in a run, an
// agent idle before its step is done.
func surfaceFacts() map[string]WorkFacts {
	card := func(id, title string) WorkFacts {
		return WorkFacts{TaskID: id, ReadAt: workNow, Card: WorkCardFact{Key: id, Title: title, Column: "Doing"}}
	}
	with := func(f WorkFacts, change func(*WorkFacts)) WorkFacts {
		change(&f)
		return f
	}
	inRun := func(id string, agent WorkAgentFact, steps ...WorkStepFact) (WorkRunFact, WorkAgentFact) {
		run := workRun(steps...)
		run.ID, run.ReadAt = id, workNow
		agent.RunID, agent.ReadAt = id, workNow
		return run, agent
	}
	at := workNow.Add(-12 * time.Minute)
	return map[string]WorkFacts{
		"building": with(card("building", "Retry the sync"), func(f *WorkFacts) {
			agent := workAgent("working")
			agent.ExecutionID, agent.LastToolAt, agent.ReadAt = "ex-building", workNow, workNow
			f.Agents = []WorkAgentFact{agent}
		}),
		"reviewed": with(card("reviewed", "Cache the repositories"), func(f *WorkFacts) {
			loop := workLoop(ReviewPhaseReviewing)
			loop.Owner, loop.RunID = "reviewed", "wr-reviewed"
			f.Loops = []WorkLoopFact{loop}
		}),
		"landing": with(card("landing", "Name the clone's branch"), func(f *WorkFacts) {
			loop := workLoop(ReviewPhaseClean, approvedAt(workHead), stewarded)
			loop.Owner = "landing"
			f.Loops, f.PRs = []WorkLoopFact{loop}, []WorkPRFact{workPR(PRRunning)}
		}),
		"steward": with(card("steward", "Split the settings page"), func(f *WorkFacts) {
			loop := workLoop(ReviewPhaseStuck, approvedAt(workHead), stewarded)
			loop.ID, loop.Owner, loop.RunID, loop.Reason = "rl-steward", "steward", "wr-steward", "the steward ran out of re-entries"
			loop.ApprovalStands = true
			loop.Passes = []WorkPassFact{{Pass: 2, EndedAt: at}}
			run, _ := inRun("wr-steward", WorkAgentFact{}, WorkStepFact{Path: "wait", Title: "Wait for the merge", Type: "github.pr.review.wait", Status: "waiting", OnLoop: true})
			f.Loops, f.Runs, f.PRs = []WorkLoopFact{loop}, []WorkRunFact{run}, []WorkPRFact{workPR(PRRunning)}
		}),
		"asks": with(card("asks", "Rotate the key"), func(f *WorkFacts) {
			agent := workAgent("working")
			agent.ExecutionID = "ex-asks"
			run, agent := inRun("wr-asks", agent, WorkStepFact{Path: "build", Title: "Build it", Type: "agent.run", Status: "waiting_agent",
				Agent: &WorkStepAgentFact{TaskID: "asks", ExecutionID: "ex-asks", State: WorkAgentRunning, Activity: "working"}})
			f.Agents, f.Runs = []WorkAgentFact{agent}, []WorkRunFact{run}
			f.Asks = []WorkAskFact{{ID: "oi-asks", Kind: WorkAskOperatorItem, Source: "question", Title: "Which key?", ExecutionID: "ex-asks", CreatedAt: at, ReadAt: workNow}}
		}),
		"gate": with(card("gate", "Ship the importer"), func(f *WorkFacts) {
			run, _ := inRun("wr-gate", WorkAgentFact{}, WorkStepFact{Path: "choose", Title: "Ship it?", Type: "gate", Status: "waiting", StartedAt: at})
			f.Runs = []WorkRunFact{run}
		}),
		"idle": with(card("idle", "Tidy the docs"), func(f *WorkFacts) {
			agent := workAgent("idle")
			agent.ExecutionID, agent.ActivityAt = "ex-idle", at
			run, agent := inRun("wr-idle", agent, WorkStepFact{Path: "build", Title: "Write them", Type: "agent.run", Status: "waiting_agent", Attempt: "at-1",
				Agent: &WorkStepAgentFact{TaskID: "idle", ExecutionID: "ex-idle", State: WorkAgentRunning, Activity: "idle", Since: at}})
			f.Agents, f.Runs = []WorkAgentFact{agent}, []WorkRunFact{run}
		}),
		"away": with(card("away", "Pair by phrase"), func(f *WorkFacts) {
			f.Away = &WorkAwayFact{HandoffID: "hf-1", Worker: "vm-1", WorkerID: "inst-vm1", State: "in_progress", View: AwayViewWorking, ReadAt: workNow,
				Work: &WorkerWork{AsOf: workNow, WorkState: WorkState{State: WorkNeedsDecision, Lane: WorkLaneNeedsYou, Reason: "The agent asks: which port?", Rule: WorkRuleQuestion,
					Decision: &WorkDecision{ID: "question:ap-9", Kind: WorkDecideQuestion, Verb: "Answer", Target: "/agents?approval=ap-9", Reason: "The agent asks: which port?", Since: at, ClearedWhen: workClearedAnswered}}}}
		}),
		"done":   with(card("done", "Trim the log"), func(f *WorkFacts) { f.PRs = []WorkPRFact{workPR(PRMerged)} }),
		"parked": card("parked", "Someday"),
	}
}

// surfaces are what every surface beside Mission Control reads of them.
type surfaces struct {
	Cards  map[string]*CardWork `json:"cards"`
	Agents map[string]*CardWork `json:"agents"`
	Runs   map[string]*RunWork  `json:"runs"`
	Lanes  map[string]int       `json:"lanes"`
	Needs  WorkNeedsYouCount    `json:"needs_you"`
	Asking int                  `json:"workflow_attention"`
}

// surfaceFixture is an engine that keeps the fixture items, with the links of
// their runs and agents.
func surfaceFixture(t *testing.T) (*disagreeFixture, map[string]WorkItem) {
	t.Helper()
	f := newDisagreeFixture(t)
	f.now = workNow
	items := map[string]WorkItem{}
	for _, item := range itemsOf30November(t, nil) {
		items[item.TaskID] = item
	}
	for id, facts := range surfaceFacts() {
		items[id] = WorkItem{TaskID: id, Key: id, Title: facts.Card.Title, Column: facts.Card.Column, WorkState: Derive(facts, workNow), Behind: []string{}}
	}
	var write store.WorkItemsWrite
	for id, item := range items {
		f.task(id)
		item.AsOf = workNow
		write.Changed = append(write.Changed, rowOfWork(item))
	}
	_, err := f.db.ApplyWorkItems(context.Background(), write)
	f.ok(err)
	var links []store.WorkLink
	for _, of := range []struct{ kind, thread, task string }{
		{store.WorkLinkRun, "wr-629-loop", "PROP-629"}, {store.WorkLinkRun, "wr-steward", "steward"}, {store.WorkLinkRun, "wr-asks", "asks"}, {store.WorkLinkRun, "wr-gate", "gate"},
		{store.WorkLinkRun, "wr-idle", "idle"}, {store.WorkLinkAgent, "ex-building", "building"}, {store.WorkLinkAgent, "ex-asks", "asks"}, {store.WorkLinkAgent, "ex-idle", "idle"},
	} {
		links = append(links, store.WorkLink{Kind: of.kind, ThreadID: of.thread, TaskID: of.task, Via: "test"})
	}
	f.ok(f.db.ApplyWorkLinks(context.Background(), links, nil, workNow))
	f.exec(`INSERT INTO workers (instance_id, address, name, main_name, token_secret, paired_at) VALUES ('inst-vm1', 'https://vm-1', 'vm-1', 'desk', 's', '2026-11-30T05:00:00Z')`)
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, created_at, updated_at)
		VALUES ('hf-1', 'away', 'inst-vm1', 'away', 'make-change', 'new-branch', 'acme/widget', 'legato/away', 'Doing', '2026-11-30T05:00:00Z', '2026-11-30T05:00:00Z')`)
	f.engine.times.take(events.WorkItemsChangedPayload{AsOf: workNow, Sweep: true})
	return f, items
}

func readSurfaces(t *testing.T, e *WorkEngine, items map[string]WorkItem) surfaces {
	t.Helper()
	ctx := context.Background()
	var ids []string
	for id := range items {
		ids = append(ids, id)
	}
	var out surfaces
	var err error
	if out.Cards, err = e.CardWork(ctx, ids); err != nil {
		t.Fatal(err)
	}
	if out.Agents, err = e.AgentWork(ctx, []string{"ex-building", "ex-asks", "ex-idle", "ex-unknown", ""}); err != nil {
		t.Fatal(err)
	}
	if out.Runs, err = e.RunWork(ctx, []string{"wr-629-loop", "wr-steward", "wr-asks", "wr-gate", "wr-idle", "wr-unknown"}); err != nil {
		t.Fatal(err)
	}
	counts, err := e.WorkCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out.Lanes, out.Needs, out.Asking = counts.Lanes, counts.NeedsYou, counts.Runs
	return out
}

// One set of items through every read: the same state and reason on the
// cards, the agents, the runs and the counts, and the fixture the surfaces'
// own tests draw is what is served. LEGATO_UPDATE_GOLDEN=1 writes it again.
func TestEverySurfaceReadsTheSameState(t *testing.T) {
	t.Parallel()
	f, items := surfaceFixture(t)
	got := readSurfaces(t, f.engine, items)
	lanes := laneCounts(nil)
	for id, item := range items {
		if item.Lane != "" {
			lanes[item.Lane]++
		}
		card := got.Cards[id]
		if item.State == WorkParked {
			if card != nil {
				t.Errorf("a parked card shows %+v", card)
			}
			continue
		}
		if card == nil || card.State != item.State || card.Lane != item.Lane || card.Reason != item.Reason || !card.AsOf.Equal(workNow) {
			t.Fatalf("%s shows %+v, want %s: %s", id, card, item.State, item.Reason)
		}
		if (card.Decision == nil) != (item.Decision == nil) || card.Decision != nil && (card.Decision.Verb != item.Decision.Verb || card.Decision.Target != item.Decision.Target) {
			t.Errorf("%s's decision is %+v, want %+v", id, card.Decision, item.Decision)
		}
	}
	for lane, n := range lanes {
		if got.Lanes[lane] != n {
			t.Errorf("%s counts %d, want %d", lane, got.Lanes[lane], n)
		}
	}
	if len(got.Agents) != 3 || got.Agents["ex-asks"].Reason != got.Cards["asks"].Reason {
		t.Errorf("agents %+v", got.Agents)
	}
	for run, want := range map[string]string{"wr-629-loop": "stuck_review:rl-629", "wr-steward": "stuck_review:rl-steward", "wr-asks": "question:oi-asks", "wr-gate": "gate:wr-gate:choose"} {
		if shown := got.Runs[run]; shown == nil || len(shown.Decisions) != 1 || shown.Decisions[0].ID != want || shown.Decisions[0].Run.ID != run {
			t.Errorf("%s shows %+v, want %s", run, shown, want)
		}
	}
	if steps := []string{got.Runs["wr-steward"].Decisions[0].Run.Step, got.Runs["wr-asks"].Decisions[0].Run.Step, got.Runs["wr-gate"].Decisions[0].Run.Step}; !slices.Equal(steps, []string{"wait", "build", "choose"}) {
		t.Errorf("steps %v", steps)
	}
	// An agent idle before its step is done is a stall, of nobody's yet: the
	// run and the card say the same, and neither says needs you.
	if idle := got.Runs["wr-idle"]; idle == nil || len(idle.Decisions) != 0 || idle.Item.Lane != WorkLaneStalled || got.Runs["wr-unknown"] != nil {
		t.Errorf("the idle run shows %+v", idle)
	}
	if worker := got.Cards["away"].Worker; worker == nil || worker.InstanceID != "inst-vm1" || got.Cards["away"].Lane != WorkLaneNeedsYou {
		t.Errorf("the away card shows %+v", got.Cards["away"])
	}

	raw, err := json.MarshalIndent(got, "", "  ")
	f.ok(err)
	path := "../../web/src/lib/__tests__/fixtures/work-surfaces.json"
	if os.Getenv("LEGATO_UPDATE_GOLDEN") != "" {
		f.ok(os.WriteFile(path, append(raw, '\n'), 0o644))
	}
	if want, err := os.ReadFile(path); err != nil || !bytes.Equal(bytes.TrimSpace(want), raw) {
		t.Errorf("%s is not what is served (%v): run with LEGATO_UPDATE_GOLDEN=1", path, err)
	}
}

// The cards and the run pages are held against the items, and differ in
// nothing.
func TestTheCardAndRunSurfacesDisagreeInNothing(t *testing.T) {
	t.Parallel()
	f, items := surfaceFixture(t)
	facts := surfaceFacts()
	f.log.UseShipping(fakeShipping{})
	var computed []WorkComputed
	for id, item := range items {
		of := facts[id]
		computed = append(computed, WorkComputed{Item: item, Facts: &of})
	}
	f.log.Compare(context.Background(), computed)
	f.log.compareNow(context.Background())
	for _, row := range f.all() {
		if row.Surface == WorkSurfaceCard || row.Surface == WorkSurfaceRun {
			t.Errorf("%s says %s of %s, which is %s", row.Surface, row.SurfaceSays, row.TaskID, row.ItemSays)
		}
	}
}

// A decision of a merge is the run's that waits for that merge, and no
// other's; a brief's and a plan's are found the same way.
func TestWhichRunADecisionIsOf(t *testing.T) {
	t.Parallel()
	waits := workRun(WorkStepFact{Path: "land", Type: PRWaitStepType, Status: "waiting", PR: "Acme/Widget#7"})
	other := workRun(WorkStepFact{Path: "land", Type: PRWaitStepType, Status: "waiting", PR: "acme/widget#8"})
	other.ID = "wr-2"
	state := Derive(WorkFacts{TaskID: "card", Runs: []WorkRunFact{other, waits}, PRs: []WorkPRFact{workPR(PRReady)}}, workNow)
	if state.Decision == nil || state.Decision.Run == nil || *state.Decision.Run != (WorkDecisionRun{ID: "wr-1", Step: "land"}) {
		t.Fatalf("the merge is of %+v", state.Decision)
	}
	loop := workLoop(ReviewPhaseClean, approvedAt(workHead))
	loop.RunID = "wr-1"
	state = Derive(WorkFacts{TaskID: "card", Runs: []WorkRunFact{workRun(WorkStepFact{Path: "review", Type: "github.pr.review.wait", Status: "waiting", OnLoop: true})},
		Loops: []WorkLoopFact{loop}, Briefs: []WorkBriefFact{{ID: "rb-1", LoopID: "rl-1", State: BriefReady, Pending: 1, HoldsGate: true}}}, workNow)
	if state.Decision == nil || state.Decision.Run == nil || *state.Decision.Run != (WorkDecisionRun{ID: "wr-1", Step: "review"}) {
		t.Fatalf("the brief is of %+v", state.Decision)
	}
	builds := workRun(WorkStepFact{Path: "build", Type: "agent.run", Status: "waiting_agent", Agent: &WorkStepAgentFact{TaskID: "own-wr-1", ExecutionID: "ex-author", State: WorkAgentRunning, Activity: "idle"}})
	plan := WorkPlanFact{ID: "pl-1", ExecutionID: "ex-author", Title: "Do it", Status: "proposed", Revision: 2}
	facts := WorkFacts{TaskID: "card", Runs: []WorkRunFact{builds}, Plans: []WorkPlanFact{plan}}
	state = Derive(facts, workNow)
	if state.Decision == nil || state.Decision.Kind != WorkDecidePlan || state.Decision.Run == nil || *state.Decision.Run != (WorkDecisionRun{ID: "wr-1", Step: "build"}) {
		t.Fatalf("the plan is of %+v", state.Decision)
	}
	facts.Plans[0].ExecutionID = "ex-another"
	if state = Derive(facts, workNow); state.Decision == nil || state.Decision.Run != nil {
		t.Fatalf("a plan of an agent of no run: %+v", state.Decision)
	}
	state = Derive(WorkFacts{TaskID: "card", Agents: []WorkAgentFact{workAgent("waiting")}}, workNow)
	if state.Decision == nil || state.Decision.Run != nil {
		t.Fatalf("an agent of no run: %+v", state.Decision)
	}
	kept, ran := workAgent("waiting"), workRun()
	kept.RunID = ran.ID
	state = Derive(WorkFacts{TaskID: "card", Agents: []WorkAgentFact{kept}, Runs: []WorkRunFact{ran}}, workNow)
	if state.Decision == nil || state.Decision.Run == nil || state.Decision.Run.ID != ran.ID {
		t.Fatalf("an agent of a live run: %+v", state.Decision)
	}
	ran.Live, ran.Status = false, "succeeded"
	state = Derive(WorkFacts{TaskID: "card", Agents: []WorkAgentFact{kept}, Runs: []WorkRunFact{ran}}, workNow)
	if state.Decision == nil || state.Decision.Run != nil {
		t.Fatalf("an agent kept after its run: %+v", state.Decision)
	}
	paused := workRun(WorkStepFact{Path: "ready", Title: "Mark it ready", Type: "agent.run", Status: "paused", Error: "it failed", StartedAt: workNow.Add(-time.Hour)})
	if got := (&WorkFacts{Runs: []WorkRunFact{paused}}).runOfStall(&workStalling{thread: "wr-1:ready"}); got == nil || got.Step != "ready" {
		t.Fatalf("the stall is of %+v", got)
	}
}

// Nothing is asked of the store for nothing.
func TestNoWorkIsReadForNoCards(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	for _, read := range []func() (int, error){
		func() (int, error) { w, err := f.engine.CardWork(context.Background(), nil); return len(w), err },
		func() (int, error) {
			w, err := f.engine.AgentWork(context.Background(), []string{""})
			return len(w), err
		},
		func() (int, error) { w, err := f.engine.RunWork(context.Background(), nil); return len(w), err },
	} {
		if n, err := read(); n != 0 || err != nil {
			t.Errorf("read %d, %v", n, err)
		}
	}
}
