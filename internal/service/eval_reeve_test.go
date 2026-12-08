package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// recordedDelivery stands in for the agent service's delivery: what reached
// which agent address.
type recordedDelivery struct{ sent []string }

func (d *recordedDelivery) QueueMessageTo(_ context.Context, address, message string) error {
	d.sent = append(d.sent, address+": "+message)
	return nil
}

// agentOfATrial makes a trial's world with answers and an agent of the trial
// on its task, marked eval, and returns the world and the agent's
// execution.
func agentOfATrial(t *testing.T, f *evalWorldFixture, answers []workflowengine.ReeveAnswer) (EvalWorld, string) {
	t.Helper()
	f.write(t, "repo/README.md", "hello\n")
	world, err := f.worlds.Make(context.Background(), f.request(workflowengine.EvalCase{Name: "asks",
		Fixture: workflowengine.Fixture{Files: "repo", Reeve: answers}}))
	if err != nil {
		t.Fatal(err)
	}
	execution := "ex-trial-agent"
	if err := f.db.CreateExecution(context.Background(), store.Execution{ID: execution, Kind: "workflow_agent", Status: store.ExecutionRunning, StartedAt: time.Now().UTC(),
		TaskID: world.TaskID, ExecutionTaskID: world.TaskID}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetExecutionEvalMark(context.Background(), execution, store.ExecutionEvalTrial); err != nil {
		t.Fatal(err)
	}
	return world, execution
}

// A trial's agent that asks the Reeve gets the scripted answer through the
// agent's own message delivery, tagged [legato reeve]: the first scripted
// match ignoring case, else the default. Each question is recorded with
// its answer; nothing reaches the real Reeve and no wait on it opens.
func TestTheReeveStandInAnswersATrialsQuestionsFromItsScript(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	world, execution := agentOfATrial(t, f, []workflowengine.ReeveAnswer{
		{Match: "deploy", Text: "Deploy on Tuesdays."}, {Text: "Ask the operator later.", Default: true}})
	delivery := &recordedDelivery{}
	reeve := NewEvalReeve(f.db, delivery)
	ctx := context.Background()

	for _, question := range []string{"When should I DEPLOY this?", "What colour is the button?"} {
		if _, err := reeve.Ask(ctx, world.TaskID, execution, question); err != nil {
			t.Fatalf("ask %q: %v", question, err)
		}
	}
	want := []string{execution + ": [legato reeve] Deploy on Tuesdays.", execution + ": [legato reeve] Ask the operator later."}
	if strings.Join(delivery.sent, "\n") != strings.Join(want, "\n") {
		t.Fatalf("delivered %q, want %q", delivery.sent, want)
	}
	asked, err := f.db.EvalReeveQuestions(ctx, world.Trial)
	if err != nil || len(asked) != 2 {
		t.Fatalf("questions %+v %v", asked, err)
	}
	if asked[0].Question != "When should I DEPLOY this?" || asked[0].Matched != store.EvalReeveMatched || !asked[0].Delivered ||
		asked[1].Matched != store.EvalReeveDefault || asked[1].ExecutionID != execution {
		t.Fatalf("questions %+v", asked)
	}
	if waits, err := f.db.OpenReeveWaits(ctx); err != nil || len(waits) != 0 {
		t.Fatalf("open Reeve waits %+v %v", waits, err)
	}
	if events, err := f.db.ListReeveWatchEvents(ctx, 10); err != nil || len(events) != 0 {
		t.Fatalf("the real Reeve was told %+v %v", events, err)
	}
}

// With nothing scripted that fits, the question is recorded unanswered and
// nothing is made up for the agent.
func TestTheReeveStandInInventsNoAnswer(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	world, execution := agentOfATrial(t, f, []workflowengine.ReeveAnswer{{Match: "deploy", Text: "Tuesdays."}})
	delivery := &recordedDelivery{}
	if _, err := NewEvalReeve(f.db, delivery).Ask(context.Background(), world.TaskID, execution, "Which colour?"); err != nil {
		t.Fatal(err)
	}
	if len(delivery.sent) != 0 {
		t.Fatalf("delivered %q", delivery.sent)
	}
	asked, _ := f.db.EvalReeveQuestions(context.Background(), world.Trial)
	if len(asked) != 1 || asked[0].Matched != store.EvalReeveUnanswered || asked[0].Answer != "" {
		t.Fatalf("questions %+v", asked)
	}
}

// An agent that is no trial's is never answered by the stand-in, and the
// question goes nowhere: the stand-in fails closed.
func TestTheReeveStandInRefusesAnAgentOfNoTrial(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	ctx := context.Background()
	if err := f.db.CreateTask(ctx, store.Task{ID: "plain1", Title: "plain", Status: "Backlog", CreatedAt: time.Now().UTC().Format(time.RFC3339),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.CreateExecution(ctx, store.Execution{ID: "ex-plain", Kind: "workflow_agent", Status: store.ExecutionRunning, StartedAt: time.Now().UTC(), TaskID: "plain1", ExecutionTaskID: "plain1"}); err != nil {
		t.Fatal(err)
	}
	delivery := &recordedDelivery{}
	if _, err := NewEvalReeve(f.db, delivery).Ask(ctx, "plain1", "ex-plain", "hello?"); err == nil {
		t.Fatal("a plain agent was answered by the stand-in")
	}
	if len(delivery.sent) != 0 {
		t.Fatalf("delivered %q", delivery.sent)
	}
}

// Tearing a world down removes its script and keeps its questions.
func TestTearingDownAWorldKeepsItsReeveQuestions(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	world, execution := agentOfATrial(t, f, []workflowengine.ReeveAnswer{{Text: "Yes.", Default: true}})
	ctx := context.Background()
	if _, err := NewEvalReeve(f.db, &recordedDelivery{}).Ask(ctx, world.TaskID, execution, "May I?"); err != nil {
		t.Fatal(err)
	}
	if err := f.worlds.TearDown(ctx, world.Trial); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := f.db.EvalReeveScript(ctx, world.Trial); err != nil || ok {
		t.Fatalf("script kept: %v %v", ok, err)
	}
	if asked, _ := f.db.EvalReeveQuestions(ctx, world.Trial); len(asked) != 1 {
		t.Fatalf("questions %+v", asked)
	}
}
