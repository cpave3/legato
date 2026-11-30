package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// linked is what an event of some cards leads to.
func (f *engineFixture) linked(cards ...string) {
	f.t.Helper()
	f.ok(f.engine.Recompute(context.Background(), cards, "test"))
}

// ticket makes a card a provider's, with what its ticket says, and tickets
// read now.
func (f *engineFixture) ticket(card, provider string, meta remoteMeta) {
	f.t.Helper()
	f.exec(`UPDATE tasks SET provider = ?, remote_id = ?, remote_meta = ? WHERE id = ?`, provider, card, *encodeRemoteMeta(meta), card)
	f.synced(provider)
}

func (f *engineFixture) synced(provider string) {
	f.t.Helper()
	f.ok(f.db.SetInstanceValue(context.Background(), ticketReadKey(provider), f.now.Format(time.RFC3339)))
}

// idle gives a card an agent with nothing to do.
func (f *engineFixture) idle(cards ...string) {
	f.t.Helper()
	for _, card := range cards {
		f.session(store.Execution{ID: "ex-" + card, TaskID: card, ExecutionTaskID: card}, "")
	}
}

// opened is an open pull request of a card, on a branch, into a base.
func (f *engineFixture) opened(card string, number int, branch, base string, change ...func(*PRStatus)) {
	f.t.Helper()
	f.track(card, branch, number)
	f.status(number, "open", fmt.Sprintf("sha-%d", number), f.now, append([]func(*PRStatus){func(s *PRStatus) { s.HeadBranch, s.BaseBranch = branch, base }}, change...)...)
}

// waits are what a card waits for, in short: predicate target answer source.
func (f *engineFixture) waits(card string) []string {
	f.t.Helper()
	item, err := f.engine.Get(context.Background(), card)
	f.ok(err)
	out := []string{}
	for _, c := range item.Conditions {
		out = append(out, strings.Join([]string{c.Predicate, c.Target, c.Answer, c.Source}, " "))
	}
	return out
}

func (f *engineFixture) wantWaits(card string, want ...string) {
	f.t.Helper()
	if got := f.waits(card); !slices.Equal(got, append([]string{}, want...)) {
		f.t.Errorf("%s waits for %v, want %v", card, got, want)
	}
}

// declared puts a condition on a card.
func (f *engineFixture) declared(card, predicate, target string) int64 {
	f.t.Helper()
	row, _, err := f.db.DeclareWorkCondition(context.Background(), store.WorkConditionRow{TaskID: card, Predicate: predicate, Target: target, Source: WorkFromAgent, DeclaredBy: card, Reason: "why", CreatedAt: f.now.Format(time.RFC3339)}, maxDeclaredConditions, nil)
	f.ok(err)
	return row.ID
}

// The open blockers of a ticket block its card, of either provider. One that
// is a card too stops when that card's own ticket closes, though nothing of
// the blocked card changed.
func TestATicketsBlockersBlockItsCard(t *testing.T) {
	t.Parallel()
	for provider, closed := range map[string]remoteMeta{
		BurnliteIntegration: {RemoteStatus: burnliteNotPlanned},
		"jira":              {RemoteStatus: "Shipped", StatusCategory: "done"},
	} {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			f := newEngineFixture(t)
			f.task("P-1", "P-2", "P-3")
			f.ticket("P-1", provider, remoteMeta{BlockedBy: "P-2,OTHER-9"})
			f.ticket("P-2", provider, remoteMeta{StatusCategory: "new"})
			f.ticket("P-3", provider, remoteMeta{BlockedBy: "p-2"})
			f.idle("P-1")
			f.sweepAll()
			item := f.wantState("P-1", WorkBlocked)
			f.wantWaits("P-1", "closed P-2 unmet ticket", "closed OTHER-9 unmet ticket")
			if of := item.Conditions[0].Of; of == nil || of.TaskID != "P-2" || of.Key != "P-2" || item.Conditions[1].Of != nil {
				t.Errorf("of %+v and %+v", of, item.Conditions[1].Of)
			}
			if item.Reason != "Waits for P-2 to close, and 1 more" {
				t.Errorf("because %q", item.Reason)
			}
			f.wantState("P-3", WorkParked)
			f.wantWaits("P-3", "closed P-2 unmet ticket")

			f.exec(`UPDATE tasks SET remote_meta = ? WHERE id = 'P-2'`, *encodeRemoteMeta(closed))
			f.linked("P-2")
			f.wantWaits("P-1", "closed OTHER-9 unmet ticket")
			f.wantWaits("P-3")
		})
	}
}

// A card of Legato's own is closed when it is in Done.
func TestACardOfLegatosOwnClosesInDone(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card", "first")
	f.idle("card")
	f.declared("card", WorkPredicateClosed, "first")
	f.sweepAll()
	f.wantState("card", WorkBlocked)
	f.exec(`UPDATE tasks SET status = 'Done' WHERE id = 'first'`)
	f.linked("first")
	f.wantState("card", WorkBuilding)
	f.wantWaits("card")
}

// Tickets past their budget neither clear a block nor add one, whatever the
// rows say; back in budget, what they say counts again. No sweep meanwhile
// writes again.
func TestASourcePastItsBudgetNeitherClearsNorAddsABlock(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("P-1", "P-2", "P-3")
	f.ticket("P-1", BurnliteIntegration, remoteMeta{BlockedBy: "P-9"})
	f.ticket("P-2", BurnliteIntegration, remoteMeta{})
	f.idle("P-1", "P-2")
	f.opened("P-3", 3, "feat-3", "main")
	f.sweepAll()
	f.wantState("P-1", WorkBlocked)

	f.now = f.now.Add(WorkSourceBudgets[WorkSourceTickets] + time.Second)
	f.exec(`UPDATE tasks SET remote_meta = ? WHERE id = 'P-2'`, *encodeRemoteMeta(remoteMeta{BlockedBy: "P-9"}))
	f.declared("P-2", WorkPredicateMerged, "acme/widget#3")
	f.sweepAll()
	if item := f.wantState("P-1", WorkBlocked); !item.Conditions[0].LastKnown || item.Conditions[0].Answer != WorkUnmet {
		t.Errorf("waits for %+v, want it unmet as last known", item.Conditions)
	}
	f.wantState("P-2", WorkBuilding)
	f.wantWaits("P-2", "closed P-9 unknown ticket", "merged acme/widget#3 unknown agent")
	revision := f.list().Revision
	f.now = f.now.Add(time.Minute)
	f.sweepAll()
	if got := f.list().Revision; got != revision {
		t.Errorf("written again at %d, was %d", got, revision)
	}

	// The engine restarts: what was last known is in the rows.
	f.engine = NewWorkEngine(f.db, f.engine.opts)
	f.links.After = f.engine.Linked
	f.sweepAll()
	f.wantState("P-1", WorkBlocked)

	f.synced(BurnliteIntegration)
	f.status(3, "open", "sha-3", f.now)
	f.sweepAll()
	f.wantState("P-2", WorkBlocked)
	f.exec(`UPDATE tasks SET remote_meta = ? WHERE id = 'P-1'`, *encodeRemoteMeta(remoteMeta{}))
	f.sweepAll()
	f.wantState("P-1", WorkBuilding)
}

// A pull request stacked on another card's waits for that to merge: in
// review meanwhile, blocked once it is approved, and on its way again when
// the base merges, by the event of the base alone.
func TestAStackBlocksLandingAlone(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("base", "upper")
	f.opened("base", 1, "feat-1", "main")
	f.opened("upper", 2, "feat-2", "feat-1")
	f.opened("upper", 3, "feat-3", "feat-2")
	f.run("wr-1", "upper", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "upper"},
		store.ReviewLoopPR{Number: 2, AuthorTask: "upper"}, store.ReviewLoopPR{Number: 3, AuthorTask: "upper"})
	f.exec(`UPDATE review_loops SET phase = 'reviewing', pass = 1 WHERE id = ?`, loop)
	f.sweepAll()
	f.wantState("upper", WorkInReview)
	f.wantWaits("upper", "merged acme/widget#1 unmet stack")
	if c := f.item("upper").Conditions[0]; c.On != "acme/widget#2" || c.Of == nil || c.Of.TaskID != "base" || c.Reason != "#2 is stacked on it" || c.ID != 0 {
		t.Errorf("waits for %+v", c)
	}
	f.wantWaits("base")

	f.exec(`UPDATE review_loops SET phase = 'clean', confirm_clean = 0, clean_pass = 1, confirmed_at = '2026-11-30T05:50:00Z' WHERE id = ?`, loop)
	f.exec(`UPDATE review_loop_prs SET clean_head = 'sha-' || number WHERE loop_id = ?`, loop)
	f.linked("upper")
	f.wantState("upper", WorkBlocked)

	f.status(1, "merged", "sha-1", f.now)
	f.linked("base")
	f.wantState("base", WorkDone)
	f.wantState("upper", WorkReadyToMerge)
	f.wantWaits("upper")
}

// A base that was read too long ago neither frees what is stacked on it nor
// holds what was not held before.
func TestABasePastItsBudgetNeitherClearsNorAddsABlock(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("base", "upper", "late")
	f.opened("base", 1, "feat-1", "main")
	f.opened("upper", 2, "feat-2", "feat-1")
	f.opened("late", 3, "feat-3", "main")
	f.sweepAll()
	f.wantState("upper", WorkBlocked)
	f.now = f.now.Add(WorkSourceBudgets[WorkSourceGitHub] + time.Second)
	f.opened("late", 3, "feat-3", "feat-1") // came to stand on it since
	for range 2 {
		f.sweepAll()
		if c := f.wantState("upper", WorkBlocked).Conditions[0]; !c.LastKnown {
			t.Errorf("waits for %+v, want it as last known", c)
		}
		f.wantState("late", WorkReadyToMerge)
		f.wantWaits("late")
	}
	f.status(1, "open", "sha-1", f.now, func(s *PRStatus) { s.HeadBranch, s.BaseBranch = "feat-1", "main" })
	f.sweepAll()
	f.wantState("late", WorkBlocked)
	f.status(1, "merged", "sha-1", f.now)
	f.sweepAll()
	f.wantState("upper", WorkReadyToMerge)
}

// The card that owns a shared loop, away on a worker that has not been heard
// of, neither clears what waits for its decision nor holds what did not.
func TestAnAwayOwnerThatIsSilentNeitherClearsNorAddsABlock(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("owner", "other", "late")
	f.opened("other", 1, "feat-1", "main")
	f.run("wr-1", "owner", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "owner"}, store.ReviewLoopPR{Number: 1}, store.ReviewLoopPR{Number: 2})
	f.exec(`UPDATE review_loops SET phase = 'stuck' WHERE id = ?`, loop)
	f.exec(`INSERT INTO workers (instance_id, address, name, main_name, ca_certificate, token_secret, sandbox, handoff_version, paired_at) VALUES ('w', 'x', 'box', 'm', '', 's', 1, 2, '2026-11-30T00:00:00Z')`)
	says := func(state string) {
		t.Helper()
		raw, err := json.Marshal(HandoffSummary{Work: &WorkerWork{WorkState: WorkState{State: state, Rule: "r"}}})
		f.ok(err)
		f.exec(`UPDATE workers SET last_pull_at = ?`, f.now.Format(time.RFC3339))
		f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, last_summary, created_at, updated_at)
			VALUES ('h', 'owner', 'w', 'away', 'make_change', 'new_branch', 'o/r', 'b', 'Doing', ?, '2026-11-30T00:00:00Z', '2026-11-30T00:00:00Z')
			ON CONFLICT (handoff_id) DO UPDATE SET last_summary = excluded.last_summary`, string(raw))
	}
	says(WorkNeedsDecision)
	f.sweepAll()
	f.wantState("other", WorkBlocked)
	f.wantWaits("other", "decided owner unmet shared_loop")

	f.now = f.now.Add(WorkSourceBudgets[WorkSourceWorker] + time.Second)
	f.opened("late", 2, "feat-2", "main")
	for range 2 {
		f.sweepAll()
		if c := f.wantState("other", WorkBlocked).Conditions[0]; !c.LastKnown {
			t.Errorf("waits for %+v, want it as last known", c)
		}
		f.wantWaits("late")
	}
	says(WorkNeedsDecision)
	f.sweepAll()
	f.wantWaits("late", "decided owner unmet shared_loop")
	says(WorkBuilding)
	f.sweepAll()
	f.wantWaits("other")
}

func (f *engineFixture) item(card string) WorkItem {
	f.t.Helper()
	item, err := f.engine.Get(context.Background(), card)
	f.ok(err)
	return *item
}

// Before GitHub says what a pull request merges into, the base recorded with
// its branch does, and before that the stack of its clone. A fork's main is
// the base of nothing.
func TestWhereAStackIsReadFrom(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		arrange func(f *engineFixture)
		want    []string
	}{
		"GitHub": {func(f *engineFixture) { f.opened("upper", 2, "feat-2", "feat-1") }, []string{"merged acme/widget#1 unmet stack"}},
		"its branch": {func(f *engineFixture) {
			f.opened("upper", 2, "feat-2", "")
			f.ok(f.db.SetTaskBranchPR(context.Background(), "upper", "acme/widget", "feat-2", &store.PRMeta{Repo: "acme/widget", Branch: "feat-2", PRNumber: 2, State: "OPEN", Base: "feat-1"}))
		}, []string{"merged acme/widget#1 unmet stack"}},
		"its clone": {func(f *engineFixture) {
			f.opened("upper", 2, "feat-2", "")
			f.exec(`INSERT INTO job_clones (id, execution_id, task_id, repo, path, created_at) VALUES (1, 'ex', 'upper', 'Acme/Widget', '/x', '2026-11-30T00:00:00Z')`)
			f.exec(`INSERT INTO job_clone_tasks (clone_id, task_id, attached_at) VALUES (1, 'upper', '')`)
			f.ok(f.db.PutCloneStack(context.Background(), store.CloneStack{CloneID: 1, Root: "main", ReadAt: f.now, Branches: `[{"name":"feat-1","parent":"main"},{"name":"feat-2","parent":"feat-1"}]`}))
		}, []string{"merged acme/widget#1 unmet stack"}},
		"GitHub, whatever its clone says": {func(f *engineFixture) {
			f.opened("upper", 2, "feat-2", "main")
			f.exec(`INSERT INTO job_clones (id, execution_id, task_id, repo, path, created_at) VALUES (1, 'ex', 'upper', 'Acme/Widget', '/x', '2026-11-30T00:00:00Z')`)
			f.exec(`INSERT INTO job_clone_tasks (clone_id, task_id, attached_at) VALUES (1, 'upper', '')`)
			f.ok(f.db.PutCloneStack(context.Background(), store.CloneStack{CloneID: 1, Root: "main", ReadAt: f.now, Branches: `[{"name":"feat-2","parent":"feat-1"}]`}))
		}, nil},
		"a clone that cannot be read": {func(f *engineFixture) {
			f.opened("upper", 2, "feat-2", "")
			f.exec(`INSERT INTO job_clones (id, execution_id, task_id, repo, path, created_at) VALUES (1, 'ex', 'upper', 'Acme/Widget', '/x', '2026-11-30T00:00:00Z')`)
			f.exec(`INSERT INTO job_clone_tasks (clone_id, task_id, attached_at) VALUES (1, 'upper', '')`)
			f.ok(f.db.PutCloneStack(context.Background(), store.CloneStack{CloneID: 1, Root: "main", ReadAt: f.now, Branches: `nonsense`}))
		}, nil},
		"a fork's main": {func(f *engineFixture) {
			f.opened("base", 4, "main", "main")
			f.opened("upper", 2, "feat-2", "main")
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newEngineFixture(t)
			f.task("base", "upper")
			f.opened("base", 1, "feat-1", "main")
			tc.arrange(f)
			f.sweepAll()
			f.wantWaits("upper", tc.want...)
		})
	}
}

// A card whose pull requests another's loop reviews waits for that card's
// decision, by the event of the loop's own card alone; decided, it goes on.
func TestASharedLoopWaitsForItsOwnersDecision(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("owner", "other")
	for i, card := range []string{"other", "other", "other", "other", "owner"} {
		f.opened(card, i+1, fmt.Sprintf("feat-%d", i+1), "main")
	}
	f.run("wr-1", "owner", "")
	var layers []store.ReviewLoopPR
	for number := 1; number <= 5; number++ {
		layers = append(layers, store.ReviewLoopPR{Number: number})
	}
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "owner"}, layers...)
	f.exec(`UPDATE review_loops SET phase = 'reviewing', pass = 1 WHERE id = ?`, loop)
	f.sweepAll()
	f.wantState("other", WorkInReview)
	f.wantWaits("other")

	f.exec(`UPDATE review_loops SET phase = 'stuck', reason = 'which?' WHERE id = ?`, loop)
	f.linked("owner")
	f.wantState("owner", WorkNeedsDecision)
	f.wantState("other", WorkBlocked)
	f.wantWaits("other", "decided owner unmet shared_loop")
	if c := f.item("other").Conditions[0]; c.Reason != "#1, #2 and 2 more share its review loop" || c.Label != "a decision on owner" {
		t.Errorf("waits for %+v", c)
	}
	f.wantWaits("owner")

	f.exec(`UPDATE review_loops SET phase = 'reviewing' WHERE id = ?`, loop)
	f.linked("owner")
	f.wantState("other", WorkInReview)
}

// PROP-608 waits for PROP-629's decision and PROP-629's merge for PROP-608's:
// no loop, since each needs the other at another point.
func TestWaitingOnEachOtherAtDifferentPointsIsNoLoop(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("PROP-608", "PROP-629")
	f.opened("PROP-608", 1, "prop-608", "main")
	f.opened("PROP-629", 2, "prop-629", "prop-608")
	f.run("wr-1", "PROP-629", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "PROP-629"}, store.ReviewLoopPR{Number: 1}, store.ReviewLoopPR{Number: 2})
	f.exec(`UPDATE review_loops SET phase = 'stuck' WHERE id = ?`, loop)
	f.sweepAll()
	if item := f.wantState("PROP-629", WorkNeedsDecision); item.Rule != WorkRuleStuckLoop {
		t.Errorf("by %s", item.Rule)
	}
	f.wantWaits("PROP-629", "merged acme/widget#1 unmet stack")
	f.wantState("PROP-608", WorkBlocked)
	f.wantWaits("PROP-608", "decided PROP-629 unmet shared_loop")
}

// Two items that wait for each other's merge wait for ever: each says the
// loop, and breaking it anywhere frees them, by that item's event alone.
func TestALoopOfConditionsIsADecision(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("a", "b", "c")
	f.opened("a", 1, "feat-1", "main")
	f.opened("b", 2, "feat-2", "main")
	f.opened("c", 3, "feat-3", "main")
	f.declared("a", WorkPredicateMerged, "acme/widget#2")
	back := f.declared("b", WorkPredicateMerged, "acme/widget#1")
	f.declared("c", WorkPredicateMerged, "acme/widget#1")
	f.sweepAll()
	item := f.wantState("a", WorkNeedsDecision)
	if want := "Break the loop: a waits for #2 to merge, b waits for #1 to merge"; item.Rule != WorkRuleCycle || item.Reason != want {
		t.Errorf("%s: %q, want %q", item.Rule, item.Reason, want)
	}
	f.wantState("b", WorkNeedsDecision)
	f.wantState("c", WorkBlocked) // waits on the loop, and is not in it
	f.ok(f.db.ClearWorkCondition(context.Background(), back, "operator", f.now))
	f.linked("b")
	f.wantState("a", WorkBlocked)
	f.wantState("b", WorkReadyToMerge)
}

// Two cards whose pull requests stand on each other's in one stack are no
// loop: each condition holds one pull request.
func TestAnInterleavedStackIsNoLoop(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("a", "b")
	f.opened("a", 1, "feat-1", "main")
	f.opened("b", 2, "feat-2", "feat-1")
	f.opened("a", 3, "feat-3", "feat-2")
	f.sweepAll()
	if item := f.wantState("a", WorkReadyToMerge); item.Reason != "#1 is ready to merge" {
		t.Errorf("because %q", item.Reason)
	}
	f.wantState("b", WorkBlocked)
}

// The waits Legato records that an item cannot end by itself are conditions;
// the others are not.
func TestWhichWaitsAreConditions(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("swarm", "handed", "held", "asked")
	f.exec(`INSERT INTO swarm_subtasks (id, parent_task_id, title, status) VALUES ('st-1', 'swarm', 'Part one', 'queued'), ('st-2', 'swarm', 'Part two', 'queued'), ('st-3', 'swarm', 'Part three', 'queued')`)
	f.exec(`INSERT INTO swarm_events (parent_task_id, subtask_id, kind) VALUES ('swarm', 'st-1', 'cap_deferred'), ('swarm', 'st-2', 'cap_deferred'), ('swarm', 'st-3', 'step_deferred')`)
	f.idle("swarm", "asked")
	f.exec(`INSERT INTO reeve_waits (execution_id, task_id, since) VALUES ('ex-asked', 'asked', ?)`, f.now.Add(-time.Minute).Format(time.RFC3339))
	f.exec(`INSERT INTO handoffs (main_instance_id, handoff_id, main_name, main_task_id, task_id, purpose, kind, repo, branch, agent_kind, state, failure, request_hash, created_at, updated_at)
		VALUES ('m', 'h-1', 'Main', 'x', 'handed', 'make_change', 'new_branch', 'o/r', 'b', 'claude-code', 'pending', '', '', '2026-11-30T05:00:00Z', '2026-11-30T05:00:00Z')`)
	f.run("wr-1", "held", "")
	f.attempt("wr-1", "held", 1)
	f.exec(`UPDATE workflow_step_attempts SET status = 'waiting_agent'`)
	f.exec(`UPDATE workflow_steps SET status = 'waiting_agent' WHERE run_id = 'wr-1' AND step_id = 'work'`)
	f.exec(`INSERT INTO workflow_step_holds (attempt_id, run_id, path, signal, held_at) VALUES ('wa-wr-1-1', 'wr-1', 'work', 'complete', '2026-11-30T05:00:00Z')`)
	f.sweepAll()
	f.wantState("swarm", WorkBlocked)
	f.wantWaits("swarm", "waits swarm_slot unmet wait", "waits swarm_step unmet wait")
	if c := f.item("swarm").Conditions[0]; c.Reason != "Part one, Part two" || c.Label != "a free swarm agent" {
		t.Errorf("waits for %+v", c)
	}
	f.wantState("handed", WorkBlocked)
	f.wantWaits("handed", "waits handoff_start unmet wait")
	f.wantState("held", WorkBlocked)
	f.wantWaits("held", "waits hook_gate unmet wait")
	f.wantWaits("asked")
}

// A declared condition that comes true is cleared, by the event of what it
// waited for; one that is not known stands, and blocks nothing.
func TestADeclaredConditionThatComesTrueIsCleared(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card", "other", "unsure")
	f.opened("card", 1, "feat-1", "main")
	f.opened("other", 2, "feat-2", "main")
	f.opened("unsure", 3, "feat-3", "main")
	id := f.declared("card", WorkPredicateMerged, "acme/widget#2")
	unknown := f.declared("unsure", WorkPredicateMerged, "acme/widget#99")
	f.sweepAll()
	f.wantState("card", WorkBlocked)
	f.wantState("unsure", WorkReadyToMerge)
	f.wantWaits("unsure", "merged acme/widget#99 unknown agent")

	f.status(2, "merged", "sha-2", f.now)
	f.linked("other")
	f.wantState("card", WorkReadyToMerge)
	row, err := f.db.GetWorkCondition(ctx, id)
	f.ok(err)
	if row.ClearedBy != store.WorkConditionMet || row.ClearedAt != f.now.Format(time.RFC3339) {
		t.Errorf("met: %+v", row)
	}
	row, err = f.db.GetWorkCondition(ctx, unknown)
	if err != nil || row.ClearedAt != "" {
		t.Errorf("unknown: %+v, %v", row, err)
	}
	if log, _ := f.engine.History(ctx, "card", 1); log[0].FromState != WorkBlocked || log[0].Cause != "test" {
		t.Errorf("history %+v", log)
	}

	// A condition met before the item ever waited changes no row of it.
	late := f.declared("card", WorkPredicateMerged, "acme/widget#2")
	revision := f.list().Revision
	f.sweepAll()
	if row, err := f.db.GetWorkCondition(ctx, late); err != nil || row.ClearedAt == "" || f.list().Revision != revision {
		t.Errorf("met at once: %+v, %v, revision %d of %d", row, err, f.list().Revision, revision)
	}
}

// A pull request tied to no card moves what waits for it too.
func TestAPullRequestOfNoCardMovesWhatWaitsForIt(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.opened("card", 1, "feat-1", "main")
	f.status(2, "open", "sha-2", f.now)
	f.declared("card", WorkPredicateMerged, "acme/widget#2")
	f.sweepAll()
	f.wantState("card", WorkBlocked)
	f.status(2, "merged", "sha-2", f.now)
	f.engine.Linked(context.Background(), WorkLinked{PRs: []string{"acme/widget#2"}, Causes: []string{"pull request"}})
	f.wantState("card", WorkReadyToMerge)
}

// A relink names the pull requests of its scope, tied or not.
func TestARelinkNamesItsPullRequests(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	linked, _, err := f.links.relink(context.Background(), WorkScope{PRs: []string{"acme/widget#2"}})
	f.ok(err)
	if !slices.Equal(linked.PRs, []string{"acme/widget#2"}) || len(linked.Cards) != 0 {
		t.Errorf("linked %+v", linked)
	}
}

// A card whose ticket cannot be read keeps its last state, waits and all, and
// stops no other's.
func TestACardWhoseTicketCannotBeReadKeepsWhatItWaitsFor(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("P-1", "P-2")
	f.ticket("P-1", BurnliteIntegration, remoteMeta{BlockedBy: "P-9"})
	f.ticket("P-2", BurnliteIntegration, remoteMeta{})
	f.idle("P-1", "P-2")
	f.sweepAll()
	f.exec(`UPDATE tasks SET remote_meta = '{' WHERE id = 'P-1'`)
	f.ticket("P-2", BurnliteIntegration, remoteMeta{BlockedBy: "P-9"})
	f.sweepAll()
	f.wantState("P-2", WorkBlocked)
	f.wantState("P-1", WorkBlocked)
}

// A main adds nothing to what a worker says its card waits for, and takes
// nothing of it it must not.
func TestAnAwayCardWaitsForWhatItsWorkerSays(t *testing.T) {
	t.Parallel()
	sent := &WorkerWork{WorkState: WorkState{State: WorkBlocked, Rule: WorkRuleCondition, Conditions: []WorkCondition{
		{ID: 7, Predicate: WorkPredicateMerged, Target: "acme/widget#1", Label: "#1 to merge", Source: WorkFromAgent, DeclaredBy: strings.Repeat("x", 600), Reason: "why", On: "acme/widget#2", Answer: WorkUnmet, LastKnown: true, Of: &WorkConditionOf{TaskID: "its-own", Key: "K"}},
		{Predicate: WorkPredicateMerged, Target: "t", Answer: "perhaps"},
	}}}
	kept := keptWork(sent)
	want := []WorkCondition{
		{Predicate: WorkPredicateMerged, Target: "acme/widget#1", Label: "#1 to merge", Source: WorkFromAgent, DeclaredBy: cutBytes(strings.Repeat("x", 600), keptWorkText), Reason: "why", On: "acme/widget#2", Answer: WorkUnmet, LastKnown: true},
		{Predicate: WorkPredicateMerged, Target: "t", Answer: WorkUnknown},
	}
	if !slices.EqualFunc(kept.Conditions, want, sameCondition) {
		t.Errorf("kept %+v, want %+v", kept.Conditions, want)
	}
	f := newEngineFixture(t)
	f.task("card")
	f.declared("card", WorkPredicateMerged, "acme/widget#9")
	raw, err := json.Marshal(HandoffSummary{Work: kept})
	f.ok(err)
	f.exec(`INSERT INTO workers (instance_id, address, name, main_name, ca_certificate, token_secret, sandbox, handoff_version, paired_at, last_pull_at) VALUES ('w', 'x', 'box', 'm', '', 's', 1, 2, '2026-11-30T00:00:00Z', ?)`, f.now.Format(time.RFC3339))
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, last_summary, created_at, updated_at)
		VALUES ('h', 'card', 'w', 'away', 'make_change', 'new_branch', 'o/r', 'b', 'Doing', ?, '2026-11-30T00:00:00Z', '2026-11-30T00:00:00Z')`, string(raw))
	f.sweepAll()
	f.wantState("card", WorkBlocked)
	f.wantWaits("card", "merged acme/widget#1 unmet agent", "merged t unknown ")
}
