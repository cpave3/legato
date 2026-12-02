package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// fakePlanAuthor is the author's agent, as plan.publish reaches it.
type fakePlanAuthor struct {
	mu       sync.Mutex
	running  bool
	resumed  int
	messages []string
	to       []string
}

func (f *fakePlanAuthor) AgentSessionInSlot(_ context.Context, taskID, slot string) (*store.AgentSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.running {
		return nil, store.ErrNotFound
	}
	return &store.AgentSession{TaskID: taskID}, nil
}

func (f *fakePlanAuthor) ResumeAgentInSlot(_ context.Context, taskID, slot string) (*store.AgentSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = true
	f.resumed++
	return &store.AgentSession{TaskID: taskID}, nil
}

func (f *fakePlanAuthor) PromptAgent(_ context.Context, agentID, prompt string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.to = append(f.to, agentID)
	f.messages = append(f.messages, prompt)
	return nil
}

type planPublishFixture struct {
	workflows *WorkflowService
	plans     *PlanService
	author    *fakePlanAuthor
	path      string
	// rawPath, when set, is published as it is, not as an output.
	rawPath string
	// between runs after the writer's file is collected and before the
	// publish step starts.
	between func()
	// outputPath is the writer's file output, relative to its folder:
	// spec.md unless a test names another.
	outputPath string
}

func (f *planPublishFixture) output() string {
	if f.outputPath != "" {
		return f.outputPath
	}
	return "spec.md"
}

func newPlanPublishFixture(t *testing.T) *planPublishFixture {
	t.Helper()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	createTask(t, db, "AG-123")
	plans := NewPlanService(db, nil, nil)
	author := &fakePlanAuthor{}
	workDir := t.TempDir()
	writer := &fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: "waiting_agent", WorkingDir: workDir}}
	f := &planPublishFixture{plans: plans, author: author}
	between := &callbackExecutor{typeName: "file.remove", run: func() {
		if f.between != nil {
			f.between()
		}
	}}
	workflows := NewWorkflowServiceWithOutputs(db, []WorkflowExecutor{writer, between, NewPlanPublishExecutor(plans, db, author, ""), NewTaskContextExecutor(NewBoardService(db, nil))}, t.TempDir())
	path := filepath.Join(workDir, "spec.md")
	if err := os.WriteFile(path, []byte("# AG-123 spec\n\nThe store is SQLite.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.workflows, f.path = workflows, path
	return f
}

// callbackExecutor runs a function as its step, and succeeds.
type callbackExecutor struct {
	typeName string
	run      func()
}

func (c *callbackExecutor) Type() string { return c.typeName }
func (c *callbackExecutor) Start(context.Context, ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	c.run()
	return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{}}, nil
}
func (c *callbackExecutor) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

func (f *planPublishFixture) start(t *testing.T, with string) *store.WorkflowRunView {
	t.Helper()
	yaml := `schema_version: 2
name: publish
title: Publish
steps:
  - id: write
    title: Write the spec
    type: agent.run
    with: {prompt: write}
    outputs:
      spec: {type: file, path: ` + f.output() + `}
  - id: between
    title: Between the writer and the publisher
    type: file.remove
    with: {working_dir: /nonexistent, path: x}
  - id: publish
    title: Publish the spec
    type: plan.publish
    with: {task: AG-123, name: AG-123 spec, kind: spec, body_path: "` + f.bodyPath() + `", ` + with + `}
  - id: after
    title: After
    type: task.context
    with: {task: AG-123}
`
	def, err := workflowengine.Parse("publish.yaml", []byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.workflows.Start(context.Background(), def, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The writer completes with its file; the publish step starts then.
	_, _ = f.workflows.Complete(context.Background(), view.Run.ID, "write", view.Attempts[0].ID, nil, map[string]string{"spec": f.output()})
	return view
}

// bodyPath is the publish step's body_path: the writer's file output,
// unless a test names a path of its own.
func (f *planPublishFixture) bodyPath() string {
	if f.rawPath != "" {
		return f.rawPath
	}
	return "${{ steps.write.outputs.spec.path }}"
}

func TestPlanPublishWithNoApprovalSucceedsAtOnce(t *testing.T) {
	t.Parallel()
	f := newPlanPublishFixture(t)
	view := f.start(t, "approval: none")
	status, after := stepStatus(t, f.workflows, view.Run.ID, "publish")
	if status != "succeeded" || after.Run.Status != "succeeded" {
		t.Fatalf("step = %s, run = %s", status, after.Run.Status)
	}
	outputs := stepOutputs(t, after, "publish")
	if outputs["plan_id"] != "pl-AG-123-AG-123 spec" || outputs["revision"] != float64(1) || outputs["url"] != "/plans/pl-AG-123-AG-123 spec" {
		t.Fatalf("outputs = %v", outputs)
	}
	plan, err := f.plans.Resolve(context.Background(), "AG-123", "AG-123 spec")
	if err != nil || plan.Status != store.PlanStatusPublished || plan.Kind != store.PlanKindSpec {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	if queue, _ := f.plans.Queue(context.Background()); len(queue) != 0 {
		t.Fatalf("queue = %+v", queue)
	}
}

func TestPlanPublishWithApprovalWaitsForTheVerdict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newPlanPublishFixture(t)
	view := f.start(t, "approval: required")
	if status, _ := stepStatus(t, f.workflows, view.Run.ID, "publish"); status != WorkflowStepWaiting {
		t.Fatalf("step = %s, want waiting", status)
	}
	if queue, _ := f.plans.Queue(ctx); len(queue) != 1 {
		t.Fatalf("queue = %+v, want the plan proposed", queue)
	}
	if err := f.workflows.CheckPlanPublishes(ctx); err != nil {
		t.Fatal(err)
	}
	if status, _ := stepStatus(t, f.workflows, view.Run.ID, "publish"); status != WorkflowStepWaiting {
		t.Fatalf("step = %s with no verdict yet", status)
	}
	if err := f.plans.Approve(ctx, "pl-AG-123-AG-123 spec"); err != nil {
		t.Fatal(err)
	}
	if err := f.workflows.CheckPlanPublishes(ctx); err != nil {
		t.Fatal(err)
	}
	status, after := stepStatus(t, f.workflows, view.Run.ID, "publish")
	if status != "succeeded" || after.Run.Status != "succeeded" {
		t.Fatalf("step = %s, run = %s", status, after.Run.Status)
	}
	if outputs := stepOutputs(t, after, "publish"); outputs["decision"] != "approved" || outputs["revision"] != float64(1) {
		t.Fatalf("outputs = %v", outputs)
	}
	// The workflow's step tells of the verdict; Legato's plan messages do not.
	if items, _ := f.plans.Inbox(ctx, "AG-123", false); len(items) != 0 {
		t.Fatalf("plan messages = %+v", items)
	}
}

func TestPlanPublishRejectedFailsTheStep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newPlanPublishFixture(t)
	view := f.start(t, "approval: required")
	if err := f.plans.Reject(ctx, "pl-AG-123-AG-123 spec"); err != nil {
		t.Fatal(err)
	}
	if err := f.workflows.CheckPlanPublishes(ctx); err != nil {
		t.Fatal(err)
	}
	status, after := stepStatus(t, f.workflows, view.Run.ID, "publish")
	if status != "failed" || after.Run.Status != "failed" || !strings.Contains(stepOf(t, after, "publish").Error, "rejected") {
		t.Fatalf("step = %s, run = %s, step = %+v", status, after.Run.Status, stepOf(t, after, "publish"))
	}
}

func TestPlanPublishRequestChangesTellsTheAuthorAndWaitsForTheNextRevision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newPlanPublishFixture(t)
	view := f.start(t, "approval: required, author: {task: AG-123, slot: elephant}")
	planID := "pl-AG-123-AG-123 spec"
	if _, err := f.plans.AddComment(ctx, planID, PlanCommentInput{Body: "Say which SQLite driver"}); err != nil {
		t.Fatal(err)
	}
	if err := f.plans.RequestChanges(ctx, planID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.workflows.CheckPlanPublishes(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if status, _ := stepStatus(t, f.workflows, view.Run.ID, "publish"); status != WorkflowStepWaiting {
		t.Fatalf("step = %s, want it waiting for the next revision", status)
	}
	if len(f.author.messages) != 1 || f.author.resumed != 1 || f.author.to[0] != AgentSlotKey("AG-123", "elephant") {
		t.Fatalf("author told %d times (resumed %d) at %v", len(f.author.messages), f.author.resumed, f.author.to)
	}
	message := f.author.messages[0]
	if !strings.HasPrefix(message, "[legato plan] ") || !strings.Contains(message, "plan submit <your file>") || !strings.Contains(message, "--name 'AG-123 spec'") {
		t.Fatalf("message = %q", message)
	}

	// The author publishes the next revision under the same name; the
	// operator approves it.
	if err := os.WriteFile(f.path, []byte("# AG-123 spec\n\nThe store is SQLite, through modernc.org/sqlite.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.plans.SubmitBundle(ctx, "AG-123", "AG-123 spec", f.path, PlanOriginInput{}, PlanSubmitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := f.workflows.CheckPlanPublishes(ctx); err != nil {
		t.Fatal(err)
	}
	if status, _ := stepStatus(t, f.workflows, view.Run.ID, "publish"); status != WorkflowStepWaiting {
		t.Fatalf("step = %s after the next revision", status)
	}
	if err := f.plans.Approve(ctx, planID); err != nil {
		t.Fatal(err)
	}
	if err := f.workflows.CheckPlanPublishes(ctx); err != nil {
		t.Fatal(err)
	}
	status, after := stepStatus(t, f.workflows, view.Run.ID, "publish")
	if status != "succeeded" {
		t.Fatalf("step = %s", status)
	}
	if outputs := stepOutputs(t, after, "publish"); outputs["decision"] != "approved" || outputs["revision"] != float64(2) {
		t.Fatalf("outputs = %v", outputs)
	}
}

func TestPlanPublishRequestChangesWithNoAuthorCompletesTheStep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newPlanPublishFixture(t)
	view := f.start(t, "approval: required")
	if err := f.plans.RequestChanges(ctx, "pl-AG-123-AG-123 spec"); err != nil {
		t.Fatal(err)
	}
	if err := f.workflows.CheckPlanPublishes(ctx); err != nil {
		t.Fatal(err)
	}
	status, after := stepStatus(t, f.workflows, view.Run.ID, "publish")
	if status != "succeeded" {
		t.Fatalf("step = %s", status)
	}
	if outputs := stepOutputs(t, after, "publish"); outputs["decision"] != "changes_requested" {
		t.Fatalf("outputs = %v", outputs)
	}
}

func TestPlanPublishWithdrawnFailsTheStep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newPlanPublishFixture(t)
	view := f.start(t, "approval: required")
	if err := f.plans.Withdraw(ctx, "pl-AG-123-AG-123 spec"); err != nil {
		t.Fatal(err)
	}
	if err := f.workflows.CheckPlanPublishes(ctx); err != nil {
		t.Fatal(err)
	}
	if status, _ := stepStatus(t, f.workflows, view.Run.ID, "publish"); status != "failed" {
		t.Fatalf("step = %s", status)
	}
}

// body_path is only an earlier step's file output, Legato's own copy: a
// path in an agent's folder, even a link there to a file the host alone may
// read, is refused before anything is read.
func TestPlanPublishRefusesAPathThatIsNotAFileOutput(t *testing.T) {
	t.Parallel()
	f := newPlanPublishFixture(t)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("# SENTINEL\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(f.path), "linked.md")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	f.rawPath = link
	view := f.start(t, "approval: none")
	status, after := stepStatus(t, f.workflows, view.Run.ID, "publish")
	if status != "failed" || !strings.Contains(stepOf(t, after, "publish").Error, "file output") {
		t.Fatalf("step = %s, run = %+v", status, after.Run)
	}
	if _, err := f.plans.Resolve(context.Background(), "AG-123", "AG-123 spec"); err == nil {
		t.Fatal("a plan was published from the agent's path")
	}
}

func TestReadPlanDocumentFollowsNoLink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "real.md")
	if err := os.WriteFile(target, []byte("# Real\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.md")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readPlanDocument(link); err == nil {
		t.Fatal("a link was followed")
	}
	if text, err := readPlanDocument(target); err != nil || text != "# Real\n" {
		t.Fatalf("read %q, %v", text, err)
	}
}

// The collector copies the Markdown alone: the images it shows are read
// from the folder it was collected from, with the bundle rules.
func TestPlanPublishShowsTheImagesBesideTheCollectedFile(t *testing.T) {
	t.Parallel()
	f := newPlanPublishFixture(t)
	f.plans.SetImageDir(t.TempDir())
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "board.png"), pngImage("board"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.path, []byte("# AG-123 spec\n\n![Board](assets/board.png)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	view := f.start(t, "approval: none")
	if status, after := stepStatus(t, f.workflows, view.Run.ID, "publish"); status != "succeeded" {
		t.Fatalf("step = %s: %s", status, stepOf(t, after, "publish").Error)
	}
	plan, err := f.plans.Plan(context.Background(), "pl-AG-123-AG-123 spec")
	if err != nil || len(plan.Images) != 1 {
		t.Fatalf("plan images = %+v, %v", plan, err)
	}
}

// The folder an output was collected from is the agent's: replaced with a
// link to a folder only the host may read, between the step that wrote the
// document and the one that publishes it, it shows nothing from there.
// Images must lead into the producing step's working directory.
func TestPlanPublishShowsNoImageFromAFolderLinkedOutOfTheWorkingDirectory(t *testing.T) {
	t.Parallel()
	f := newPlanPublishFixture(t)
	f.plans.SetImageDir(t.TempDir())
	docs := filepath.Join(filepath.Dir(f.path), "docs")
	if err := os.MkdirAll(docs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "spec.md"), []byte("# AG-123 spec\n\n![Private](private.png)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	private := t.TempDir()
	if err := os.WriteFile(filepath.Join(private, "private.png"), pngImage("SENTINEL"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.outputPath = "docs/spec.md"
	f.between = func() {
		if err := os.RemoveAll(docs); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(private, docs); err != nil {
			t.Fatal(err)
		}
	}
	view := f.start(t, "approval: none")
	status, after := stepStatus(t, f.workflows, view.Run.ID, "publish")
	if status != "failed" || !strings.Contains(stepOf(t, after, "publish").Error, "private.png") {
		t.Fatalf("step = %s: %q", status, stepOf(t, after, "publish").Error)
	}
	if _, err := f.plans.Resolve(context.Background(), "AG-123", "AG-123 spec"); err == nil {
		t.Fatal("a plan was published with the host's image")
	}
}
