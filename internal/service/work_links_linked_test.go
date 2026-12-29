package service

import (
	"context"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// What each event says changed is the cards of the threads it names, and no
// other: the engine works those out again.
func TestARelinkSaysWhichCardsItsEventsConcern(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		event   events.EventType
		payload any
		want    []string
	}{
		{"card moved", events.EventCardMoved, map[string]string{"id": "card"}, []string{"card"}},
		{"card updated", events.EventCardUpdated, map[string]string{"id": "card"}, []string{"card"}},
		{"a step completed", events.EventCardUpdated, events.WorkflowChangedPayload{RunID: "wr-1"}, []string{"card", "layer"}},
		{"cards refreshed", events.EventCardsRefreshed, events.CardsPayload{TaskIDs: []string{"card"}}, []string{"card"}},
		{"agent started", events.EventAgentStarted, "card", []string{"card"}},
		{"reviewer started", events.EventAgentStarted, "card_reviewer", []string{"card"}},
		{"workflow agent started", events.EventAgentStarted, "own-wr-1", []string{"card"}},
		{"agent completed", events.EventAgentCompleted, events.AgentDiedPayload{TaskID: "card"}, []string{"card"}},
		{"swarm worker died", events.EventAgentDied, events.AgentDiedPayload{TaskID: "st-1", ParentTaskID: "card"}, []string{"card"}},
		{"activity", events.EventAgentActivityChanged, events.AgentActivityChangedPayload{TaskID: "card"}, []string{"card"}},
		{"stage", events.EventAgentStageChanged, events.AgentStageChangedPayload{TaskID: "card"}, []string{"card"}},
		{"connection", events.EventAgentChimeraDiscovered, events.AgentChimeraDiscoveredPayload{TaskID: "card"}, []string{"card"}},
		{"a pull request", events.EventPRStatusUpdated, events.PRStatusUpdatedPayload{PRs: []events.PRRef{{Repo: "acme/widget", Number: 8}}}, []string{"layer"}},
		{"a card's pull requests", events.EventPRStatusUpdated, events.PRStatusUpdatedPayload{TaskIDs: []string{"other"}}, []string{"other"}},
		{"a run", events.EventWorkflowChanged, events.WorkflowChangedPayload{RunID: "wr-2"}, []string{"other"}},
		{"a review loop", events.EventWorkflowChanged, events.WorkflowChangedPayload{RunID: "wr-1", Kind: ReviewLoopChangedKind}, []string{"card", "layer"}},
		{"plan", events.EventPlanChanged, events.PlanChangedPayload{TaskID: "other"}, []string{"other"}},
		{"review", events.EventReviewChanged, events.ReviewChangedPayload{TaskID: "other"}, []string{"other"}},
		{"review by its tour alone", events.EventReviewChanged, events.ReviewChangedPayload{TourID: "rt-1"}, []string{"other"}},
		{"approval", events.EventApprovalChanged, events.ApprovalChangedPayload{TaskID: "other"}, []string{"other"}},
		{"operator items", events.EventOperatorItemsChanged, events.OperatorItemsChangedPayload{TaskID: "other"}, []string{"other"}},
		{"handoff", events.EventHandoffChanged, "other", []string{"other"}},
		{"delegation", events.EventDelegationChanged, "other", []string{"other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)
			f.task("card", "layer", "other", "bystander")
			f.run("wr-1", "card", "")
			f.run("wr-2", "other", "")
			f.run("wr-3", "bystander", "")
			f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card"},
				store.ReviewLoopPR{Number: 7, AuthorTask: "card"}, store.ReviewLoopPR{Number: 8, AuthorTask: "layer"})
			f.exec(`INSERT INTO swarm_subtasks (id, parent_task_id, title) VALUES ('st-1', 'card', 'Part')`)
			f.exec(`INSERT INTO review_tours (id, task_id) VALUES ('rt-1', 'other')`)
			f.sweep()
			linked := make(chan WorkLinked, 4)
			f.links.After = func(_ context.Context, l WorkLinked) { linked <- l }
			bus := events.New()
			defer f.links.Watch(context.Background(), bus, func() bool { return true })()
			bus.Publish(events.Event{Type: tc.event, Payload: tc.payload})
			got := <-linked
			if got.All || !slices.Equal(got.Cards, tc.want) {
				t.Errorf("concerns %v (all %v), want %v", got.Cards, got.All, tc.want)
			}
			if len(got.Causes) != 1 || got.Causes[0] != workEventNames[tc.event] || got.Causes[0] == "" {
				t.Errorf("caused by %v, want %s", got.Causes, workEventNames[tc.event])
			}
		})
	}
}

// A thread that moves concerns the card it left and the one it came to.
func TestARelinkConcernsBothCardsOfAThreadThatMoved(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("old", "new")
	f.run("wr-1", "old", "")
	f.sweep()
	f.exec(`UPDATE workflow_runs SET related_task_id = 'new' WHERE id = 'wr-1'`)
	linked, _, err := f.links.relink(context.Background(), WorkScope{Runs: []string{"wr-1"}})
	f.ok(err)
	if !slices.Equal(linked.Cards, []string{"new", "old"}) {
		t.Errorf("concerns %v, want both cards", linked.Cards)
	}
}

// An event that names nothing concerns every card.
func TestAnEventThatNamesNothingConcernsEveryCard(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		event   events.EventType
		payload any
	}{{events.EventCardsRefreshed, nil}, {events.EventCardsRefreshed, events.CardsPayload{}}, {events.EventPRStatusUpdated, nil}, {events.EventReviewChanged, events.ReviewChangedPayload{StepID: "i-1", Kind: "brief_answer"}}} {
		if scope, all := workScopeOf(events.Event{Type: tc.event, Payload: tc.payload}); !all {
			t.Errorf("%d %+v names %+v, want everything", tc.event, tc.payload, scope)
		}
	}
	// Unless it says that it is of none.
	if scope, all := workScopeOf(events.Event{Type: events.EventCardsRefreshed, Payload: events.CardsPayload{TaskIDs: []string{}}}); all || len(scope.Tasks) != 0 {
		t.Errorf("an event of no card names %+v, everything %v", scope, all)
	}
}

// Every event that may change a work item has a name for the log.
func TestEveryWorkEventHasAName(t *testing.T) {
	t.Parallel()
	for _, event := range workLinkEvents {
		if workEventNames[event] == "" {
			t.Errorf("event %d has no name", event)
		}
	}
}

// A relink left to a sweep gives it each of its causes once.
func TestACauseIsNamedOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	w := &workWatch{links: f.links, owner: func() bool { return true }}
	f.ok(f.db.Close())
	w.take(events.Event{Type: events.EventCardsRefreshed})
	for range 2 {
		w.take(events.Event{Type: events.EventCardsRefreshed, Payload: events.CardsPayload{TaskIDs: []string{"card"}}})
		w.take(events.Event{Type: events.EventPlanChanged, Payload: events.PlanChangedPayload{TaskID: "card"}})
		for range workLinkTries {
			if w.relink(context.Background()) == nil {
				t.Fatal("a relink of a closed database worked")
			}
		}
	}
	if want := []string{"cards refreshed", "plan"}; !slices.Equal(w.sweepCauses, want) {
		t.Errorf("causes %v, want %v", w.sweepCauses, want)
	}
}
