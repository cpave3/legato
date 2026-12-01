package handofftest

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/events"
)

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
		eventually(t, "word of "+what, func() bool { return toldOf(t, refreshed, taskID) > 0 })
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
	told := 0
	eventually(t, "word of the return and the archive", func() bool { told += toldOf(t, refreshed, taskID); return told >= 2 })
}

// toldOf reads what was told, and says how many told of the card. One that
// names no card is the worker heard again with none of its cards left away,
// which can come at any time after it is back; one of another card is wrong.
func toldOf(t *testing.T, refreshed <-chan events.Event, taskID string) int {
	t.Helper()
	of := 0
	for len(refreshed) > 0 {
		p, _ := (<-refreshed).Payload.(events.CardsPayload)
		switch {
		case len(p.TaskIDs) == 0:
		case len(p.TaskIDs) == 1 && p.TaskIDs[0] == taskID:
			of++
		default:
			t.Errorf("told as %+v, want of the card", p)
		}
	}
	return of
}
