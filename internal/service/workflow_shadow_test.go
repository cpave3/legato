package service

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// shadowFixture is a workflow service whose executors are fakes of the
// step types a shadow meets, each recording what it was asked to do.
type shadowFixture struct {
	svc   *WorkflowService
	store *store.Store
	fakes map[string]*byStepExecutor
}

func newShadowFixture(t *testing.T, outputs map[string]map[string]map[string]any, types ...string) shadowFixture {
	t.Helper()
	fakes := map[string]*byStepExecutor{}
	var executors []WorkflowExecutor
	for _, typ := range types {
		fake := &byStepExecutor{typeName: typ, failures: map[string][]error{}, outputs: outputs[typ]}
		fakes[typ] = fake
		executors = append(executors, fake)
	}
	svc, s := controlService(t, executors...)
	return shadowFixture{svc: svc, store: s, fakes: fakes}
}

// card puts a task on the board that no run owns: a real card.
func (f shadowFixture) card(t *testing.T, id string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	if err := f.store.CreateTask(context.Background(), store.Task{ID: id, Title: "A real card", Status: "Backlog", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
}

func (f shadowFixture) started(typ string) int { return len(f.fakes[typ].starts) }

func (f shadowFixture) captured(t *testing.T, runID string) map[string]store.WorkflowStepEffect {
	t.Helper()
	effects, err := f.store.ListCapturedWorkflowStepEffects(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]store.WorkflowStepEffect{}
	for _, effect := range effects {
		byPath[effect.Path] = effect
	}
	return byPath
}

func payloadOf(t *testing.T, effect store.WorkflowStepEffect) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(effect.Payload), &payload); err != nil {
		t.Fatalf("payload %q: %v", effect.Payload, err)
	}
	return payload
}

const shadowEffects = `schema_version: 2
name: health-check
title: Health check
inputs:
  card: {type: task, required: true}
steps:
  - id: post
    type: chat.message.send
    with:
      bot: slack
      channel: C1
      text: Morning report
      buttons: [{label: Ack, value: ack}]
  - id: react
    type: chat.reaction.add
    with: {bot: slack, channel: C1, message_id: "${{ steps.post.outputs.message_id }}", emoji: eyes}
  - id: file
    type: ticket.create
    with: {provider: jira, project: AG, summary: Errors are up}
  - id: comment
    type: ticket.comment
    with: {provider: jira, key: "${{ steps.file.outputs.key }}", body: "Seen in ${{ steps.post.outputs.message_id }}"}
  - id: close
    type: burnlite.task.close
    with: {task: "${{ workflow.inputs.card }}", summary: Done}
  - id: move-card
    type: task.move
    with: {task: "${{ workflow.inputs.card }}", column: Done}
  - id: note-card
    type: task.note
    with: {task: "${{ workflow.inputs.card }}", body: Seen}
  - id: note-own
    type: task.note
    with: {task: "${{ workflow.task }}", body: "Posted ${{ steps.post.outputs.message_id }}"}
`

// A shadow's chat, ticket and Burnlite steps, and its board steps on a
// card it does not own, send nothing: each is a captured effect with its
// payload and provider, and its outputs are stand-ins. A board step on the
// shadow's own task runs for real.
func TestAShadowRunCapturesItsEffectsAndSendsNothing(t *testing.T) {
	t.Parallel()
	f := newShadowFixture(t, nil, ChatSendStepType, ChatReactionAddStepType, TicketCreateStepType, TicketCommentStepType,
		BurnliteCloseStepType, "task.move", "task.note")
	f.card(t, "LEG-1")
	ctx := context.Background()

	view, err := f.svc.StartTrial(ctx, parseControlWorkflow(t, shadowEffects), map[string]string{"card": "LEG-1"}, store.TrialShadow)
	if err != nil {
		t.Fatal(err)
	}
	if view.Run.Status != "succeeded" || view.Run.TrialMode != store.TrialShadow {
		t.Fatalf("run = %s %q (%s), steps %+v", view.Run.Status, view.Run.TrialMode, view.Run.Error, view.Steps)
	}
	for _, typ := range []string{ChatSendStepType, ChatReactionAddStepType, TicketCreateStepType, TicketCommentStepType, BurnliteCloseStepType, "task.move"} {
		if n := f.started(typ); n != 0 {
			t.Errorf("%s ran %d times in a shadow", typ, n)
		}
	}
	notes := f.fakes["task.note"].starts
	if len(notes) != 1 || notes[0].StepID != "note-own" {
		t.Fatalf("task.note ran for %+v, want only note-own", notes)
	}
	standIn := "captured:" + view.Run.ID + "/post"
	if body := notes[0].With["body"]; body != "Posted "+standIn {
		t.Fatalf("note-own's body = %q, want the post's stand-in", body)
	}

	captured := f.captured(t, view.Run.ID)
	wantProviders := map[string]string{"post": "slack", "react": "slack", "file": "jira", "comment": "jira", "close": "burnlite", "move-card": "legato", "note-card": "legato"}
	if len(captured) != len(wantProviders) {
		t.Fatalf("captured = %+v", captured)
	}
	for path, provider := range wantProviders {
		effect, ok := captured[path]
		if !ok {
			t.Errorf("no captured effect for %s", path)
			continue
		}
		if effect.Provider != provider || effect.State != store.WorkflowEffectCaptured {
			t.Errorf("%s: provider %q state %q", path, effect.Provider, effect.State)
		}
	}
	post := payloadOf(t, captured["post"])
	if post["text"] != "Morning report" || post["channel"] != "C1" {
		t.Fatalf("post payload = %v", post)
	}
	if _, ok := post["buttons"]; !ok {
		t.Fatalf("post payload keeps its buttons for the preview: %v", post)
	}
	if comment := payloadOf(t, captured["comment"]); comment["key"] != "captured:"+view.Run.ID+"/file" || comment["body"] != "Seen in "+standIn {
		t.Fatalf("comment payload = %v", comment)
	}
	if move := payloadOf(t, captured["move-card"]); move["column"] != "Done" {
		t.Fatalf("move payload = %v", move)
	}
	if got := outputsOf(t, stepOf(t, view, "post")); got["message_id"] != standIn || got["channel"] != "C1" {
		t.Fatalf("post outputs = %v", got)
	}
	if got := outputsOf(t, stepOf(t, view, "file")); got["key"] != "captured:"+view.Run.ID+"/file" || got["provider"] != "jira" {
		t.Fatalf("file outputs = %v", got)
	}
}

// The same run, not a trial, sends everything: shadow modes apply only to
// a run an eval started.
func TestARunThatIsNoTrialRunsEveryStep(t *testing.T) {
	t.Parallel()
	f := newShadowFixture(t, map[string]map[string]map[string]any{
		ChatSendStepType:     {"post": {"message_id": "M1"}},
		TicketCreateStepType: {"file": {"key": "AG-9"}},
	}, ChatSendStepType, ChatReactionAddStepType, TicketCreateStepType, TicketCommentStepType,
		BurnliteCloseStepType, "task.move", "task.note")
	f.card(t, "LEG-1")

	view, err := f.svc.Start(context.Background(), parseControlWorkflow(t, shadowEffects), map[string]string{"card": "LEG-1"})
	if err != nil {
		t.Fatal(err)
	}
	if view.Run.Status != "succeeded" || view.Run.TrialMode != "" {
		t.Fatalf("run = %s %q (%s)", view.Run.Status, view.Run.TrialMode, view.Run.Error)
	}
	if f.started(ChatSendStepType) != 1 || f.started("task.note") != 2 {
		t.Fatalf("starts: chat %d, notes %d", f.started(ChatSendStepType), f.started("task.note"))
	}
	if captured := f.captured(t, view.Run.ID); len(captured) != 0 {
		t.Fatalf("captured = %+v", captured)
	}
}

// A refused step fails the trial with its step type named, and its
// executor never runs.
func TestAShadowRefusesARefusedStepNamingItsType(t *testing.T) {
	t.Parallel()
	f := newShadowFixture(t, nil, KnowledgeWriteStepType)
	definition := parseControlWorkflow(t, `schema_version: 2
name: write
title: Write
steps:
  - id: write
    type: knowledge.write
    with: {path: notes/today.md, body: hello}
`)

	view, err := f.svc.StartTrial(context.Background(), definition, nil, store.TrialShadow)
	if err != nil {
		t.Fatal(err)
	}
	if f.started(KnowledgeWriteStepType) != 0 {
		t.Fatal("knowledge.write ran in a shadow")
	}
	step := stepOf(t, view, "write")
	if view.Run.Status != "failed" || step.Status != "failed" || !strings.Contains(step.Error, KnowledgeWriteStepType) {
		t.Fatalf("run %s, step %s: %q", view.Run.Status, step.Status, step.Error)
	}
}

// An executor that declares no shadow mode is refused in a trial.
func TestAShadowRefusesAnExecutorWithNoShadowMode(t *testing.T) {
	t.Parallel()
	f := newShadowFixture(t, nil, "custom.send")
	// The file format knows only the catalog's types: the step is given a
	// type of its own after parsing, as an executor added without a
	// declaration would be.
	definition := parseControlWorkflow(t, `schema_version: 2
name: custom
title: Custom
steps:
  - id: send
    type: task.context
    with: {task: "${{ workflow.task }}"}
`)
	definition.Steps[0].Type = "custom.send"

	view, err := f.svc.StartTrial(context.Background(), definition, nil, store.TrialPure)
	if err != nil {
		t.Fatal(err)
	}
	if f.started("custom.send") != 0 {
		t.Fatal("an undeclared executor ran in a trial")
	}
	if step := stepOf(t, view, "send"); step.Status != "failed" || !strings.Contains(step.Error, "custom.send") || !strings.Contains(step.Error, "shadow mode") {
		t.Fatalf("step %s: %q", step.Status, step.Error)
	}
}

// Every executor declares its shadow mode (AC 18): the executors are found
// in the source as the catalog test finds them, so a new one fails here
// until it says what it does in a trial. A declaration names an executor.
func TestEveryWorkflowExecutorDeclaresAShadowMode(t *testing.T) {
	t.Parallel()
	executors := executorTypesInSource(t)
	for _, executor := range executors {
		declaration, ok := ShadowDeclarationOf(executor)
		if !ok {
			t.Errorf("executor %q declares no shadow mode: add it to shadowDeclarations (workflow_shadow.go)", executor)
			continue
		}
		switch declaration.Mode {
		case ShadowReal, ShadowCapture, ShadowRefuse:
		default:
			t.Errorf("executor %q declares the shadow mode %q", executor, declaration.Mode)
		}
		if len(declaration.CardFields) > 0 && declaration.Foreign != ShadowCapture && declaration.Foreign != ShadowRefuse {
			t.Errorf("executor %q names card fields but no capture or refuse for a card the trial does not own", executor)
		}
	}
	for declared := range shadowDeclarations {
		if !slices.Contains(executors, declared) {
			t.Errorf("shadow mode declared for %q, which no executor has", declared)
		}
	}
}

// The health check's shape (AC 20): a per-issue loop posts each issue and
// reads its thread back, and a later record step on the shadow's own task
// is given the posts' stand-ins. The loop and the record run on stand-ins;
// nothing is posted.
const shadowPerIssue = `schema_version: 2
name: prod-errors
title: Production errors
steps:
  - id: issues
    loop: {over: [AG-1, AG-2]}
    outputs: {posted: {type: string, value: "${{ steps.post.outputs.message_id }}"}, seen: {type: string, value: "${{ steps.thread.outputs.transcript }}"}}
    steps:
      - id: post
        type: chat.message.send
        with: {bot: slack, channel: C1, text: "Issue ${{ loop.item }}"}
      - id: thread
        type: chat.thread.read
        with: {bot: slack, channel: C1, thread_id: "${{ steps.post.outputs.message_id }}"}
  - id: record
    type: agent.run
    with: {prompt: "Record ${{ steps.issues.outputs.results }}"}
`

func TestAShadowsPerIssueLoopAndRecordRunOnStandIns(t *testing.T) {
	t.Parallel()
	f := newShadowFixture(t, nil, ChatSendStepType, ChatThreadStepType, "agent.run")

	view, err := f.svc.StartTrial(context.Background(), parseControlWorkflow(t, shadowPerIssue), nil, store.TrialShadow)
	if err != nil {
		t.Fatal(err)
	}
	if view.Run.Status != "succeeded" {
		t.Fatalf("run = %s (%s), steps %+v", view.Run.Status, view.Run.Error, view.Steps)
	}
	if f.started(ChatSendStepType) != 0 || f.started(ChatThreadStepType) != 0 {
		t.Fatalf("sent %d, read %d threads from the provider", f.started(ChatSendStepType), f.started(ChatThreadStepType))
	}
	captured := f.captured(t, view.Run.ID)
	for _, pass := range []string{"issues/0/post", "issues/1/post"} {
		if _, ok := captured[pass]; !ok {
			t.Fatalf("no captured post at %s: %+v", pass, captured)
		}
	}
	thread := outputsOf(t, stepOf(t, view, "issues/1/thread"))
	if transcript, _ := thread["transcript"].(string); !strings.Contains(transcript, "Issue AG-2") || thread["count"] != float64(1) {
		t.Fatalf("the second pass's thread = %v", thread)
	}
	records := f.fakes["agent.run"].starts
	if len(records) != 1 {
		t.Fatalf("record ran %d times", len(records))
	}
	prompt, _ := records[0].With["prompt"].(string)
	for _, standIn := range []string{"captured:" + view.Run.ID + "/issues/0/post", "captured:" + view.Run.ID + "/issues/1/post"} {
		if !strings.Contains(prompt, standIn) {
			t.Fatalf("record's prompt %q lacks %s", prompt, standIn)
		}
	}
}

// An agent step that names a card the trial does not own is refused; one
// on the trial's own task runs. A child run of a trial is a trial too.
func TestAShadowsAgentStaysOnItsOwnCardsAndItsChildIsAShadow(t *testing.T) {
	t.Parallel()
	f := newShadowFixture(t, nil, "agent.run", ChatSendStepType)
	f.card(t, "LEG-1")
	child := parseControlWorkflow(t, `schema_version: 2
name: tell
title: Tell
steps:
  - id: post
    type: chat.message.send
    with: {bot: slack, text: hello}
`)
	f.svc.SetDefinitions(func() workflowengine.DiscoveryResult {
		return workflowengine.DiscoveryResult{Definitions: []*workflowengine.Definition{child}}
	})
	definition := parseControlWorkflow(t, `schema_version: 2
name: work
title: Work
inputs:
  card: {type: task, required: true}
steps:
  - id: tell
    type: workflow.run
    with: {workflow: tell}
  - id: own
    type: agent.run
    with: {prompt: mine, task: "${{ workflow.task }}"}
  - id: theirs
    type: agent.run
    with: {prompt: theirs, task: "${{ workflow.inputs.card }}"}
`)

	view, err := f.svc.StartTrial(context.Background(), definition, map[string]string{"card": "LEG-1"}, store.TrialShadow)
	if err != nil {
		t.Fatal(err)
	}
	children, err := f.store.ListChildWorkflowRuns(context.Background(), view.Run.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children = %+v, %v", children, err)
	}
	if children[0].TrialMode != store.TrialShadow || f.started(ChatSendStepType) != 0 {
		t.Fatalf("child trial mode %q, sent %d", children[0].TrialMode, f.started(ChatSendStepType))
	}
	if starts := f.fakes["agent.run"].starts; len(starts) != 1 || starts[0].StepID != "own" {
		t.Fatalf("agent.run started for %+v, want only own", starts)
	}
	theirs := stepOf(t, view, "theirs")
	if theirs.Status != "failed" || !strings.Contains(theirs.Error, "agent.run") || !strings.Contains(theirs.Error, "does not own") {
		t.Fatalf("theirs = %s: %q", theirs.Status, theirs.Error)
	}
}

// The real ticket steps in a shadow: ticket.update reads the ticket for
// real and writes nothing; ticket.create and ticket.comment name the
// provider Legato would have used, and nothing reaches Jira but reads.
func TestAShadowsTicketStepsReadForRealAndWriteNothing(t *testing.T) {
	t.Parallel()
	db, ctx := ticketRun(t)
	jira := newFakeJira(t)
	jira.issue("AG-123", "To Do", nil)
	svc := NewWorkflowService(db, []WorkflowExecutor{NewTicketCreateExecutor(db, jira.writer()), NewTicketCommentExecutor(db, jira.writer()), NewTicketUpdateExecutor(db, jira.writer())})
	definition := parseControlWorkflow(t, `schema_version: 2
name: tickets
title: Tickets
steps:
  - id: file
    type: ticket.create
    with: {project: AG, summary: Errors are up}
  - id: comment
    type: ticket.comment
    with: {key: "${{ steps.file.outputs.key }}", body: More}
  - id: move
    type: ticket.update
    with: {key: ag-123, status: In Progress}
`)

	view, err := svc.StartTrial(ctx, definition, nil, store.TrialShadow)
	if err != nil {
		t.Fatal(err)
	}
	if view.Run.Status != "succeeded" {
		t.Fatalf("run = %s (%s)", view.Run.Status, view.Run.Error)
	}
	if writes := jira.writes(); len(writes) != 0 {
		t.Fatalf("a shadow wrote to Jira: %v", writes)
	}
	if jira.count("GET /rest/api/3/issue/AG-123") == 0 {
		t.Fatal("ticket.update did not read the ticket")
	}
	effects, err := db.ListCapturedWorkflowStepEffects(ctx, view.Run.ID)
	if err != nil || len(effects) != 3 {
		t.Fatalf("captured = %+v, %v", effects, err)
	}
	for _, effect := range effects {
		if effect.Provider != "jira" {
			t.Errorf("%s: provider %q", effect.Path, effect.Provider)
		}
		if effect.Path == "move" {
			if payload := payloadOf(t, effect); payload["key"] != "AG-123" || payload["status"] != "In Progress" || payload["status_before"] != "To Do" {
				t.Errorf("move payload = %v", payload)
			}
		}
	}
	if got := outputsOf(t, stepOf(t, view, "move")); got["url"] != jira.srv.URL+"/browse/AG-123" || got["status"] != "In Progress" || got["changed"] != true {
		t.Fatalf("move outputs = %v", got)
	}
}

// A ticket.update on a ticket a captured ticket.create stands for reads
// nothing: the provider never saw it.
func TestAShadowUpdatesACapturedTicketWithoutReadingIt(t *testing.T) {
	t.Parallel()
	db, ctx := ticketRun(t)
	jira := newFakeJira(t)
	svc := NewWorkflowService(db, []WorkflowExecutor{NewTicketCreateExecutor(db, jira.writer()), NewTicketUpdateExecutor(db, jira.writer())})
	view, err := svc.StartTrial(ctx, parseControlWorkflow(t, `schema_version: 2
name: tickets
title: Tickets
steps:
  - id: file
    type: ticket.create
    with: {project: AG, summary: Errors are up}
  - id: move
    type: ticket.update
    with: {key: "${{ steps.file.outputs.key }}", status: Done}
`), nil, store.TrialShadow)
	if err != nil {
		t.Fatal(err)
	}
	if view.Run.Status != "succeeded" || len(jira.requests) != 0 {
		t.Fatalf("run = %s (%s), requests %v", view.Run.Status, view.Run.Error, jira.requests)
	}
}
