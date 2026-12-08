package main

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// Scores written in the process that serves the broker reach the other
// processes of the same Legato on their buses, whence their web servers send
// them on (LEG-934).
func TestScoresWrittenInOneProcessAreHeardInAnother(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := storetest.New(t)
	sent := make(chan ipc.Message, 4)
	scoring := service.NewEvalScoring(db, service.EvalScoringOptions{Tell: evalScoresTeller(ctx, db, func(_ context.Context, m ipc.Message) { sent <- m })})
	if err := scoring.Write(ctx, store.EvalScore{RunID: "run-1", ScorerName: "issues", ScorerDigest: "d", EvalName: "health", Status: "unknown", Type: "pass"}); err != nil {
		t.Fatal(err)
	}
	msg := <-sent
	if msg.Type != ipcEvalScoresChanged {
		t.Fatalf("sent %+v", msg)
	}

	// Its own message is taken, and not acted on.
	own := events.New()
	ownHeard := own.Subscribe(events.EventEvalScoresChanged)
	if !evalScoresHearer(db, own)(msg) || len(ownHeard) != 0 {
		t.Fatal("a process acted on its own message")
	}
	// Another process of this Legato puts it on its bus.
	theirs := events.New()
	heard := theirs.Subscribe(events.EventEvalScoresChanged)
	msg.PID++
	if !evalScoresHearer(db, theirs)(msg) {
		t.Fatal("left to another handler")
	}
	p, ok := drainEvent(t, heard).Payload.(events.EvalScoresChangedPayload)
	if !ok || !slices.Equal(p.RunIDs, []string{"run-1"}) || !slices.Equal(p.Evals, []string{"health"}) {
		t.Fatalf("heard %+v", p)
	}

	// Another data folder's, or a message that cannot be read, is taken and
	// dropped.
	other := storetest.New(t)
	for name, m := range map[string]ipc.Message{
		"another Legato's": msg,
		"not a payload":    {Type: ipcEvalScoresChanged, Content: "run-1", PID: -1},
	} {
		if !evalScoresHearer(other, theirs)(m) || len(heard) != 0 {
			t.Errorf("%s was heard", name)
		}
	}
	if evalScoresHearer(db, theirs)(ipc.Message{Type: "task_update"}) {
		t.Error("took a message that is not of scores")
	}
}

// Scores told while one message is sent go as one, naming every run.
func TestScoresToldWhileOneIsSentGoAsOne(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sending, release, sent := make(chan struct{}), make(chan struct{}), make(chan evalScoresTold, 4)
	tell := evalScoresTeller(ctx, storetest.New(t), func(_ context.Context, m ipc.Message) {
		sending <- struct{}{}
		<-release
		var told evalScoresTold
		if err := json.Unmarshal([]byte(m.Content), &told); err != nil {
			t.Error(err)
		}
		sent <- told
	})
	tell(events.EvalScoresChangedPayload{RunIDs: []string{"a"}, Evals: []string{"e1"}})
	<-sending
	tell(events.EvalScoresChangedPayload{RunIDs: []string{"c"}, Evals: []string{"e2"}})
	tell(events.EvalScoresChangedPayload{RunIDs: []string{"b", "c"}, Evals: []string{"e1"}})
	close(release)
	<-sending
	first, second := <-sent, <-sent
	if !slices.Equal(first.RunIDs, []string{"a"}) || !slices.Equal(second.RunIDs, []string{"b", "c"}) || !slices.Equal(second.Evals, []string{"e1", "e2"}) || second.Instance == "" {
		t.Fatalf("sent %+v then %+v", first, second)
	}
}
