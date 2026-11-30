package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// A thread tied to no work is tied to the card the operator chooses, with
// what is of it, and stays tied when everything is linked again.
func TestAnUntiedThreadIsTiedToTheCardChosen(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	ctx := context.Background()
	var told []string
	f.engine.opts.Declared = func(ids []string) { told = append(told, ids...) }
	bus := events.New()
	heard := bus.Subscribe(events.EventWorkConditionsChanged)
	f.engine.opts.Bus = bus
	f.task("card")
	f.run("wr-1", "", "")
	f.run("wr-2", "", "wr-1")
	loop := f.loop(store.ReviewLoop{RunID: "wr-2", HostTask: "own-wr-2"}, store.ReviewLoopPR{Number: 7, Author: "legato-author[bot]", State: "open"})
	f.agent(store.Execution{ID: "ex-1", Kind: store.ExecutionWorkflowAgent, ExecutionTaskID: "own-wr-1", WorkflowRunID: "wr-1"})
	f.sweep()
	f.wantUntied("run wr-1", "run wr-2", "loop "+loop, "pr acme/widget#7", "agent ex-1")

	f.ok(f.engine.ChooseCard(ctx, OperatorCaller(), "card", store.WorkLinkRun, "wr-1"))
	f.wantLink("run", "wr-1", "card", WorkViaChosen)
	if len(told) != 1 || told[0] != "card" || len(heard) != 1 {
		t.Errorf("told %v, %d events", told, len(heard))
	}
	// The process that keeps the links hears of the card.
	f.relink(WorkScope{Tasks: []string{"card"}})
	f.wantUntied()
	f.wantLink("run", "wr-2", "card", WorkViaParentRun)
	f.wantLink("pr", "acme/widget#7", "card", WorkViaLoop)
	if n := f.sweep(); n != 0 {
		t.Errorf("the sweep wrote %d links", n)
	}
}

// A loop's and an agent's card may be chosen too; a rule that finds a card
// wins.
func TestAChosenCardIsUsedWhereNothingNamesOne(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	ctx := context.Background()
	f.task("card", "named")
	f.run("wr-1", "", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"}, store.ReviewLoopPR{Number: 7, State: "open"})
	f.agent(store.Execution{ID: "ex-1", Kind: store.ExecutionWorkflowAgent, ExecutionTaskID: "own-wr-1", WorkflowRunID: "wr-1"})
	f.sweep()
	f.ok(f.engine.ChooseCard(ctx, OperatorCaller(), "card", store.WorkLinkLoop, loop))
	f.ok(f.engine.ChooseCard(ctx, OperatorCaller(), "card", store.WorkLinkAgent, "ex-1"))
	f.sweep()
	f.wantUntied("run wr-1")
	f.wantLink("pr", "acme/widget#7", "card", WorkViaLoop)

	f.exec(`UPDATE workflow_runs SET related_task_id = 'named' WHERE id = 'wr-1'`)
	f.sweep()
	f.wantLink("loop", loop, "named", WorkViaHostTask)
	f.wantLink("agent", "ex-1", "named", WorkViaTask)

	f.exec(`UPDATE workflow_runs SET related_task_id = NULL WHERE id = 'wr-1'`)
	f.sweep()
	f.wantLink("loop", loop, "card", WorkViaChosen)
	f.exec(`DELETE FROM tasks WHERE id = 'card'`)
	f.sweep()
	f.wantUntied("run wr-1", "loop "+loop, "agent ex-1")
}

// A child run's own choice gives way to a card its parent names, and a choice
// is corrected by another.
func TestAChoiceIsTheLastRuleAndMayBeCorrected(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	ctx := context.Background()
	var told []string
	f.engine.opts.Declared = func(ids []string) { told = append(told, ids...) }
	f.task("wrong", "right", "named")
	f.run("wr-1", "", "")
	f.run("wr-2", "", "wr-1")
	f.sweep()
	f.ok(f.engine.ChooseCard(ctx, OperatorCaller(), "wrong", store.WorkLinkRun, "wr-2"))
	f.ok(f.engine.ChooseCard(ctx, OperatorCaller(), "right", store.WorkLinkRun, "wr-2"))
	if !slices.Equal(told, []string{"wrong", "wrong", "right"}) {
		t.Errorf("told %v", told)
	}
	f.sweep()
	f.wantLink("run", "wr-2", "right", WorkViaChosen)
	f.wantUntied("run wr-1")
	f.exec(`UPDATE workflow_runs SET related_task_id = 'named' WHERE id = 'wr-1'`)
	f.sweep()
	f.wantLink("run", "wr-2", "named", WorkViaParentRun)
}

func TestACardThatCannotBeChosen(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card", "away")
	f.ok(f.db.InsertAwayTask(context.Background(), store.AwayTask{HandoffID: "h", TaskID: "away", WorkerInstanceID: "w", State: store.AwayAway, Purpose: "make_change", Kind: "new_branch", Repo: "o/r", Branch: "b", LeftColumn: "Doing"}))
	f.run("wr-tied", "card", "")
	f.run("wr-1", "", "")
	f.sweep()
	for name, tc := range map[string]struct {
		by             WorkCaller
		task, kind, id string
		want           error
	}{
		"tied already":   {OperatorCaller(), "card", "run", "wr-tied", store.ErrNotFound},
		"away":           {OperatorCaller(), "away", "run", "wr-1", ErrTaskAway},
		"no such thread": {OperatorCaller(), "card", "run", "wr-9", store.ErrNotFound},
		"no such card":   {OperatorCaller(), "nope", "run", "wr-1", store.ErrNotFound},
		"no such kind":   {OperatorCaller(), "card", "pr", "acme/widget#7", ErrThreadInvalid},
		"an agent":       {WorkCaller{Kind: WorkFromAgent, Name: "ex-1", TaskID: "card"}, "card", "run", "wr-1", ErrConditionNotAllowed},
	} {
		if err := f.engine.ChooseCard(context.Background(), tc.by, tc.task, tc.kind, tc.id); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	f.wantUntied("run wr-1")
}
