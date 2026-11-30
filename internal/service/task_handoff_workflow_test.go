package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// fakeHandoffRuns is a worker's handoff workflows: definitions parsed from
// trigger lines, and the runs a handoff starts and cancels.
type fakeHandoffRuns struct {
	set       workflowengine.HandoffSet
	started   []HandoffRunStart
	cancelled []string
	fail      error
}

func (f *fakeHandoffRuns) HandoffWorkflows(context.Context) workflowengine.HandoffSet { return f.set }
func (f *fakeHandoffRuns) StartHandoffRun(_ context.Context, start HandoffRunStart) (string, error) {
	f.started = append(f.started, start)
	if f.fail != nil {
		return "", f.fail
	}
	return "wr-1", nil
}
func (f *fakeHandoffRuns) CancelHandoffRun(_ context.Context, runID, _ string) error {
	f.cancelled = append(f.cancelled, runID)
	return nil
}

func handoffWorkflowDefinition(t *testing.T, name, trigger string) *workflowengine.Definition {
	t.Helper()
	data := "schema_version: 2\nname: " + name + "\ntitle: " + strings.ToUpper(name[:1]) + name[1:] + "\ndescription: Runs a handed-off task here. Use it for every handoff.\ninputs: {task: {type: task, required: true}}\non:\n  handoff:\n" + trigger +
		"    inputs: {task: \"${{ event.task }}\"}\nsteps:\n  - {id: a, title: A, type: task.note, with: {task: \"${{ workflow.inputs.task }}\", body: hi}}\n"
	definition, err := workflowengine.Parse(name+".yaml", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

type handoffWorkflowFixture struct {
	ctx    context.Context
	db     *store.Store
	svc    *HandoffWorkerService
	agents *capturedHandoffAgents
	runs   *fakeHandoffRuns
	start  func()
}

func newHandoffWorkflowFixture(t *testing.T, definitions ...*workflowengine.Definition) *handoffWorkflowFixture {
	t.Helper()
	ctx := context.Background()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "handoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.CreateColumnMapping(ctx, store.ColumnMapping{ColumnName: "Doing"}); err != nil {
		t.Fatal(err)
	}
	claude := hooks.NewClaudeCodeAdapter("legato")
	agents := &capturedHandoffAgents{AgentService: NewAgentService(db, newMockTmux(), t.TempDir(), AgentServiceOptions{Adapter: claude, Adapters: map[string]AIToolAdapter{"claude-code": claude}}),
		defaults: NewWorkDefaults{Agent: "claude-code"}}
	runs := &fakeHandoffRuns{set: workflowengine.HandoffWorkflows(definitions)}
	f := &handoffWorkflowFixture{ctx: ctx, db: db, agents: agents, runs: runs}
	f.svc = NewHandoffWorkerService(db, HandoffWorkerOptions{Agents: agents, Repositories: captureHandoffRepos{}, Sandbox: func() bool { return true },
		Run: func(fn func()) { f.start = fn }})
	f.svc.SetWorkflows(runs)
	return f
}

func (f *handoffWorkflowFixture) accept(t *testing.T, workflow, purpose string) (*store.Handoff, error) {
	t.Helper()
	call := HandoffCall{HandoffID: "h-1", MainTaskID: "T1", Title: "Do work", Purpose: purpose, Kind: HandoffNewBranch, Repo: "acme/widget", Branch: "legato/T1", Workflow: workflow}
	if _, _, err := f.svc.Accept(f.ctx, HandoffMain{InstanceID: "srv-main", Name: "workstation"}, call); err != nil {
		return nil, err
	}
	f.start()
	return f.db.GetHandoff(f.ctx, "srv-main", "h-1")
}

// A handoff that names a workflow starts its run with the event, in place
// of the built-in agent, and is in progress with the run recorded.
func TestAHandoffNamingAWorkflowStartsItsRun(t *testing.T) {
	t.Parallel()
	f := newHandoffWorkflowFixture(t, handoffWorkflowDefinition(t, "build", ""), handoffWorkflowDefinition(t, "deliver", "    default: true\n"))
	h, err := f.accept(t, "build", HandoffMakeChange)
	if err != nil {
		t.Fatal(err)
	}
	if h.Workflow != "build" || h.WorkflowRunID != "wr-1" || h.State != store.HandoffInProgress {
		t.Fatalf("handoff = %+v", h)
	}
	if len(f.agents.spawned) != 0 {
		t.Fatalf("the built-in agent started too: %+v", f.agents.spawned)
	}
	if len(f.runs.started) != 1 {
		t.Fatalf("runs = %+v", f.runs.started)
	}
	start := f.runs.started[0]
	event := start.Event
	if start.Definition.Name != "build" || start.TaskID != h.TaskID || event["task"] != h.TaskID || event["repo"] != "acme/widget" || event["branch"] != "legato/T1" ||
		event["kind"] != HandoffNewBranch || event["purpose"] != HandoffMakeChange || event["agent_kind"] != "claude-code" || event["handoff_id"] != "h-1" {
		t.Fatalf("start = %+v", start)
	}
	main, _ := event["main"].(map[string]any)
	review, _ := event["review"].(map[string]any)
	if main["name"] != "workstation" || main["instance_id"] != "srv-main" || review["enabled"] != false {
		t.Fatalf("main = %+v, review = %+v", main, review)
	}
}

func TestAHandoffNamingNoWorkflowRunsTheDefault(t *testing.T) {
	t.Parallel()
	f := newHandoffWorkflowFixture(t, handoffWorkflowDefinition(t, "build", ""), handoffWorkflowDefinition(t, "deliver", "    default: true\n"))
	h, err := f.accept(t, "", HandoffMakeChange)
	if err != nil {
		t.Fatal(err)
	}
	if h.Workflow != "deliver" || len(f.runs.started) != 1 || len(f.agents.spawned) != 0 {
		t.Fatalf("handoff = %+v, runs %+v, agents %+v", h, f.runs.started, f.agents.spawned)
	}
}

// With no default, or a default that does not take the handoff's purpose,
// the built-in process runs as before.
func TestAHandoffWithNoDefaultWorkflowGetsTheBuiltInProcess(t *testing.T) {
	t.Parallel()
	for name, definitions := range map[string][]*workflowengine.Definition{
		"none":               nil,
		"no default":         {handoffWorkflowDefinition(t, "build", "")},
		"default for others": {handoffWorkflowDefinition(t, "build", "    default: true\n    purposes: [find-out]\n")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newHandoffWorkflowFixture(t, definitions...)
			h, err := f.accept(t, "", HandoffMakeChange)
			if err != nil {
				t.Fatal(err)
			}
			if h.Workflow != "" || len(f.runs.started) != 0 || len(f.agents.spawned) != 1 {
				t.Fatalf("handoff = %+v, runs %+v, agents %+v", h, f.runs.started, f.agents.spawned)
			}
			if !strings.Contains(f.agents.spawned[0].Assignment, "Move the task to Done") {
				t.Fatalf("the built-in brief changed: %s", f.agents.spawned[0].Assignment)
			}
		})
	}
}

func TestAHandoffNamingAWorkflowTheWorkerCannotRunIsRefused(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ workflow, purpose, code, want string }{
		"unknown":          {"nope", HandoffMakeChange, "unknown_workflow", "build"},
		"purpose excluded": {"build", HandoffFindOut, "workflow_purpose", "make-change"},
		"not a handoff":    {"other", HandoffMakeChange, "unknown_workflow", "build"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newHandoffWorkflowFixture(t, handoffWorkflowDefinition(t, "build", "    purposes: [make-change]\n"))
			_, err := f.accept(t, tc.workflow, tc.purpose)
			var he *HandoffError
			if !errors.As(err, &he) || he.Code != tc.code || !strings.Contains(he.Message, tc.want) {
				t.Fatalf("err = %v", err)
			}
			if _, err := f.db.GetHandoff(f.ctx, "srv-main", "h-1"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("a refused handoff made a record: %v", err)
			}
		})
	}
}

func TestAWorkflowThatFailsToStartFailsTheHandoff(t *testing.T) {
	t.Parallel()
	f := newHandoffWorkflowFixture(t, handoffWorkflowDefinition(t, "build", ""))
	f.runs.fail = errors.New("workflow build needs input repo")
	h, err := f.accept(t, "build", HandoffMakeChange)
	if err != nil {
		t.Fatal(err)
	}
	if h.State != store.HandoffFailed || !strings.Contains(h.Failure, "workflow build needs input repo") {
		t.Fatalf("handoff = %+v", h)
	}
}

func TestReturningAHandoffCancelsItsWorkflowRun(t *testing.T) {
	t.Parallel()
	f := newHandoffWorkflowFixture(t, handoffWorkflowDefinition(t, "build", ""))
	if _, err := f.accept(t, "build", HandoffMakeChange); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Return(f.ctx, "srv-main", "h-1"); err != nil {
		t.Fatal(err)
	}
	// Every way a handoff ends cancels it; a run cancelled already is left.
	if len(f.runs.cancelled) == 0 || f.runs.cancelled[0] != "wr-1" {
		t.Fatalf("cancelled = %v", f.runs.cancelled)
	}
}

func TestAWorkerAdvertisesItsHandoffWorkflows(t *testing.T) {
	t.Parallel()
	f := newHandoffWorkflowFixture(t, handoffWorkflowDefinition(t, "deliver", "    default: true\n    purposes: [make-change]\n"), handoffWorkflowDefinition(t, "build", ""))
	advert := f.svc.Advert(f.ctx)
	if !advert.Has(HandoffFeatureWorkflow) || len(advert.Workflows) != 2 {
		t.Fatalf("advert = %+v", advert)
	}
	build, deliver := advert.Workflows[0], advert.Workflows[1]
	if build.Name != "build" || build.Default || len(build.Purposes) != 0 || strings.Join(build.Inputs, ",") != "task" ||
		deliver.Name != "deliver" || !deliver.Default || deliver.Title != "Deliver" || !strings.Contains(deliver.Description, "Runs a handed-off task here") || strings.Join(deliver.Purposes, ",") != "make-change" {
		t.Fatalf("workflows = %+v", advert.Workflows)
	}
	none := newHandoffWorkflowFixture(t)
	if got := none.svc.Advert(none.ctx).Workflows; got == nil || len(got) != 0 {
		t.Fatalf("a worker with none advertises %#v", got)
	}
}

// A start that began before (a worker that stopped after its run started,
// before it recorded the run) finds that run again by the handoff's key.
func TestStartingAHandoffRunAgainFindsTheFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	createTask(t, db, "card-1")
	definition := handoffWorkflowDefinition(t, "build", "")
	executor := &fakeWorkflowExecutor{typeName: "task.note", result: WorkflowExecutionResult{Status: "succeeded"}}
	coordinator := NewWorkflowTriggerCoordinator(db, NewWorkflowService(db, []WorkflowExecutor{executor}), func() workflowengine.DiscoveryResult {
		return workflowengine.DiscoveryResult{Definitions: []*workflowengine.Definition{definition}}
	})
	start := HandoffRunStart{Definition: definition, Key: "srv-main/h-1", TaskID: "card-1", Event: map[string]any{"task": "card-1"}}
	first, err := coordinator.StartHandoffRun(ctx, start)
	if err != nil || first == "" {
		t.Fatalf("first start = %q, %v", first, err)
	}
	again, err := coordinator.StartHandoffRun(ctx, start)
	if err != nil || again != first || len(executor.starts) != 1 {
		t.Fatalf("again = %q, %v (first %q, %d starts)", again, err, first, len(executor.starts))
	}
}
