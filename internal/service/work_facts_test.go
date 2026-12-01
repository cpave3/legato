package service

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// read is a card's facts, its threads linked first.
func (f *linkFixture) read(card string) WorkFacts {
	f.t.Helper()
	f.sweep()
	facts, unread, err := readWorkFacts(context.Background(), f.db, f.now, false, []string{card})
	f.ok(err)
	f.ok(unread[card])
	if facts[card] == nil {
		f.t.Fatalf("%s has no facts", card)
	}
	return *facts[card]
}

func (f *linkFixture) status(number int, state, head string, readAt time.Time, change ...func(*PRStatus)) {
	f.t.Helper()
	s := PRStatus{Repo: "acme/widget", Number: number, State: state, Head: head, Mergeable: "MERGEABLE", MergeState: "CLEAN"}
	for _, c := range change {
		c(&s)
	}
	raw, err := json.Marshal(s)
	f.ok(err)
	_, err = f.db.RecordPRStatus(context.Background(), store.PRStatusRow{Repo: s.Repo, Number: number, State: state, Head: head, Branch: s.HeadBranch, Status: string(raw), ReadAt: store.PRStatusTime(readAt)})
	f.ok(err)
}

// session is a running agent session of an execution of a task.
func (f *linkFixture) session(e store.Execution, activity string) {
	f.t.Helper()
	ctx := context.Background()
	f.ok(f.db.InsertAgentSession(ctx, store.AgentSession{TaskID: e.ExecutionTaskID, Slot: "main", TmuxSession: "legato-" + e.ID, AgentKind: "claude-code", Status: "running"}))
	s, err := f.db.GetAgentSessionByTaskID(ctx, e.ExecutionTaskID)
	f.ok(err)
	f.exec(`UPDATE agent_sessions SET activity = ? WHERE id = ?`, activity, s.ID)
	e.AgentSessionID = &s.ID
	f.agent(e)
}

func (f *linkFixture) stepStatus(run, step, kind, status, with string) {
	f.t.Helper()
	f.exec(`UPDATE workflow_steps SET status = ?, executor_type = ?, resolved_json = ?, started_at = '2026-11-30 05:30:00' WHERE run_id = ? AND step_id = ?`, status, kind, with, run, step)
}

// A card's facts are its card, its ticket and every thread linked to it,
// each with when its source was read.
func TestFactsCopyEveryThreadOfTheCard(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	ctx := context.Background()
	f.task("card", "other")
	f.exec(`UPDATE tasks SET provider = 'burnlite', remote_id = 'LEG-1', status = 'Review' WHERE id = 'card'`)
	f.exec(`INSERT INTO task_transitions (id, task_id, source, from_column, to_column, task_json, created_at) VALUES ('tt-1', 'card', 'board', 'Doing', 'Review', '{}', '2026-11-30 04:00:00')`)
	synced := f.now.Add(-3 * time.Minute)
	f.ok(f.db.SetInstanceValue(ctx, ticketReadKey("burnlite"), synced.Format(time.RFC3339)))
	f.run("wr-1", "card", "")
	f.stepStatus("wr-1", "work", "github.pr.wait", "waiting", `{}`)
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card", Phase: ReviewPhaseWaitingForReviewer},
		store.ReviewLoopPR{Number: 7, AuthorTask: "card"}, store.ReviewLoopPR{Number: 8, AuthorTask: "other"})
	f.exec(`UPDATE review_loops SET phase = 'waiting_for_reviewer', pass = 1, queued_at = '2026-11-30T05:45:00Z' WHERE id = ?`, loop)
	f.track("card", "feat-7", 7)
	read := f.now.Add(-2 * time.Minute)
	f.status(7, "open", "sha-7", read)
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, store.ActivityWorking)
	f.exec(`INSERT INTO reeve_waits (execution_id, task_id, since) VALUES ('ex-1', 'card', '2026-11-30T05:59:00Z')`)
	f.exec(`INSERT INTO plans (id, task_id, title, status) VALUES ('pl-1', 'card', 'The plan', 'proposed')`)
	f.exec(`INSERT INTO approval_requests (id, source, source_key, task_id, title) VALUES ('ap-1', 'credential', 'ex-1/git', 'card', 'Push')`)
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, kind, title) VALUES ('oi-1', 'card', 'card', 'question', 'Which one?')`)
	f.exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state) VALUES ('rb-1', ?, 'card', 1, 'ready')`, loop)
	f.exec(`INSERT INTO review_brief_items (brief_id, id, seq, key, kind, severity) VALUES ('rb-1', 'i-1', 1, 'k', 'decision', 'high')`)
	f.exec(`UPDATE review_loops SET brief = 1, human_gate = 'ready' WHERE id = ?`, loop)

	got := f.read("card")
	if got.Card.Key != "LEG-1" || got.Card.Column != "Review" || !got.Card.EnteredAt.Equal(time.Date(2026, 11, 30, 4, 0, 0, 0, time.UTC)) {
		t.Errorf("card %+v", got.Card)
	}
	if got.Ticket == nil || !got.Ticket.ReadAt.Equal(synced) {
		t.Errorf("ticket %+v, want it read at %s", got.Ticket, synced)
	}
	if len(got.PRs) != 1 || got.PRs[0].Verdict.State != PRReady || got.PRs[0].Head != "sha-7" || !got.PRs[0].ReadAt.Equal(read) {
		t.Errorf("pull requests %+v", got.PRs)
	}
	if len(got.Loops) != 1 || got.Loops[0].Owner != "card" || got.Loops[0].Phase != ReviewPhaseWaitingForReviewer || len(got.Loops[0].Layers) != 2 {
		t.Errorf("loops %+v", got.Loops)
	}
	if len(got.Runs) != 1 || !got.Runs[0].Live || len(got.Runs[0].Steps) != 1 || got.Runs[0].Steps[0].Type != "github.pr.wait" {
		t.Errorf("runs %+v", got.Runs)
	}
	if len(got.Agents) != 1 || got.Agents[0].Activity != store.ActivityWorking || got.Agents[0].Glance != GlanceNeedsYou {
		t.Errorf("agents %+v, want one whose glance the plan and the item decide", got.Agents)
	}
	if len(got.Plans) != 1 || got.Plans[0].ExecutionID != "ex-1" || len(got.Asks) != 2 || len(got.Briefs) != 1 || !got.Briefs[0].HoldsGate || len(got.Queue) != 1 {
		t.Errorf("plans %+v, asks %+v, briefs %+v, queue %+v", got.Plans, got.Asks, got.Briefs, got.Queue)
	}
	waits := map[string]time.Time{}
	for _, w := range got.Waits {
		waits[w.Reason] = w.Since
	}
	want := map[string]time.Time{
		WorkWaitReviewerSlot: time.Date(2026, 11, 30, 5, 45, 0, 0, time.UTC),
		WorkWaitReeve:        time.Date(2026, 11, 30, 5, 59, 0, 0, time.UTC),
		WorkWaitStep:         time.Date(2026, 11, 30, 5, 30, 0, 0, time.UTC),
	}
	if !reflect.DeepEqual(waits, want) {
		t.Errorf("waits %v, want %v", waits, want)
	}
	for _, at := range []time.Time{got.ReadAt, got.Card.ReadAt, got.Loops[0].ReadAt, got.Runs[0].ReadAt, got.Agents[0].ReadAt, got.Plans[0].ReadAt,
		got.Asks[0].ReadAt, got.Briefs[0].ReadAt, got.Queue[0].ReadAt, got.Waits[0].ReadAt} {
		if !at.Equal(f.now) {
			t.Errorf("a fact was read at %s, want %s", at, f.now)
		}
	}

	// The other card has the loop that holds its pull request, not its run.
	other := f.read("other")
	if len(other.Loops) != 1 || other.Loops[0].Owner != "card" || len(other.PRs) != 1 || other.PRs[0].Number != 8 || len(other.Runs) != 0 {
		t.Errorf("the other layer's card: loops %+v, pull requests %+v, runs %+v", other.Loops, other.PRs, other.Runs)
	}
	if other.PRs[0].Verdict.State != PRUnread || other.PRs[0].State != "open" {
		t.Errorf("a pull request never read: %+v", other.PRs[0])
	}
}

// Facts kept as JSON give back the same facts: the fixtures are kept so.
func TestFactsSurviveJSON(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	f.track("card", "feat-7", 7)
	f.status(7, "open", "sha-7", f.now)
	facts := f.read("card")
	raw, err := json.Marshal(facts)
	f.ok(err)
	var again WorkFacts
	f.ok(json.Unmarshal(raw, &again))
	if !reflect.DeepEqual(again, facts) {
		t.Errorf("facts came back as %+v, want %+v", again, facts)
	}
}

func TestFactsOfALoopsApproval(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, set string
		approved  bool
		stands    bool
	}{
		{"stuck after", `phase = 'stuck', pass = 2, clean_pass = 2, confirmed_at = '2026-11-30T05:00:00Z'`, false, true},
		{"confirmed", `phase = 'clean', pass = 2, clean_pass = 2, confirmed_at = '2026-11-30T05:00:00Z'`, true, true},
		{"clean, not confirmed", `phase = 'clean', pass = 2, clean_pass = 2, confirm_clean = 1`, false, false},
		{"sent back by a push", `phase = 'ready', pass = 2, clean_pass = 2, confirmed_at = '2026-11-30T05:00:00Z'`, false, false},
		{"closed approved", `phase = 'clean', pass = 2, clean_pass = 2, confirmed_at = '2026-11-30T05:00:00Z', state = 'closed', outcome = 'approved', closed_at = '2026-11-30T05:30:00Z'`, true, true},
		{"cancelled after", `phase = 'clean', pass = 2, clean_pass = 2, confirmed_at = '2026-11-30T05:00:00Z', state = 'closed', outcome = 'cancelled', closed_at = '2026-11-30T05:30:00Z'`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)
			f.task("card")
			f.run("wr-1", "card", "")
			f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card"}, store.ReviewLoopPR{Number: 7, AuthorTask: "card"})
			f.exec(`UPDATE review_loops SET ` + tc.set)
			if got := f.read("card"); len(got.Loops) != 1 || got.Loops[0].Approved != tc.approved || got.Loops[0].ApprovalStands != tc.stands {
				t.Errorf("loops %+v, want approved %v, its approval standing %v", got.Loops, tc.approved, tc.stands)
			}
		})
	}
}

// A loop that closed long ago is left out, unless it is what approves a pull
// request that is still open: no rule reads it.
func TestFactsLeaveOutLoopsClosedLongAgo(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	f.track("card", "feat-7", 7)
	f.track("card", "feat-8", 8)
	f.status(7, "open", "sha-7", f.now)
	f.status(8, "merged", "sha-8", f.now)
	old, recent := f.now.Add(-workLoopKept-time.Minute).Format(time.RFC3339), f.now.Add(-workLoopKept+time.Minute).Format(time.RFC3339)
	var want []string
	for i, tc := range []struct {
		closed, outcome string
		number          int
		read            bool
	}{
		{old, ReviewOutcomeApproved, 7, true},
		{old, ReviewOutcomeCancelled, 7, false},
		{old, ReviewOutcomeApproved, 8, false},
		{recent, ReviewOutcomeCancelled, 8, true},
		{"", "", 7, true},
	} {
		run := fmt.Sprintf("wr-%d", i)
		f.run(run, "card", "")
		id := f.loop(store.ReviewLoop{RunID: run, HostTask: "own-" + run, AuthorTask: "card"}, store.ReviewLoopPR{Number: 100 + i, AuthorTask: "card"})
		f.exec(`UPDATE review_loop_prs SET number = ? WHERE loop_id = ?`, tc.number, id)
		if tc.closed != "" {
			f.exec(`UPDATE review_loops SET state = 'closed', outcome = ?, closed_at = ? WHERE id = ?`, tc.outcome, tc.closed, id)
		}
		if tc.read {
			want = append(want, id)
		}
	}
	var got []string
	for _, loop := range f.read("card").Loops {
		got = append(got, loop.ID)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("loops %v, want %v", got, want)
	}
}

// A brief the operator took out of the review queue says so, though items of
// it are open.
func TestFactsOfABriefTakenOutOfTheQueue(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card"}, store.ReviewLoopPR{Number: 7, AuthorTask: "card"})
	f.exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state) VALUES ('rb-1', ?, 'card', 1, 'ready')`, loop)
	f.exec(`INSERT INTO review_brief_items (brief_id, id, seq, key, kind, severity) VALUES ('rb-1', 'i-1', 1, 'k', 'decision', 'high')`)
	if b := f.read("card").Briefs[0]; b.Pending != 1 || b.Dismissed {
		t.Errorf("brief %+v", b)
	}
	f.exec(`UPDATE review_briefs SET queue_done_at = '2026-11-30T05:00:00Z'`)
	if b := f.read("card").Briefs[0]; b.Pending != 1 || !b.Dismissed {
		t.Errorf("taken out: %+v", b)
	}
}

// A replacement that is being written, or failed, leaves the brief before it
// outstanding, as the review queue has it; a stale one does not.
func TestFactsOfABriefWhoseReplacementIsNotWritten(t *testing.T) {
	t.Parallel()
	for state, outstanding := range map[string]bool{"generating": true, "failed": true, "stale": false} {
		f := newLinkFixture(t)
		f.task("card")
		f.run("wr-1", "card", "")
		loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card"}, store.ReviewLoopPR{Number: 7, AuthorTask: "card"})
		f.exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state) VALUES ('rb-1', ?, 'card', 1, 'ready')`, loop)
		f.exec(`INSERT INTO review_brief_items (brief_id, id, seq, key, kind, severity) VALUES ('rb-1', 'i-1', 1, 'k', 'decision', 'high')`)
		f.exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state) VALUES ('rb-2', ?, 'card', 2, ?)`, loop, state)
		queued, err := f.db.ListQueuedReviewBriefs(context.Background())
		f.ok(err)
		if (len(queued) == 1) != outstanding {
			t.Fatalf("%s: the queue has %d briefs", state, len(queued))
		}
		if b := f.read("card").Briefs[0]; b.ID != "rb-1" || (b.Pending == 1) != outstanding {
			t.Errorf("%s: brief %+v, want outstanding %v", state, b, outstanding)
		}
	}
}

// A loop whose first brief is being written, or failed, has no written one:
// it is read, with nothing outstanding.
func TestFactsOfALoopWithNoWrittenBrief(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"generating", "failed"} {
		f := newLinkFixture(t)
		f.task("card")
		f.run("wr-1", "card", "")
		loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card"}, store.ReviewLoopPR{Number: 7, AuthorTask: "card"})
		f.exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state) VALUES ('rb-1', ?, 'card', 1, ?)`, loop, state)
		if b := f.read("card").Briefs; len(b) != 1 || b[0].Pending != 0 || b[0].State != state {
			t.Errorf("%s: %+v", state, b)
		}
		f.ok(NewWorkEngine(f.db, WorkEngineOptions{}).Sweep(context.Background()))
	}
}

// What Legato records a thread waits for is copied with its reason.
func TestFactsCarryTheWaitsLegatoRecords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		make   func(f *linkFixture)
		reason string
		thread string
	}{
		{"a swarm worker at the cap", func(f *linkFixture) {
			f.exec(`INSERT INTO swarm_subtasks (id, parent_task_id, title, status) VALUES ('st-1', 'card', 'Part', 'queued')`)
			f.exec(`INSERT INTO swarm_events (parent_task_id, subtask_id, kind) VALUES ('card', 'st-1', 'cap_deferred')`)
		}, WorkWaitSwarmSlot, "st-1"},
		{"a swarm worker of a later step", func(f *linkFixture) {
			f.exec(`INSERT INTO swarm_subtasks (id, parent_task_id, title, status) VALUES ('st-1', 'card', 'Part', 'queued')`)
			f.exec(`INSERT INTO swarm_events (parent_task_id, subtask_id, kind) VALUES ('card', 'st-1', 'cap_deferred'), ('card', 'st-1', 'step_deferred')`)
		}, WorkWaitSwarmStep, "st-1"},
		{"a handoff not started", func(f *linkFixture) {
			f.exec(`INSERT INTO handoffs (main_instance_id, handoff_id, main_name, main_task_id, task_id, purpose, kind, repo, branch, agent_kind, state, failure, request_hash, created_at, updated_at)
				VALUES ('m', 'h-1', 'desk', 't', 'card', 'make_change', 'new_branch', 'acme/widget', 'b', 'claude-code', 'pending', '', 'x', '2026-11-30T05:00:00Z', '2026-11-30T05:00:00Z')`)
		}, WorkWaitHandoffStart, "h-1"},
		{"a step its hooks hold", func(f *linkFixture) {
			f.run("wr-1", "card", "")
			f.attempt("wr-1", "card", 1)
			f.exec(`UPDATE workflow_step_attempts SET status = 'waiting_agent'`)
			f.exec(`INSERT INTO workflow_step_holds (attempt_id, run_id, path, signal, held_at) VALUES ('wa-wr-1-1', 'wr-1', 'work', 'complete', '2026-11-30T05:00:00Z')`)
		}, WorkWaitHookGate, "wr-1:work"},
		{"an author that cannot be told", func(f *linkFixture) {
			f.run("wr-1", "card", "")
			f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card"}, store.ReviewLoopPR{Number: 7})
			f.exec(`UPDATE review_loops SET id = 'rl-1', away_since = '2026-11-30T05:00:00Z', away_why = 'not bound'`)
			f.exec(`UPDATE review_loop_prs SET loop_id = 'rl-1'`)
		}, WorkWaitAuthor, "rl-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)
			f.task("card")
			if tc.reason == WorkWaitAuthor {
				// Its loop is given an ID the case can name.
				f.db.DB().SetMaxOpenConns(1)
				f.exec(`PRAGMA foreign_keys = OFF`)
			}
			tc.make(f)
			got := f.read("card")
			if len(got.Waits) != 1 || got.Waits[0].Reason != tc.reason || got.Waits[0].Thread != tc.thread || got.Waits[0].Since.IsZero() {
				t.Errorf("waits %+v, want %s of %s", got.Waits, tc.reason, tc.thread)
			}
		})
	}
}

// A card away on a worker, as the worker last said and when it was heard.
func TestFactsOfACardAway(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	heard := f.now.Add(-20 * time.Second)
	f.exec(`INSERT INTO workers (instance_id, address, name, main_name, token_secret, paired_at, last_pull_at) VALUES ('w-1', 'https://box', 'box', 'desk', 's', ?, ?)`,
		f.now.Format(time.RFC3339), heard.Format(time.RFC3339))
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, last_summary, created_at, updated_at)
		VALUES ('h-1', 'card', 'w-1', 'away', 'make_change', 'new_branch', 'acme/widget', 'b', 'Doing', '{"state":"in_progress","activity":"working"}', ?, ?)`,
		f.now.Format(time.RFC3339), f.now.Format(time.RFC3339))
	got := f.read("card")
	if got.Away == nil || got.Away.Worker != "box" || got.Away.View != AwayViewWorking || !got.Away.ReadAt.Equal(heard) || got.Away.Work != nil {
		t.Errorf("away %+v", got.Away)
	}
	// With the state the worker derived, until it has lost the card.
	f.exec(`UPDATE away_tasks SET last_summary = '{"state":"in_progress","work":{"state":"landing","lane":"moving","rule":"approved","conditions":[],"behind":["github"],"as_of":"2026-11-30T05:59:00Z"}}'`)
	got = f.read("card")
	if work := got.Away.Work; work == nil || work.State != WorkLanding || !work.AsOf.Equal(f.now.Add(-time.Minute)) {
		t.Errorf("the worker's state %+v", got.Away.Work)
	}
	if behind := behindSources(got.Sources(f.now, WorkBudgets{})); !slices.Equal(behind, []string{WorkSourceWorker}) {
		t.Errorf("behind %v, want the worker, whose own source is", behind)
	}
	f.exec(`UPDATE away_tasks SET lost_at = '2026-11-30T05:59:30Z'`)
	if got = f.read("card"); got.Away.Work != nil || got.Away.View != AwayViewLost {
		t.Errorf("lost: %+v", got.Away)
	}
}
