package main

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// One process's web server says who is on Mission Control, again while it
// holds, and another process of the same Legato hears it.
func TestWhoIsOnMissionControlIsToldToTheOtherProcesses(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, other := storetest.New(t), storetest.New(t)
	sent := make(chan ipc.Message, 64)
	here, there, elsewhere := service.NewMissionPresence(nil), service.NewMissionPresence(nil), service.NewMissionPresence(nil)
	tell := missionTeller(ctx, db, here, 20*time.Millisecond, func(_ context.Context, m ipc.Message) { sent <- m })
	hear, foreign := missionHearer(db, there), missionHearer(other, elsewhere)
	next := func() {
		t.Helper()
		select {
		case m := <-sent:
			if !hear(m) {
				t.Fatalf("not taken: %+v", m)
			}
			m.PID++ // another process's
			hear(m)
			foreign(m)
		case <-time.After(5 * time.Second):
			t.Fatal("nothing told")
		}
	}
	tell(true)
	next()
	if !here.On() || !there.On() || elsewhere.On() {
		t.Errorf("on: here %t, there %t, another Legato %t", here.On(), there.On(), elsewhere.On())
	}
	next() // again, while it holds
	tell(false)
	for deadline := time.Now().Add(5 * time.Second); there.On() && time.Now().Before(deadline); {
		next()
	}
	if here.On() || there.On() {
		t.Error("left, but counts")
	}
	if hear(ipc.Message{Type: "cards_changed"}) {
		t.Error("took another message")
	}
}
