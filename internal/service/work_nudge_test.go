package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// actorLog records what is done about stalls, failing with fail.
type actorLog struct {
	did  []string
	text string
	fail error
}

func (l *actorLog) actors() WorkActors {
	did := func(what string) error {
		l.did = append(l.did, what)
		return l.fail
	}
	return WorkActors{
		Message: func(_ context.Context, task, slot, text string) error {
			l.text = text
			return did("message " + task + " " + slot)
		},
		MessageAuthor: func(_ context.Context, loop, text string) error { l.text = text; return did("author " + loop) },
		Prompt:        func(_ context.Context, run, step string) error { return did("prompt " + run + " " + step) },
		Resume:        func(_ context.Context, task string) error { return did("resume " + task) },
		StartPass:     func(_ context.Context, loop string) error { return did("start " + loop) },
		Retry:         func(_ context.Context, run, step string) error { return did("retry " + run + " " + step) },
	}
}

func (l *actorLog) want(t *testing.T, did ...string) {
	t.Helper()
	if fmt.Sprint(l.did) != fmt.Sprint(did) {
		t.Fatalf("did %v, want %v", l.did, did)
	}
}

type nudgeFixture struct {
	*engineFixture
	log *actorLog
}

func newNudgeFixture(t *testing.T) *nudgeFixture {
	f := &nudgeFixture{engineFixture: newEngineFixture(t), log: &actorLog{}}
	f.engine.SetActors(f.log.actors())
	f.task("card")
	return f
}

// sweep is one sweep, with its healing done.
func (f *nudgeFixture) healedSweep() {
	f.t.Helper()
	f.ok(f.engine.Sweep(context.Background()))
	f.engine.Heal(context.Background())
}

// quiet is a working agent whose last tool call was ago.
func (f *nudgeFixture) quiet(ago time.Duration) {
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, store.ActivityWorking)
	f.exec(`UPDATE agent_sessions SET started_at = '2026-11-30 01:00:00', activity_at = '2026-11-30T01:00:00Z', chimera_endpoint = 'http://bridge', last_tool_at = ?`, f.now.Add(-ago).Format(time.RFC3339))
}

func (f *nudgeFixture) nudge(by string) error {
	_, err := f.engine.Nudge(context.Background(), WorkCaller{Kind: by, Name: by}, "card")
	return err
}

// Two nudges without progress make the decision; the Reeve has one of them.
func TestNudgesThenADecision(t *testing.T) {
	t.Parallel()
	f := newNudgeFixture(t)
	f.quiet(20 * time.Minute)
	f.sweepAll()
	f.wantState("card", WorkStalledNudge)
	if err := f.nudge(WorkFromAgent); !errors.Is(err, ErrNudgeNotAllowed) {
		t.Fatalf("an agent's nudge: %v", err)
	}
	f.ok(f.nudge(WorkFromReeve))
	f.log.want(t, "message card main")
	if len(f.log.text) < len(WorkNudgeTag) || f.log.text[:len(WorkNudgeTag)] != WorkNudgeTag {
		t.Errorf("told %q, want it tagged", f.log.text)
	}
	if err := f.nudge(WorkFromOperator); !errors.Is(err, ErrNudgeSoon) {
		t.Fatalf("a nudge at once: %v", err)
	}
	f.now = f.now.Add(20 * time.Minute)
	if err := f.nudge(WorkFromReeve); !errors.Is(err, ErrNudgeNotAllowed) {
		t.Fatalf("the Reeve's second: %v", err)
	}
	f.ok(f.nudge(WorkFromOperator))
	f.now = f.now.Add(20 * time.Minute)
	f.ok(f.engine.Sweep(context.Background()))
	if item := f.wantState("card", WorkNeedsDecision); item.Decision == nil || item.Decision.Verb != "Decide" {
		t.Errorf("decision %+v", item.Decision)
	}
	if err := f.nudge(WorkFromOperator); !errors.Is(err, ErrNothingToNudge) {
		t.Fatalf("nudged what is to decide: %v", err)
	}
	history, err := f.engine.History(context.Background(), "card", 10)
	f.ok(err)
	nudged := 0
	for _, change := range history {
		if change.Cause == "nudge by reeve" || change.Cause == "nudge by operator" {
			nudged++
		}
	}
	if nudged != 2 {
		t.Errorf("the log of states has %d nudges: %+v", nudged, history)
	}
	f.exec(`UPDATE agent_sessions SET last_tool_at = ?`, f.now.Format(time.RFC3339))
	f.ok(f.engine.Sweep(context.Background()))
	f.wantState("card", WorkBuilding)
}

// A nudge that fails counts, and two make the decision; one that this process
// can't make does not, and leaves nothing in the log.
func TestTwoFailedNudgesMakeTheDecision(t *testing.T) {
	t.Parallel()
	f := newNudgeFixture(t)
	f.quiet(time.Hour)
	f.sweepAll()
	f.log.fail = ErrNudgeElsewhere
	if err := f.nudge(WorkFromOperator); !errors.Is(err, ErrNudgeElsewhere) {
		t.Fatalf("%v", err)
	}
	history, err := f.engine.History(context.Background(), "card", 10)
	f.ok(err)
	if len(history) != 1 { // it came to be stalled
		t.Errorf("history %+v", history)
	}
	f.log.fail = errors.New("it is gone")
	for range 2 {
		if err := f.nudge(WorkFromOperator); !errors.Is(err, ErrNudgeFailed) {
			t.Fatalf("%v", err)
		}
		f.now = f.now.Add(20 * time.Minute)
	}
	f.ok(f.engine.Sweep(context.Background()))
	f.wantState("card", WorkNeedsDecision)
}

// Every act goes to what does it.
func TestEachActHasItsActor(t *testing.T) {
	t.Parallel()
	on := WorkActOn{TaskID: "card", RunID: "wr-1", Step: "work"}
	for _, tc := range []struct {
		act  string
		on   WorkActOn
		want string
	}{
		{WorkActMessage, on, "message card "},
		{WorkActMessage, WorkActOn{TaskID: "card", LoopID: "rl-1"}, "author rl-1"},
		{WorkActMessage, WorkActOn{TaskID: "own", Slot: "reviewer", LoopID: "rl-1"}, "message own reviewer"},
		{WorkActPrompt, on, "prompt wr-1 work"}, {WorkActResume, on, "resume card"},
		{WorkActStartPass, WorkActOn{LoopID: "rl-1"}, "start rl-1"}, {WorkActRetry, on, "retry wr-1 work"},
	} {
		l := &actorLog{}
		if err := l.actors().do(context.Background(), tc.act, tc.on, "text"); err != nil || len(l.did) != 1 || l.did[0] != tc.want {
			t.Errorf("%s: %v %v, want %q", tc.act, l.did, err, tc.want)
		}
	}
	if err := (WorkActors{}).do(context.Background(), WorkActResume, on, ""); err == nil {
		t.Error("nothing to resume with, and no error")
	}
}

// A step's idle agent is prompted three times, over ten minutes, across
// restarts, and then is a nudge's.
func TestAStoppedStepAgentIsPromptedThreeTimes(t *testing.T) {
	t.Parallel()
	f := newNudgeFixture(t)
	f.run("wr-1", "card", "")
	f.stepStatus("wr-1", "work", "agent.run", "waiting_agent", `{}`)
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, "")
	f.exec(`INSERT INTO workflow_step_attempts (id, run_id, path, step_id, attempt_number, executor_type, task_id, status, started_at, agent_session_id)
		VALUES ('wa-1', 'wr-1', 'work', 'work', 1, 'agent.run', 'card', 'waiting_agent', '2026-11-30 01:00:00', (SELECT id FROM agent_sessions))`)
	f.exec(`UPDATE agent_sessions SET activity_at = ?`, f.now.Add(-2*time.Minute).Format(time.RFC3339))
	f.sweepAll()
	f.wantState("card", WorkStalledHealing)
	for i := range 14 {
		f.healedSweep()
		if i == 5 { // Legato restarts: the clock and the tries are kept
			compare := f.engine.opts
			f.engine = NewWorkEngine(f.db, compare)
			f.engine.SetActors(f.log.actors())
		}
		f.now = f.now.Add(time.Minute)
	}
	f.log.want(t, "prompt wr-1 work", "prompt wr-1 work", "prompt wr-1 work")
	f.healedSweep()
	item := f.wantState("card", WorkStalledNudge)
	if item.Stall.Nudge == nil || item.Stall.Nudge.Act != WorkActPrompt {
		t.Errorf("stall %+v", item.Stall)
	}
}

// One interrupted agent is resumed in a sweep.
func TestOneAgentIsResumedInASweep(t *testing.T) {
	t.Parallel()
	f := newNudgeFixture(t)
	f.task("other")
	for i, card := range []string{"card", "other"} {
		run := fmt.Sprintf("wr-%d", i)
		f.run(run, card, "")
		f.stepStatus(run, "work", "agent.run", "suspended", `{}`)
		f.session(store.Execution{ID: "ex-" + card, TaskID: card, ExecutionTaskID: card}, "")
		f.exec(`UPDATE agent_sessions SET status = 'interrupted', ended_at = ? WHERE task_id = ?`, f.now.Add(-5*time.Minute).Format(time.RFC3339), card)
		f.exec(`INSERT INTO workflow_step_attempts (id, run_id, path, step_id, attempt_number, executor_type, task_id, status, started_at, agent_session_id)
			VALUES (?, ?, 'work', 'work', 1, 'agent.run', ?, 'suspended', '2026-11-30 01:00:00', (SELECT id FROM agent_sessions WHERE task_id = ?))`, "wa-"+card, run, card, card)
	}
	f.sweepAll()
	f.wantState("card", WorkStalledHealing)
	f.wantState("other", WorkStalledHealing)
	f.healedSweep()
	if len(f.log.did) != 1 {
		t.Fatalf("did %v in one sweep, want one resume", f.log.did)
	}
	f.now = f.now.Add(time.Minute)
	f.healedSweep()
	f.log.want(t, "resume card", "resume other")
}

// The facts of the clock are read from the records, as a new process reads
// them: what a loop waits on and since when, what its author was told, its
// open answers, and how long its checks usually run.
func TestTheFactsOfTheClock(t *testing.T) {
	t.Parallel()
	f := newNudgeFixture(t)
	ctx := context.Background()
	f.run("wr-1", "card", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card", Phase: ReviewPhaseReady}, store.ReviewLoopPR{Number: 7})
	f.exec(`UPDATE review_loops SET phase = 'ready', pass = 2 WHERE id = ?`, loop)
	waits := func(on string) {
		f.ok(f.db.SetReviewLoopWaiting(ctx, "own-wr-1", on, f.now))
		f.now = f.now.Add(time.Minute)
	}
	began := f.now
	for range 3 { // each tick says it again, a restarted engine's too
		waits(ReviewWaitingOnStart)
	}
	for id, with := range map[string]string{
		"i-1": `'blocking', 2, 0, '', '', 1`, "i-2": `'blocking', 2, 0, 'fixed', '', 1`, "i-3": `'nit', 2, 0, '', '', 1`,
		"i-4": `'check', 1, 7, '', 'sha-7', 1`, "i-5": `'check', 1, 7, 'replied', 'sha-6', 1`, "i-6": `'blocking', 1, 0, '', '', 1`,
	} {
		f.exec(`INSERT INTO review_loop_items (loop_id, id, kind, pass, pr, answer, source_id, delivered, created_at) VALUES (?, ?, `+with+`, '2026-11-30T05:00:00Z')`, loop, id)
	}
	f.track("card", "feat-7", 7)
	for i, seconds := range []int64{600, 1800, 1200} {
		f.ok(f.db.RecordCheckRuns(ctx, []store.CheckRun{{Repo: "acme/widget", Name: "go", RunID: int64(i + 1), Seconds: seconds, CompletedAt: "2026-11-30T05:00:00Z"}}))
	}
	started := f.now.Add(-time.Hour)
	f.status(7, "open", "sha-7", f.now, func(s *PRStatus) {
		s.Checks = []PRCheck{{Name: "go", State: CheckPending, StartedAt: &started}, {Name: "ci/stack", State: CheckPending}}
	})
	f.quiet(time.Minute)

	got := f.read("card")
	l := got.Loops[0]
	if l.WaitingOn != ReviewWaitingOnStart || !l.WaitingSince.Equal(began) {
		t.Errorf("waits on %q since %s, want since %s", l.WaitingOn, l.WaitingSince, began)
	}
	if l.OpenAnswers != 2 || l.Answered != 1 || len(l.Told) != 1 || l.Told[0].Head != "sha-7" {
		t.Errorf("%d open, %d answered, told %+v", l.OpenAnswers, l.Answered, l.Told)
	}
	if l.Author == nil || l.Author.State != WorkAgentRunning || l.Author.LastToolAt.IsZero() {
		t.Errorf("author %+v", l.Author)
	}
	if running := got.PRs[0].Running; len(running) != 1 || running[0].Name != "go" || running[0].Usual != 20*time.Minute || !running[0].StartedAt.Equal(started.Truncate(0)) {
		t.Errorf("running %+v", running)
	}
	waits("")
	if l := f.read("card").Loops[0]; l.WaitingOn != "" || !l.WaitingSince.IsZero() {
		t.Errorf("waits on %q since %s once it waits on nothing", l.WaitingOn, l.WaitingSince)
	}
}

// The setting is read at each recompute.
func TestTheStallMultiplierIsLive(t *testing.T) {
	t.Parallel()
	f := newNudgeFixture(t)
	multiplier := 2.0
	f.engine.opts.StallMultiplier = func(context.Context) float64 { return multiplier }
	f.quiet(30 * time.Minute)
	f.sweepAll()
	f.wantState("card", WorkBuilding)
	multiplier = 1
	f.ok(f.engine.Sweep(context.Background()))
	f.wantState("card", WorkStalledNudge)
}

// A free reviewer slot counts from when the last pass ended.
func TestAReviewerSlotIsFreeSinceThePassThatEnded(t *testing.T) {
	t.Parallel()
	f := newNudgeFixture(t)
	f.run("wr-1", "card", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", Phase: ReviewPhaseWaitingForReviewer}, store.ReviewLoopPR{Number: 7})
	f.exec(`UPDATE review_loops SET phase = 'waiting_for_reviewer', queued_at = ? WHERE id = ?`, f.now.Add(-time.Hour).Format(time.RFC3339), loop)
	f.exec(`INSERT INTO review_loop_passes (loop_id, pass, state, started_at, ended_at) VALUES (?, 1, 'posted', '2026-11-30T01:00:00Z', ?)`, loop, f.now.Add(-5*time.Minute).Format(time.RFC3339))
	f.sweepAll()
	f.wantState("card", WorkInReview) // no slot is known of
	f.engine.opts.ReviewSlots = 1
	f.now = f.now.Add(-time.Second)
	f.ok(f.engine.Sweep(context.Background()))
	f.wantState("card", WorkInReview)
	f.now = f.now.Add(time.Second)
	f.ok(f.engine.Sweep(context.Background()))
	if item := f.wantState("card", WorkStalledNudge); item.Rule != WorkRulePassUnstarted {
		t.Errorf("by %s", item.Rule)
	}
}

// A Chimera agent's model requests are its progress: its mod reports no tool
// call.
func TestAChimeraModelRequestIsProgress(t *testing.T) {
	t.Parallel()
	f := newNudgeFixture(t)
	ctx := context.Background()
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card", AgentKind: "chimera"}, store.ActivityWorking)
	f.exec(`UPDATE executions SET agent_kind = 'chimera' WHERE id = 'ex-1'`)
	f.ok(RecordChimeraUsage(ctx, f.db, "ex-1", []ChimeraUsage{{Model: "m", RequestID: "r-1", At: f.now, InputTokens: 1}}, f.now))
	session, err := f.db.GetAgentSessionByTaskID(ctx, "card")
	f.ok(err)
	if session.LastToolAt != f.now.Format(time.RFC3339) {
		t.Errorf("last tool %q", session.LastToolAt)
	}
}
