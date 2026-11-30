package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// eventually waits for check to hold.
func (f *linkFixture) eventually(what string, check func() bool) {
	f.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if check() {
			return
		}
	}
	f.t.Fatal(what)
}

func (f *linkFixture) owner(kind, id string) string {
	link, err := f.db.GetWorkLink(context.Background(), kind, id)
	if err != nil {
		return ""
	}
	return link.TaskID
}

// Each event that may move a thread links the threads of the task, run or
// pull request it names.
func TestEachEventRelinksWhatItNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		event   events.EventType
		payload any
	}{
		{events.EventCardMoved, map[string]string{"id": "card"}},
		{events.EventCardUpdated, map[string]string{"id": "card"}},
		{events.EventCardUpdated, nil},
		{events.EventCardsRefreshed, nil},
		{events.EventAgentStarted, "card"},
		{events.EventAgentStarted, "card_reviewer"},
		{events.EventAgentCompleted, events.AgentDiedPayload{TaskID: "card"}},
		{events.EventAgentDied, events.AgentDiedPayload{TaskID: "st-1", ParentTaskID: "card"}},
		{events.EventAgentActivityChanged, events.AgentActivityChangedPayload{TaskID: "card"}},
		{events.EventAgentStageChanged, events.AgentStageChangedPayload{TaskID: "card"}},
		{events.EventPRStatusUpdated, events.PRStatusUpdatedPayload{TaskIDs: []string{"card"}}},
		{events.EventPRStatusUpdated, nil},
		{events.EventWorkflowChanged, events.WorkflowChangedPayload{RunID: "wr-1"}},
		{events.EventPlanChanged, events.PlanChangedPayload{TaskID: "card"}},
		{events.EventReviewChanged, events.ReviewChangedPayload{TaskID: "card"}},
		{events.EventApprovalChanged, events.ApprovalChangedPayload{TaskID: "card"}},
		{events.EventOperatorItemsChanged, events.OperatorItemsChangedPayload{TaskID: "card"}},
		{events.EventHandoffChanged, "card"},
		{events.EventDelegationChanged, "card"},
	} {
		t.Run(fmt.Sprintf("%d %+v", tc.event, tc.payload), func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)
			f.task("card")
			f.run("wr-1", "", "")
			f.sweep()
			bus := events.New()
			defer f.links.Watch(context.Background(), bus, func() bool { return true })()
			f.exec(`UPDATE workflow_runs SET related_task_id = 'card'`)
			bus.Publish(events.Event{Type: tc.event, Payload: tc.payload})
			f.eventually("the run was not linked", func() bool { return f.owner("run", "wr-1") == "card" })
		})
	}
}

func TestAPRStatusEventRelinksThePullRequestsItNames(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card", "other")
	f.run("wr-1", "", "")
	f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"}, store.ReviewLoopPR{Number: 7}, store.ReviewLoopPR{Number: 8})
	f.sweep()
	bus := events.New()
	defer f.links.Watch(context.Background(), bus, func() bool { return true })()
	f.track("card", "feat-7", 7)
	f.track("other", "feat-8", 8)
	bus.Publish(events.Event{Type: events.EventPRStatusUpdated, Payload: events.PRStatusUpdatedPayload{PRs: []events.PRRef{{Repo: "Acme/widget", Number: 7}}}})
	f.eventually("the pull request was not linked", func() bool { return f.owner("pr", "acme/widget#7") == "card" })
	if got := f.owner("pr", "acme/widget#8"); got != "" {
		t.Errorf("the pull request the event did not name now belongs to %q", got)
	}
}

// Only the process that serves the broker keeps the links.
func TestAProcessWithoutTheBrokerWritesNoLinks(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	bus := events.New()
	asked := make(chan struct{}, 8)
	defer f.links.Watch(context.Background(), bus, func() bool {
		asked <- struct{}{}
		return false
	})()
	bus.Publish(events.Event{Type: events.EventAgentStarted, Payload: "card"})
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the event was not taken")
	}
	if links, err := f.db.ListWorkLinks(context.Background()); err != nil || len(links) != 0 {
		t.Fatalf("links = %+v, %v; want none", links, err)
	}
}

// A relink that fails keeps what it was of for its next try.
func TestAFailedRelinkIsTriedAgain(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	f.run("wr-1", "", "")
	f.sweep()
	f.exec(`UPDATE workflow_runs SET related_task_id = 'card'`)
	f.exec(`ALTER TABLE work_links RENAME TO work_links_away`)
	bus := events.New()
	tries := 0
	defer f.links.Watch(context.Background(), bus, func() bool {
		// Asked before each try: the second finds the table again.
		if tries++; tries == 2 {
			f.exec(`ALTER TABLE work_links_away RENAME TO work_links`)
		}
		return true
	})()
	bus.Publish(events.Event{Type: events.EventAgentStarted, Payload: "card"})
	f.eventually("the run was not linked by a second try", func() bool { return f.owner("run", "wr-1") == "card" })
}

// After a few tries what it was of is left to a sweep, so it never grows
// without end.
func TestARelinkThatKeepsFailingIsLeftToASweep(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.exec(`ALTER TABLE work_links RENAME TO work_links_away`)
	w := &workWatch{links: f.links, owner: func() bool { return true }}
	w.take(events.Event{Type: events.EventAgentStarted, Payload: "card"})
	for try := 1; try < workLinkTries; try++ {
		if err := w.relink(context.Background()); err == nil {
			t.Fatal("the relink did not fail")
		}
		if len(w.scope.Tasks) != 1 || w.relinkDue == nil || w.sweepDue != nil {
			t.Fatalf("after try %d: %+v, want its scope kept for the next", try, w)
		}
	}
	if err := w.relink(context.Background()); err == nil {
		t.Fatal("the relink did not fail")
	}
	if len(w.scope.Tasks) != 0 || w.relinkDue != nil || w.sweepDue == nil {
		t.Fatalf("after the last try: %+v, want a sweep due and no scope", w)
	}
}
