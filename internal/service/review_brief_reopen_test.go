package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// An acknowledged item can be opened again (the web's Undo and Change): its
// outcome, note and time are cleared, the gate holds on it again and the
// run is told (LEG-778).
func TestAnAcknowledgedBriefItemCanBeOpenedAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	bus := events.New()
	changed := bus.Subscribe(events.EventWorkflowChanged)
	svc := NewReviewService(db, newMockTmux(), bus)
	loopID := briefLoop(t, db, true, "")
	brief := readyBrief(t, db, loopID, "", briefItem("bi-1", "k1", "One"))
	if _, err := svc.SetBriefItemOutcome(ctx, brief.ID, "bi-1", BriefAcknowledged, "fine"); err != nil {
		t.Fatal(err)
	}
	<-changed
	if entries := briefEntries(mustQueue(t, svc)); len(entries) != 1 || entries[0].BriefCount != 0 {
		t.Fatalf("acknowledged %+v", entries)
	}
	view, err := svc.SetBriefItemOutcome(ctx, brief.ID, "bi-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if item := view.Items[0]; item.Outcome != "" || item.OutcomeNote != "" || item.OutcomeAt != "" {
		t.Fatalf("reopened %+v", item)
	}
	if entries := briefEntries(mustQueue(t, svc)); len(entries) != 1 || entries[0].BriefCount != 1 {
		t.Fatalf("the gate does not hold on it again: %+v", entries)
	}
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("the run was not told the item is open again")
	}
}

// Only an acknowledgement given in this brief opens again: a flag already
// went to the review loop, a question to the agent, and a carried outcome
// was given in an earlier revision.
func TestOnlyAnAcknowledgementGivenHereOpensAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, true, "")
	carried := briefItem("bi-4", "k4", "Carried")
	carried.Outcome, carried.CarriedRevision = BriefAcknowledged, 1
	brief := readyBrief(t, db, loopID, "", briefItem("bi-1", "k1", "Open"), briefItem("bi-2", "k2", "Flagged"), briefItem("bi-3", "k3", "Asked"), carried)
	for id, outcome := range map[string]string{"bi-2": BriefFlagged, "bi-3": BriefAsked} {
		if err := db.SetReviewBriefItemOutcome(ctx, brief.ID, id, outcome, "", "operator", "2026-12-01T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{"bi-1": "not acknowledged", "bi-2": "review loop", "bi-3": "agent", "bi-4": "earlier"} {
		if _, err := svc.SetBriefItemOutcome(ctx, brief.ID, id, "", ""); !errors.Is(err, ErrBriefOutcome) || !strings.Contains(err.Error(), want) {
			t.Errorf("reopen %s: %v, want a refusal saying %q", id, err, want)
		}
	}

	// A stale brief takes no outcome, nor the clearing of one.
	stale := briefLoop(t, db, true, "", store.ReviewLoopPR{Number: 13, Branch: "b", Base: "main"})
	old := readyBrief(t, db, stale, "", briefItem("bi-9", "k9", "Nine"))
	if _, err := svc.SetBriefItemOutcome(ctx, old.ID, "bi-9", BriefAcknowledged, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpdateReviewBrief(ctx, old.ID, func(b *store.ReviewBrief) error { b.State = store.ReviewBriefStale; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetBriefItemOutcome(ctx, old.ID, "bi-9", "", ""); !errors.Is(err, ErrBriefStale) {
		t.Fatalf("reopen on a stale brief: %v", err)
	}
}
