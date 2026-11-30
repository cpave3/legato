package handofftest

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// authorStop is one main-loop Stop of the card's author, as Legato's state
// hook (through the store) and the managed-hooks runner (through the broker)
// report it.
type authorStop struct {
	r       reviewed
	session *store.AgentSession
	payload []byte
}

func (r reviewed) authorStop(t *testing.T, n int) authorStop {
	t.Helper()
	session, err := r.worker.Store.GetAgentSessionByTaskID(context.Background(), r.card)
	if err != nil {
		t.Fatal(err)
	}
	return authorStop{r: r, session: session, payload: []byte(fmt.Sprintf(`{"hook_event_name":"Stop","session_id":"s","transcript_path":"/t","last_assistant_message":"done %d"}`, n))}
}

func (s authorStop) state(t *testing.T) {
	t.Helper()
	hook, err := cli.ParseClaudeHook(s.payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := cli.ApplyClaudeHook(s.r.worker.Store, cli.ClaudeHookReport{TaskID: s.r.card, ExecutionID: s.session.ExecutionID, Hook: hook}, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func (s authorStop) runner(t *testing.T, outcome string) {
	t.Helper()
	ctx := context.Background()
	token := "lgb_" + s.session.ExecutionID
	if err := s.r.worker.Store.SetExecutionBrokerToken(ctx, s.session.ExecutionID, service.HashBrokerToken(token)); err != nil {
		t.Fatal(err)
	}
	id := cli.ManagedHookStopID(s.payload)
	args, _ := json.Marshal(cli.ManagedHooksReport{Event: "stop", StopID: id, Runs: []cli.ManagedHookRun{{Hook: "codeeval", Event: "stop", Outcome: outcome, StopID: id}}})
	if _, err := cli.NewBrokerHandler(s.r.worker.Store, cli.BrokerDeps{})(ctx, broker.Request{Token: token, Op: cli.ManagedHooksOp, Args: args}); err != nil {
		t.Fatal(err)
	}
}

// An author whose Stop its managed hooks check, then block, is not finished:
// no pass starts until a Stop goes through (LEG-727).
func TestAnAuthorWhoseStopIsBlockedIsNotReviewedYet(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.setAuthor(t, "working", nil)
	first := r.authorStop(t, 1)
	if err := r.worker.Store.RecordExecutionManagedHooks(context.Background(), store.ManagedHooksOwner{ExecutionID: first.session.ExecutionID, TaskID: r.card},
		[]store.ExecutionManagedHook{{Name: "codeeval", Events: []string{"stop"}, StopTimeout: 120}}, nil); err != nil {
		t.Fatal(err)
	}
	waits := func(when string) {
		t.Helper()
		r.tick()
		if loop := r.loop(t); loop.Phase != service.ReviewPhaseReady || loop.Pass != 0 {
			t.Fatalf("%s: a pass started: %+v", when, loop)
		}
		if block := r.worker.Reviews.ReviewBlock(context.Background(), r.card); block == nil || block.WaitingOn != service.ReviewWaitingOnAuthorWorking {
			t.Fatalf("%s: block %+v, want it waiting on the author at work", when, block)
		}
	}

	r.finish(t)
	first.state(t)
	waits("the stop is being checked")
	first.runner(t, cli.ManagedHookBlock)
	waits("the stop is blocked")
	second := r.authorStop(t, 2)
	second.runner(t, cli.ManagedHookBlock)
	second.state(t)
	waits("the second stop is blocked, the runner first")
	third := r.authorStop(t, 3)
	third.state(t)
	third.runner(t, cli.ManagedHookPass)
	r.tick()
	if loop := r.loop(t); loop.Phase != service.ReviewPhaseReviewing || loop.Pass != 1 {
		t.Fatalf("the author's stop went through and it is not reviewed: %+v", loop)
	}
}
