package handofftest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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

// managedHooksFolder is a worker's managed hooks: gate and lint.
func managedHooksFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"gate", "lint"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "HOOK.yaml"), []byte("name: "+name+"\ndescription: The "+name+" hook.\nevents:\n  stop: {command: ./stop.sh}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const buildOffs = `schema_version: 2
name: build
title: Build it
description: Builds a handed-off change. Use it for changes.
managed_hooks: {off: [other]}
inputs: {task: {type: task, required: true}}
on:
  handoff:
    inputs: {task: "${{ event.task }}"}
steps:
  - {id: agent, title: Agent, type: handoff.agent, with: {task: "${{ workflow.inputs.task }}", hooks_off: [lint]}}
`

// cardHooks are the off reasons recorded for a worker's card's agent.
func cardHooks(t *testing.T, worker *Worker, card string) map[string][]string {
	t.Helper()
	got, err := worker.Agents.(service.ManagedHooksReader).AgentManagedHooks(context.Background(), card)
	if err != nil {
		t.Fatal(err)
	}
	offs := map[string][]string{}
	for _, hook := range got.Hooks {
		offs[hook.Name] = hook.Off
	}
	return offs
}

// A handed-off agent gets the worker's managed hooks, less what the main
// turned off and, in a handoff workflow, what its step does; a find-out
// gets none (LEG-727).
func TestAHandedOffAgentGetsTheWorkersManagedHooks(t *testing.T) {
	t.Parallel()
	hooksOff := func(names ...string) func(*service.TaskHandoffRequest) {
		return func(r *service.TaskHandoffRequest) { r.HooksOff = names }
	}
	findOut := func(r *service.TaskHandoffRequest) { r.Purpose = service.HandoffFindOut }
	build := func(r *service.TaskHandoffRequest) { r.Workflow = "build" }
	for name, tc := range map[string]struct {
		edits []func(*service.TaskHandoffRequest)
		want  map[string][]string
	}{
		"built-in process":    {nil, map[string][]string{"gate": {}, "lint": {}}},
		"the main's choice":   {[]func(*service.TaskHandoffRequest){hooksOff("gate")}, map[string][]string{"gate": {"off:handoff"}, "lint": {}}},
		"handoff.agent":       {[]func(*service.TaskHandoffRequest){build}, map[string][]string{"gate": {}, "lint": {"off:workflow-step"}}},
		"handoff.agent, both": {[]func(*service.TaskHandoffRequest){build, hooksOff("gate", "lint")}, map[string][]string{"gate": {"off:handoff"}, "lint": {"off:workflow-step", "off:handoff"}}},
		"find out":            {[]func(*service.TaskHandoffRequest){findOut}, map[string][]string{"gate": {"off:find-out"}, "lint": {"off:find-out"}}},
		"find out, in a flow": {[]func(*service.TaskHandoffRequest){findOut, build}, map[string][]string{"gate": {"off:find-out"}, "lint": {"off:workflow-step", "off:find-out"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			worker := StartWorker(t, WorkerOptions{GitHubRepositories: []string{"acme/widget"}, ManagedHooks: managedHooksFolder(t), HandoffWorkflows: map[string]string{"build": buildOffs}})
			main := NewMain(t, MainOptions{Clock: worker.Clock})
			paired := Pair(t, main, worker)
			taskID, _ := localTask(t, main, "Fix it", "", "")
			away, err := handOff(t, main, paired.InstanceID, taskID, tc.edits...)
			if err != nil {
				t.Fatal(err)
			}
			worker.Settle()
			if got := cardHooks(t, worker, away.WorkerTaskID); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("offs = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAResumedHandedOffAgentKeepsTheMainsChoice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{GitHubRepositories: []string{"acme/widget"}, ManagedHooks: managedHooksFolder(t)})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix it", "", "")
	away, err := handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) { r.HooksOff = []string{"gate"} })
	if err != nil {
		t.Fatal(err)
	}
	worker.Settle()
	session, err := worker.Store.GetAgentSessionByTaskID(ctx, away.WorkerTaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.Store.RecordTaskNativeSession(ctx, away.WorkerTaskID, session.ID, session.ExecutionID, "claude-code", "author-conversation", worker.Tmux.Spawned()[0].WorkDir, bridgeStorage(t, "claude-code")); err != nil {
		t.Fatal(err)
	}
	if err := worker.Agents.KillAgent(ctx, away.WorkerTaskID); err != nil {
		t.Fatal(err)
	}
	if err := worker.Handoffs.ResumeAuthor(ctx, away.WorkerTaskID); err != nil {
		t.Fatal(err)
	}
	resumed, err := worker.Store.GetAgentSessionByTaskID(ctx, away.WorkerTaskID)
	if err != nil || resumed.ExecutionID == session.ExecutionID {
		t.Fatalf("resumed %+v, %v", resumed, err)
	}
	if got, want := cardHooks(t, worker, away.WorkerTaskID), (map[string][]string{"gate": {"off:handoff"}, "lint": {}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("offs = %v, want %v", got, want)
	}
}

// A main's choice is never dropped by a worker that does not know it.
func TestAnOlderWorkerRefusesAMainsHooksOff(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", Handler: withoutFeatures(service.HandoffFeatureManagedHooks)})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix it", "", "")
	if _, err := handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) { r.HooksOff = []string{"gate"} }); !errors.Is(err, service.ErrWorkerTooOld) {
		t.Fatalf("err = %v, want the worker too old", err)
	}
	stillHome(t, main, worker, taskID)
}

func TestAWorkerAdvertisesTheManagedHooksItsAgentsGet(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{ManagedHooks: managedHooksFolder(t)})
	if err := worker.managedHooks().SetEnabled(ctx, "lint", false); err != nil {
		t.Fatal(err)
	}
	advert := worker.Handoffs.Advert(ctx)
	want := []service.HandoffAdvertHook{{Name: "gate", Description: "The gate hook.", AgentTools: []string{"claude-code"}}}
	if !advert.Has(service.HandoffFeatureManagedHooks) || !reflect.DeepEqual(advert.ManagedHooks, want) {
		t.Fatalf("advert = %+v", advert.ManagedHooks)
	}
}
