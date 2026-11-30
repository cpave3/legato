package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/github"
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
		"closed:leg-2":          {Predicate: WorkPredicateClosed, Target: "t2", Label: "LEG-2 to close"},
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
		{"t1", "merged:acme/widget#2147483648", ErrConditionInvalid, "owner/name#12"},
		{"t1", "merged:acme/" + strings.Repeat("x", 136) + "#1", ErrConditionInvalid, "owner/name#12"},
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
	if _, err := f.declare(operator, "t1", "closed:t2"); !errors.Is(err, ErrConditionInvalid) || !strings.Contains(err.Error(), "20 stand") {
		t.Errorf("one too many: %v", err)
	}
	standing, err := f.engine.DeclaredConditions(ctx, operator, "t1")
	f.ok(err)
	if again, err := f.declare(operator, "t1", "merged:"+standing[0].Target); err != nil || *again != standing[0] {
		t.Errorf("one that stands already: %+v, %v", again, err)
	}
}

// Who may declare and clear what.
func TestWhoMayDeclareAndClear(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("own", "other", "dep")
	f.session(store.Execution{ID: "ex-1", TaskID: "own", ExecutionTaskID: "own"}, "working")
	// One that has just started is told by whose it is, before any link is
	// written.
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

// A condition that stands is the highest's that declared it: the operator's,
// the Reeve's, the steward's, an agent's. One no higher changes nothing of it.
func TestAStandingConditionIsTheHighestsThatDeclaredIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("own", "dep")
	rising := []WorkCaller{{Kind: WorkFromAgent, Name: "ex-1", TaskID: "own"}, {Kind: WorkFromSteward, Name: "rl-1"}, {Kind: WorkFromReeve, Name: "reeve"}, operator}
	for i, first := range rising {
		for j, then := range rising {
			c, err := f.engine.DeclareCondition(ctx, first, "own", "closed:dep", "first")
			f.ok(err)
			again, err := f.engine.DeclareCondition(ctx, then, "own", "closed:dep", "then")
			f.ok(err)
			want := *c
			if j > i {
				want.Source, want.DeclaredBy, want.Reason = then.Kind, then.Name, "then"
			}
			if *again != want {
				t.Errorf("%s then %s: %+v, want %+v", first.Kind, then.Kind, *again, want)
			}
			f.ok(f.engine.ClearCondition(ctx, operator, "own", c.ID))
		}
	}
	// So no agent clears what the operator says too.
	agent := rising[0]
	c, err := f.declare(agent, "own", "closed:dep")
	f.ok(err)
	_, err = f.declare(operator, "own", "closed:dep")
	f.ok(err)
	if err := f.engine.ClearCondition(ctx, agent, "own", c.ID); !errors.Is(err, ErrConditionNotAllowed) {
		t.Errorf("the agent clears the operator's: %v", err)
	}
}

// What an agent says waits for a pull request, its own word or the steward's,
// names one of a repository Legato works in: elsewhere it is told nothing.
// The operator and the Reeve name any.
func TestAnAgentNamesPullRequestsOfKnownRepositoriesAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("own", "other")
	f.track("other", "feat-1", 1)
	f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "other", Repo: "Acme/Looped"}, store.ReviewLoopPR{Number: 1})
	f.ok(f.db.SetCodeContext(ctx, "own", &store.CodeContext{Repo: "Acme/Mine"}))
	f.exec(`INSERT INTO repository_presets (name, repo) VALUES ('p', 'Acme/Preset')`)
	f.engine.opts.Repositories = []string{"Acme/Configured"}
	var read []string
	f.engine.opts.ReadPR = func(_ context.Context, repo string, number int) error {
		read = append(read, WorkPRID(repo, number))
		return nil
	}
	agent, steward, reeve := WorkCaller{Kind: WorkFromAgent, Name: "ex-1", TaskID: "own"}, WorkCaller{Kind: WorkFromSteward, Name: "rl-1"}, WorkCaller{Kind: WorkFromReeve, Name: "reeve"}
	for _, repo := range []string{"acme/widget", "ACME/looped", "acme/mine", "acme/preset", "acme/configured"} {
		for n, by := range []WorkCaller{agent, steward} {
			if _, err := f.declare(by, "own", "merged:"+repo+"#"+string(rune('2'+n))); err != nil {
				t.Errorf("%s names %s: %v", by.Kind, repo, err)
			}
		}
	}
	read = nil
	for n, number := range []string{"#1", "#2"} {
		f.exec(`INSERT INTO pr_status (repo, number, branch, head, state, status, unsettled, read_at, changed_at) VALUES ('else/where', 2, '', '', 'merged', '{}', 0, ?, '') ON CONFLICT DO NOTHING`, store.PRStatusTime(f.now))
		for _, by := range []WorkCaller{agent, steward} {
			_, err := f.declare(by, "own", "merged:else/where"+number)
			if !errors.Is(err, ErrConditionNotAllowed) || strings.Contains(err.Error(), "#") || len(read) != 0 {
				t.Errorf("%d: %s is told %v, after reading %v", n, by.Kind, err, read)
			}
		}
	}
	for n, by := range []WorkCaller{reeve, operator} {
		if _, err := f.declare(by, "own", "merged:else/where#"+string(rune('3'+n))); err != nil {
			t.Errorf("%s: %v", by.Kind, err)
		}
	}
}

// A pull request is read once as it is declared: one that is not there is no
// condition, one that merged is met, and one that cannot be read now, or takes
// too long, stands unknown. One read of late is not read again.
func TestAPullRequestIsReadAsItIsDeclared(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card")
	f.status(7, "open", "sha", f.now)
	var (
		mu   sync.Mutex
		read []int
	)
	reads := func() []int {
		mu.Lock()
		defer mu.Unlock()
		got := read
		read = nil
		return got
	}
	blocked := make(chan struct{})
	defer close(blocked)
	f.engine.opts.ReadPRWait = 20 * time.Millisecond
	f.engine.opts.ReadPR = func(_ context.Context, repo string, number int) error {
		mu.Lock()
		read = append(read, number)
		mu.Unlock()
		switch number {
		case 1:
			return &github.APIError{Kind: github.ErrorNotFound}
		case 2:
			f.status(2, "merged", "sha", f.now)
		case 3:
			return &github.APIError{Kind: github.ErrorServer}
		case 4:
			f.status(4, "open", "sha", f.now)
		case 5:
			<-blocked
		}
		return nil
	}
	for number, want := range []error{1: ErrConditionInvalid, 2: ErrConditionMet, 3: nil, 4: nil, 5: nil, 7: nil} {
		if number == 0 || number == 6 {
			continue
		}
		_, err := f.declare(operator, "card", fmt.Sprintf("merged:acme/widget#%d", number))
		if !errors.Is(err, want) {
			t.Errorf("#%d: %v, want %v", number, err, want)
		}
		if got := reads(); (number != 7) != slices.Equal(got, []int{number}) {
			t.Errorf("#%d: read %v", number, got)
		}
	}
	// Again, it stands: nothing is read.
	if _, err := f.declare(operator, "card", "merged:acme/widget#3"); err != nil || len(reads()) != 0 {
		t.Errorf("again: %v, or it was read", err)
	}
	rows, err := f.db.ListWorkConditions(ctx, nil)
	if err != nil || len(rows) != 4 {
		t.Errorf("stand %+v, %v", rows, err)
	}
}

// No control character of a reason or a target is kept, or sent back.
func TestControlCharactersAreNotKept(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card", "dep")
	c, err := f.engine.DeclareCondition(ctx, operator, "card", "closed:\x1b]0;x\x07\x1b[31mdep\u202e", "why")
	if !errors.Is(err, ErrConditionInvalid) || strings.ContainsAny(err.Error(), "\x1b\x07\u202e") {
		t.Errorf("%+v, %v", c, err)
	}
	c, err = f.engine.DeclareCondition(ctx, operator, "card", "\x1bclosed:\x00dep\u0085", "  it\x1b[2J needs\r\n\tthe\u009b schema\u202e\xff ")
	f.ok(err)
	if c.Target != "dep" || c.Reason != "it[2J needs the schema" {
		t.Errorf("kept %q because %q", c.Target, c.Reason)
	}
	if _, err := f.engine.DeclareCondition(ctx, operator, "card", "closed:dep", "\x1b\x00"); !errors.Is(err, ErrConditionInvalid) {
		t.Errorf("a reason of control characters: %v", err)
	}
}

// What runs can be told of Legato's own pull requests alone: a card with
// another's is not waited for.
func TestRunningIsDeclaredOfLegatosOwnAlone(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card", "own", "elsewhere", "none")
	f.opened("own", 1, "feat-1", "main")
	f.exec(`INSERT INTO work_links (kind, thread_id, task_id, via, updated_at) VALUES ('pr', 'acme/other#2', 'elsewhere', 'branch', '')`)
	f.sweepAll()
	f.exec(`INSERT INTO work_links (kind, thread_id, task_id, via, updated_at) VALUES ('pr', 'acme/other#2', 'elsewhere', 'branch', '') ON CONFLICT DO UPDATE SET task_id = 'elsewhere'`)
	for card, refused := range map[string]bool{"own": false, "none": false, "elsewhere": true} {
		_, err := f.declare(operator, "card", "running:"+card)
		if errors.Is(err, ErrConditionInvalid) != refused || (refused && !strings.Contains(err.Error(), "acme/other#2")) {
			t.Errorf("%s: %v", card, err)
		}
	}
}

// Two providers may have tickets of one key: a ticket's blocker is its own
// provider's, and what is typed is the declaring card's provider's, a card's
// ID, or the one card that has the key.
func TestATicketsKeyIsItsProviders(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("b-card", "j-card", "local", "b-dep", "j-dep", "b-only")
	tickets := func(card, provider, key, blockers string) {
		f.ticket(card, provider, remoteMeta{StatusCategory: "new", BlockedBy: blockers})
		f.exec(`UPDATE tasks SET remote_id = ? WHERE id = ?`, key, card)
	}
	tickets("b-card", BurnliteIntegration, "P-1", "P-2")
	tickets("j-card", "jira", "P-1", "P-2")
	tickets("b-dep", BurnliteIntegration, "P-2", "")
	tickets("j-dep", "jira", "P-2", "")
	tickets("b-only", BurnliteIntegration, "P-3", "")
	f.idle("b-card", "j-card")
	f.sweepAll()
	for card, of := range map[string]string{"b-card": "b-dep", "j-card": "j-dep"} {
		if c := f.item(card).Conditions; len(c) != 1 || c[0].Of == nil || c[0].Of.TaskID != of {
			t.Errorf("%s waits for %+v, want %s", card, c, of)
		}
	}
	f.exec(`UPDATE tasks SET remote_meta = ? WHERE id = 'j-dep'`, *encodeRemoteMeta(remoteMeta{StatusCategory: "done"}))
	f.sweepAll()
	f.wantState("b-card", WorkBlocked)
	f.wantState("j-card", WorkBuilding)

	for _, tc := range []struct{ card, on, target string }{
		{"b-card", "closed:p-2", "b-dep"}, {"b-card", "closed:j-card", "j-card"}, {"local", "closed:b-dep", "b-dep"}, {"local", "closed:P-3", "b-only"},
	} {
		if c, err := f.declare(operator, tc.card, tc.on); err != nil || c.Target != tc.target {
			t.Errorf("%s on %s: %+v, %v, want %s", tc.card, tc.on, c, err, tc.target)
		}
	}
	if _, err := f.declare(operator, "local", "closed:P-2"); !errors.Is(err, ErrConditionInvalid) || !strings.Contains(err.Error(), "two cards") {
		t.Errorf("a key of two cards: %v", err)
	}
	if _, err := f.engine.DeclaredConditions(ctx, operator, "P-1"); !errors.Is(err, ErrConditionInvalid) {
		t.Errorf("of a key of two cards: %v", err)
	}
	// A blocker that was worked out and one that was declared are one group.
	f.idle("local")
	f.sweepAll()
	var of []string
	for _, g := range newWorkWaiting(f.list().Items).groups() {
		if g.Of.TaskID == "b-dep" {
			of = append(of, fmt.Sprintf("%s for %d", g.Label, g.Unblocks.Count))
		}
	}
	if !slices.Equal(of, []string{"P-2 to close for 2"}) {
		t.Errorf("groups %v", of)
	}
}

// The loop a declaration would close is found over the same edges as one that
// is worked out: each card's own stack, whether or not it is recomputed now.
func TestALoopThroughAnothersOwnStackIsNotDeclared(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("a", "b", "free")
	f.opened("b", 3, "feat-3", "main")
	f.opened("a", 1, "feat-1", "feat-3")
	f.opened("a", 2, "feat-2", "feat-1")
	f.sweepAll()
	if _, err := f.declare(operator, "b", "merged:acme/widget#2"); !errors.Is(err, ErrConditionCycle) {
		t.Errorf("b on the top of a's stack, which stands on b's: %v, want a loop", err)
	}
	// One that is made anyway is found by b's event alone.
	f.declared("b", WorkPredicateMerged, "acme/widget#2")
	f.linked("b")
	if item := f.wantState("b", WorkNeedsDecision); item.Rule != WorkRuleCycle {
		t.Errorf("b by %s", item.Rule)
	}
}

// What is not known, and what an archived or away card waits for, closes no
// loop.
func TestWhatClosesNoLoop(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("unsure", "gone", "away", "card")
	f.opened("card", 1, "feat-1", "main")
	f.opened("unsure", 2, "feat-2", "main")
	f.opened("gone", 3, "feat-3", "main")
	f.opened("away", 4, "feat-4", "main")
	for _, card := range []string{"gone", "away"} {
		f.declared(card, WorkPredicateMerged, "acme/widget#1")
	}
	f.sweepAll()
	f.exec(`UPDATE tasks SET archived_at = datetime('now') WHERE id = 'gone'`)
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, created_at, updated_at)
		VALUES ('h', 'away', 'w', 'away', 'make_change', 'new_branch', 'o/r', 'b', 'Doing', '2026-11-30T00:00:00Z', '2026-11-30T00:00:00Z')`)
	for _, on := range []string{"merged:acme/widget#3", "merged:acme/widget#4"} {
		if _, err := f.declare(operator, "card", on); err != nil {
			t.Errorf("card on %s: %v", on, err)
		}
	}
	// #1's state is past its budget when unsure comes to wait for it.
	f.now = f.now.Add(WorkSourceBudgets[WorkSourceGitHub] + time.Second)
	f.declared("unsure", WorkPredicateMerged, "acme/widget#1")
	f.status(2, "open", "sha-2", f.now)
	if _, err := f.declare(operator, "card", "merged:acme/widget#2"); err != nil {
		t.Errorf("card on one whose own wait is not known: %v", err)
	}
}
