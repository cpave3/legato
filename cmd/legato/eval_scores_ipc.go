package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// ipcEvalScoresChanged tells the other Legato processes of eval scores
// written or superseded in this one (LEG-934), as work items are told:
// Content is evalScoresTold as JSON, with the instance whose scores they
// are, since a broadcast reaches every Legato of the user.
const ipcEvalScoresChanged = "eval_scores_changed"

type evalScoresTold struct {
	Instance string   `json:"instance"`
	RunIDs   []string `json:"run_ids,omitempty"`
	Evals    []string `json:"evals,omitempty"`
	Resync   bool     `json:"resync,omitempty"`
}

// evalScoresTeller tells the other processes of scores written here
// (EvalScoringOptions.Tell), one message after another: what is told while
// one is sent goes as one message. The writer never waits. A goroutine
// sends only while there is something to send, so an idle teller holds
// none: a process builds one for each EvalScoring it makes. ctx bounds the
// sends; once it is done nothing more is sent. Nil sends nothing.
func evalScoresTeller(ctx context.Context, db *store.Store, send func(context.Context, ipc.Message)) func(events.EvalScoresChangedPayload) {
	if send == nil {
		return nil
	}
	instance, err := service.InstanceID(ctx, db)
	if err != nil {
		log.Printf("evals: other processes are not told of scores: %v", err)
		return nil
	}
	t := &scoresTeller{ctx: ctx, instance: instance, send: send}
	return t.tell
}

type scoresTeller struct {
	ctx      context.Context
	instance string
	send     func(context.Context, ipc.Message)

	mu sync.Mutex
	// told is what waits to be sent; sending says a goroutine sends it.
	told    *events.EvalScoresChangedPayload
	sending bool
}

func (t *scoresTeller) tell(p events.EvalScoresChangedPayload) {
	t.mu.Lock()
	if t.told != nil {
		p = scoresToldTogether(*t.told, p)
	}
	t.told = &p
	start := !t.sending
	t.sending = true
	t.mu.Unlock()
	if start {
		go t.run()
	}
}

// run sends what is told until nothing waits, then ends.
func (t *scoresTeller) run() {
	for {
		t.mu.Lock()
		p := t.told
		t.told = nil
		if p == nil || t.ctx.Err() != nil {
			t.sending = false
			t.mu.Unlock()
			return
		}
		t.mu.Unlock()
		told := evalScoresTold{Instance: t.instance, RunIDs: p.RunIDs, Evals: p.Evals, Resync: p.Resync}
		if raw, err := json.Marshal(told); err == nil {
			t.send(t.ctx, ipc.Message{Type: ipcEvalScoresChanged, Content: string(raw), PID: os.Getpid()})
		}
	}
}

// scoresToldTogether is two messages as one: their runs and evals, or a
// resync when either is one or they name too many runs.
func scoresToldTogether(first, then events.EvalScoresChangedPayload) events.EvalScoresChangedPayload {
	both := events.EvalScoresChangedPayload{
		RunIDs: slices.Concat(first.RunIDs, then.RunIDs),
		Evals:  slices.Concat(first.Evals, then.Evals),
		Resync: first.Resync || then.Resync,
	}
	for _, list := range []*[]string{&both.RunIDs, &both.Evals} {
		slices.Sort(*list)
		*list = slices.Compact(*list)
	}
	return service.LimitEvalScores(both)
}

// evalScoresHearer puts on bus the scores other processes of this Legato
// told of: not this process's own message, nor another Legato's, nor one
// that cannot be read. It says whether a message was of scores.
func evalScoresHearer(db *store.Store, bus *events.Bus) func(ipc.Message) bool {
	instance, err := service.InstanceID(context.Background(), db)
	// codeeval-ignore lost-errors/log-and-continue: without this Legato's instance ID no message can be told as its own, so the hearer below (which checks err) hears none, the safe side; scores are read again on the next fetch
	if err != nil {
		log.Printf("evals: other processes' scores are not heard: %v", err)
	}
	return func(msg ipc.Message) bool {
		if msg.Type != ipcEvalScoresChanged {
			return false
		}
		var told evalScoresTold
		if err == nil && json.Unmarshal([]byte(msg.Content), &told) == nil && told.Instance == instance && told.Instance != "" && msg.PID != os.Getpid() {
			bus.Publish(events.Event{Type: events.EventEvalScoresChanged, At: time.Now(),
				Payload: events.EvalScoresChangedPayload{RunIDs: told.RunIDs, Evals: told.Evals, Resync: told.Resync}})
		}
		return true
	}
}
