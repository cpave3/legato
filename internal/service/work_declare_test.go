package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

var operator = WorkCaller{Kind: WorkFromOperator, Name: "operator"}

func (f *engineFixture) declare(by WorkCaller, card, on string) (*DeclaredCondition, error) {
	return f.engine.DeclareCondition(context.Background(), by, card, on, "because")
}

// Each kind of condition is declared by what a person types, kept by what it
// means, and works at once for the process that computes.
func TestAConditionIsDeclared(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	here, err := InstanceID(ctx, f.db)
	f.ok(err)
	f.exec(`INSERT INTO workers (instance_id, address, name, main_name, token_secret, paired_at) VALUES ('w-1', 'https://box', 'box', 'desk', 's', '2026-11-30T00:00:00Z')`)
	f.task("t1", "t2")
	f.exec(`UPDATE tasks SET provider = 'burnlite', remote_id = 'LEG-2' WHERE id = 't2'`)
	f.synced(BurnliteIntegration)
	f.idle("t1")
	var told [][]string
	f.engine.opts.Declared = func(tasks []string) { told = append(told, tasks) }
	bus := events.New()
	f.engine.opts.Bus = bus
	changed := bus.Subscribe(events.EventWorkConditionsChanged)
	for on, want := range map[string]DeclaredCondition{
		"merged:Acme/Widget#12": {Predicate: WorkPredicateMerged, Target: "acme/widget#12", Label: "#12 to merge"},
		"closed:leg-2":          {Predicate: WorkPredicateClosed, Target: "LEG-2", Label: "LEG-2 to close"},
		"running:LEG-2@here":    {Predicate: WorkPredicateRunning, Target: "t2@" + here, Label: "LEG-2 to run here"},
		"running:LEG-2":         {Predicate: WorkPredicateRunning, Target: "t2@" + here, Label: "LEG-2 to run here"},
		"running:t2@Box":        {Predicate: WorkPredicateRunning, Target: "t2@w-1", Label: "LEG-2 to run on box"},
	} {
		got, err := f.declare(operator, "t1", on)
		if err != nil {
			t.Fatalf("%s: %v", on, err)
		}
		want.ID, want.TaskID, want.Source, want.DeclaredBy, want.Reason, want.CreatedAt = got.ID, "t1", WorkFromOperator, "operator", "because", f.now.Format(time.RFC3339)
		if *got != want || got.ID == 0 {
			t.Errorf("%s: %+v, want %+v", on, *got, want)
		}
		if len(told) == 0 || !slices.Equal(told[len(told)-1], []string{"t1"}) {
			t.Errorf("%s: told %v", on, told)
		}
		if p, _ := (<-changed).Payload.(events.CardsPayload); !slices.Equal(p.TaskIDs, []string{"t1"}) {
			t.Errorf("%s: published %+v", on, p)
		}
	}
	list, err := f.engine.DeclaredConditions(ctx, operator, "t1")
	if err != nil || len(list) != 4 { // running here was declared twice
		t.Errorf("declared %+v, %v", list, err)
	}
	f.sweepAll()
	f.wantState("t1", WorkBlocked)

	// The event alone moves the item, on the watch of the process that computes.
	f.ok(f.engine.ClearConditionOn(ctx, operator, "t1", "closed:LEG-2"))
	defer f.links.Watch(ctx, bus, func() bool { return true })()
	for _, c := range list {
		if c.Predicate != WorkPredicateClosed {
			f.ok(f.engine.ClearCondition(ctx, operator, "t1", c.ID))
		}
	}
	f.eventually("the item still waits", func() bool { return len(f.item("t1").Conditions) == 0 })
	if log, _ := f.engine.History(ctx, "t1", 1); log[0].Cause != "conditions" {
		t.Errorf("caused by %q", log[0].Cause)
	}
}

// What is no condition is refused, saying why, and nothing is kept.
func TestWhatCannotBeDeclared(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("t1", "t2", "done", "away", "gone")
	f.exec(`UPDATE tasks SET status = 'Done' WHERE id = 'done'`)
	f.exec(`UPDATE tasks SET archived_at = datetime('now') WHERE id = 'gone'`)
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, created_at, updated_at)
		VALUES ('h', 'away', 'w', 'away', 'make_change', 'new_branch', 'o/r', 'b', 'Doing', '2026-11-30T00:00:00Z', '2026-11-30T00:00:00Z')`)
	f.status(1, "merged", "s", f.now)
	f.status(2, "closed", "s", f.now)
	f.run("wr-1", "t1", "")
	for _, tc := range []struct {
		card, on string
		want     error
		says     string
	}{
		{"t1", "", ErrConditionInvalid, "merged:owner/name#12"},
		{"t1", "tea:now", ErrConditionInvalid, "tea"},
		{"t1", "decided:t2", ErrConditionInvalid, "decided"},
		{"t1", "reviewed_by:zoe", ErrConditionInvalid, "reviewed_by"},
		{"t1", "waits:swarm_slot", ErrConditionInvalid, "waits"},
		{"t1", "merged:widget#12", ErrConditionInvalid, "owner/name#12"},
		{"t1", "merged:acme/widget#0", ErrConditionInvalid, "owner/name#12"},
		{"t1", "merged:acme/../x#1", ErrConditionInvalid, "owner/name#12"},
		{"t1", "merged:acme/widget#1", ErrConditionMet, "#1"},
		{"t1", "merged:acme/widget#2", ErrConditionInvalid, "closed without merging"},
		{"t1", "closed:NOPE-1", ErrConditionInvalid, "NOPE-1"},
		{"t1", "closed:done", ErrConditionMet, "done"},
		{"t1", "running:NOPE-1", ErrConditionInvalid, "NOPE-1"},
		{"t1", "running:t2@nowhere", ErrConditionInvalid, "nowhere"},
		{"nope", "closed:t2", store.ErrNotFound, ""},
		{"gone", "closed:t2", store.ErrNotFound, ""},
		{"own-wr-1", "closed:t2", store.ErrNotFound, ""},
		{"away", "closed:t2", ErrTaskAway, ""},
	} {
		if _, err := f.declare(operator, tc.card, tc.on); !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s on %q: %v, want %v saying %q", tc.card, tc.on, err, tc.want, tc.says)
		}
	}
	for _, reason := range []string{"", " \n", strings.Repeat("x", 501)} {
		if _, err := f.engine.DeclareCondition(ctx, operator, "t1", "closed:t2", reason); !errors.Is(err, ErrConditionInvalid) {
			t.Errorf("reason %q: %v", reason, err)
		}
	}
	if rows, err := f.db.ListWorkConditions(ctx, nil); err != nil || len(rows) != 0 {
		t.Errorf("kept %+v, %v", rows, err)
	}
	for n := range maxDeclaredConditions {
		if _, err := f.declare(operator, "t1", "merged:acme/widget#"+string(rune('3'+n%7))+strings.Repeat("1", 1+n/7)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.declare(operator, "t1", "closed:t2"); !errors.Is(err, ErrConditionInvalid) {
		t.Errorf("one too many: %v", err)
	}
}

// Who may declare and clear what.
func TestWhoMayDeclareAndClear(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("own", "other", "dep")
	f.session(store.Execution{ID: "ex-1", TaskID: "own", ExecutionTaskID: "own"}, "working")
	f.sweepAll()
	agent, err := f.engine.AgentCaller(ctx, "ex-1")
	f.ok(err)
	if agent != (WorkCaller{Kind: WorkFromAgent, Name: "ex-1", TaskID: "own"}) {
		t.Fatalf("the agent is %+v", agent)
	}
	if _, err := f.engine.AgentCaller(ctx, "ex-9"); !errors.Is(err, ErrConditionNotAllowed) {
		t.Errorf("an agent of nothing: %v", err)
	}
	steward, reeve := WorkCaller{Kind: WorkFromSteward, Name: "rl-1"}, WorkCaller{Kind: WorkFromReeve, Name: "reeve"}
	if _, err := f.declare(agent, "other", "closed:dep"); !errors.Is(err, ErrConditionNotAllowed) {
		t.Errorf("an agent on another's card: %v", err)
	}
	if _, err := f.declare(WorkCaller{Kind: WorkFromAgent}, "own", "closed:dep"); !errors.Is(err, ErrConditionNotAllowed) {
		t.Errorf("an agent of no card: %v", err)
	}
	if _, err := f.declare(WorkCaller{Kind: WorkFromTicket}, "own", "closed:dep"); !errors.Is(err, ErrConditionNotAllowed) {
		t.Errorf("a source that is worked out: %v", err)
	}
	for _, by := range []WorkCaller{agent, steward, reeve, operator} {
		for _, clearer := range []WorkCaller{agent, steward, reeve, operator} {
			c, err := f.declare(by, "own", "closed:dep")
			f.ok(err)
			if c.Source != by.Kind || c.DeclaredBy != by.Name {
				t.Errorf("%s declared %+v", by.Kind, c)
			}
			may := clearer == operator || clearer == reeve || clearer.Kind == by.Kind || (clearer == agent && by == steward)
			if err := f.engine.ClearCondition(ctx, clearer, "own", c.ID); (err == nil) != may || (!may && !errors.Is(err, ErrConditionNotAllowed)) {
				t.Errorf("%s clears what %s declared: %v, want %v", clearer.Kind, by.Kind, err, may)
			}
			if !may {
				f.ok(f.engine.ClearCondition(ctx, operator, "own", c.ID))
			}
			if err := f.engine.ClearCondition(ctx, operator, "own", c.ID); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("cleared twice: %v", err)
			}
		}
	}
	c, err := f.declare(operator, "other", "closed:dep")
	f.ok(err)
	if err := f.engine.ClearCondition(ctx, agent, "other", c.ID); !errors.Is(err, ErrConditionNotAllowed) {
		t.Errorf("an agent clears another's: %v", err)
	}
	if err := f.engine.ClearConditionOn(ctx, agent, "other", "merged:acme/widget#9"); !errors.Is(err, ErrConditionNotAllowed) {
		t.Errorf("an agent asks what stands on another's: %v", err)
	}
	if _, err := f.engine.DeclaredConditions(ctx, agent, "other"); !errors.Is(err, ErrConditionNotAllowed) {
		t.Errorf("an agent reads another's: %v", err)
	}
	if err := f.engine.ClearCondition(ctx, operator, "own", c.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("cleared through another card: %v", err)
	}
	if err := f.engine.ClearConditionOn(ctx, operator, "own", "closed:dep"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("cleared what does not stand: %v", err)
	}
}

// An agent that only looks at a card (its reviewer, its briefer, one sent to
// find something out), one whose session ended and one on no card say nothing
// of it.
func TestAnAgentThatOnlyLooksDeclaresNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("own")
	agent := func(id, slot string) {
		f.ok(f.db.InsertAgentSession(ctx, store.AgentSession{TaskID: "own", Slot: slot, TmuxSession: "legato-" + id, AgentKind: "claude-code", Status: "running"}))
		s, err := f.db.GetAgentSessionInSlot(ctx, "own", slot)
		f.ok(err)
		f.agent(store.Execution{ID: id, TaskID: "own", ExecutionTaskID: "own", AgentSessionID: &s.ID})
	}
	agent("ex-main", "main")
	agent("ex-triage", "triage")
	agent("ex-reviewer", SlotReviewer)
	agent("ex-briefer", SlotBriefer)
	agent("ex-find-out", "finder")
	f.ok(f.db.SetExecutionReadOnly(ctx, "ex-find-out"))
	agent("ex-ended", "ended")
	f.sweepAll()
	f.ok(f.db.TerminalizeExecution(ctx, "ex-ended", store.ExecutionSucceeded))
	for id, says := range map[string]string{
		"ex-main": "", "ex-triage": "", "ex-reviewer": "reviewer slot", "ex-briefer": "briefer slot", "ex-find-out": "only look", "ex-ended": "no running agent",
	} {
		by, err := f.engine.AgentCaller(ctx, id)
		if says == "" {
			if err != nil || by.TaskID != "own" {
				t.Errorf("%s: %+v, %v", id, by, err)
			}
			continue
		}
		if !errors.Is(err, ErrConditionNotAllowed) || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v, want it refused saying %q", id, err, says)
		}
	}
}

// A condition that would close a loop is refused, naming it, whether the rest
// of it was declared a moment ago or worked out; one that waits for the other
// at another point is not.
func TestALoopIsNotDeclared(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("a", "b", "c", "PROP-608", "PROP-629")
	for i, card := range []string{"a", "b", "c", "PROP-608"} {
		f.opened(card, i+1, "feat-"+card, "main")
	}
	f.opened("PROP-629", 5, "feat-629", "feat-PROP-608")
	f.run("wr-1", "PROP-629", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "PROP-629"}, store.ReviewLoopPR{Number: 4}, store.ReviewLoopPR{Number: 5})
	f.exec(`UPDATE review_loops SET phase = 'stuck' WHERE id = ?`, loop)
	f.sweepAll()
	_, err := f.declare(operator, "a", "merged:acme/widget#2")
	f.ok(err)
	_, err = f.declare(operator, "b", "closed:c")
	f.ok(err)
	for _, on := range []string{"merged:acme/widget#1", "closed:a", "running:a", "closed:c", "running:c", "merged:acme/widget#3"} {
		if _, err := f.declare(operator, "c", on); !errors.Is(err, ErrConditionCycle) {
			t.Errorf("c on %s: %v, want a loop", on, err)
		}
	}
	_, err = f.declare(operator, "c", "merged:acme/widget#1")
	if want := "c waits for #1 to merge, a waits for #2 to merge, b waits for c to close"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("says %v, want %q", err, want)
	}
	// PROP-629's merge waits for PROP-608's, worked out: PROP-608 may not wait
	// for PROP-629's merge, though it waits for its decision.
	if _, err := f.declare(operator, "PROP-608", "merged:acme/widget#5"); !errors.Is(err, ErrConditionCycle) {
		t.Errorf("PROP-608 on PROP-629's merge: %v, want a loop", err)
	}
	if _, err := f.declare(operator, "PROP-629", "merged:acme/widget#4"); err != nil {
		t.Errorf("PROP-629 on PROP-608's merge, which it waits for already: %v", err)
	}
	if _, err := f.declare(operator, "c", "closed:PROP-629"); err != nil {
		t.Errorf("beside the loops: %v", err)
	}
	f.sweepAll()
	for _, card := range []string{"a", "b", "c", "PROP-608"} {
		if item := f.item(card); item.Rule == WorkRuleCycle {
			t.Errorf("%s: %s", card, item.Reason)
		}
	}
}
