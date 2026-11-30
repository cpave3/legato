package handofftest

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/events"
)

// toldOfCard waits for times events of the card, and fails on one of another
// card or of any. One of no card may come at any point: the worker heard, once
// nothing is away on it.
func toldOfCard(t *testing.T, refreshed <-chan events.Event, taskID, what string, times int) {
	t.Helper()
	n := 0
	eventually(t, "word of "+what, func() bool {
		for len(refreshed) > 0 {
			p, ok := (<-refreshed).Payload.(events.CardsPayload)
			if ok && p.TaskIDs != nil && len(p.TaskIDs) == 0 {
				continue
			}
			if !ok || len(p.TaskIDs) != 1 || p.TaskIDs[0] != taskID {
				t.Errorf("%s was told as %#v, want of the card", what, p)
			}
			n++
		}
		return n >= times
	})
}

// A worker that goes down and comes back, and the Drop owed it, are told of
// the cards away on it, not of every card.
func TestWhatBecomesOfAWorkerIsToldOfItsCards(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1"})
	main := liveMain(t, worker)
	paired := Pair(t, main, worker)
	main.StartConnections()
	taskID, away := awayOn(t, main, worker, paired.InstanceID, "Fix it")
	eventually(t, "a row", func() bool { return mainAway(t, main, taskID).View == "idle" })
	refreshed := main.Bus.Subscribe(events.EventCardsRefreshed)
	told := func(what string) {
		t.Helper()
		toldOfCard(t, refreshed, taskID, what, 1)
	}
	unreachable(t, main, worker, paired.InstanceID, taskID)
	told("the worker unreachable")
	if _, err := main.Handoffs.TakeBack(ctx, taskID); err != nil {
		t.Fatal(err)
	}
	told("the card taken back")
	worker.Restart()
	eventually(t, "the drop on the worker", func() bool { return workerHandoff(t, worker, main, away.HandoffID).ClosedAt != nil })
	eventually(t, "nothing owed", func() bool {
		owes, err := main.Handoffs.Owes(ctx, paired.InstanceID)
		return err == nil && !owes
	})
	told("the drop")
}

// A worker with no card away on it that is heard again is told of as no card,
// not as any card.
func TestAWorkerHeardAgainWithNoCardsAwayIsToldOfAsNone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1"})
	main := liveMain(t, worker)
	paired := Pair(t, main, worker)
	main.Workers.MarkUnreachable(ctx, paired.InstanceID)
	refreshed := main.Bus.Subscribe(events.EventCardsRefreshed)
	// No connection runs, so this pulls the worker itself and all it
	// publishes is published when it returns.
	if err := main.Connections.SyncWorkers(ctx); err != nil {
		t.Fatal(err)
	}
	if len(refreshed) != 1 {
		t.Fatalf("told %d times, want once", len(refreshed))
	}
	if p, ok := (<-refreshed).Payload.(events.CardsPayload); !ok || p.TaskIDs == nil || len(p.TaskIDs) != 0 {
		t.Errorf("told as %+v, want of no card", p)
	}
}

// So is the second step of a return that went unanswered.
func TestAnOwedArchiveIsToldOfItsCard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	drops := &dropper{}
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", Handler: drops.handler})
	main := liveMain(t, worker)
	paired := Pair(t, main, worker)
	main.StartConnections()
	taskID, away, _ := workedOn(t, main, worker, paired.InstanceID, "Done")
	eventually(t, "done on the main", func() bool { return mainAway(t, main, taskID).View == "done" })
	drops.dropNext("archive", 1)
	refreshed := main.Bus.Subscribe(events.EventCardsRefreshed)
	if _, err := main.Handoffs.Return(ctx, taskID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the card archived on the worker", func() bool { return workerHandoff(t, worker, main, away.HandoffID).ClosedAt != nil })
	eventually(t, "nothing owed", func() bool {
		owes, err := main.Handoffs.Owes(ctx, paired.InstanceID)
		return err == nil && !owes
	})
	toldOfCard(t, refreshed, taskID, "the return and the archive", 2)
}
