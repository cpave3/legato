package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// refineSpawn is an agent the refine steps started.
type refineSpawn struct {
	taskID, name string
	opts         AgentSpawnOptions
	session      *store.AgentSession
	// files are the names in its working folder when it started.
	files []string
}

// fakeRefineAgents runs agents as rows in the store, and records what the
// refine steps asked of them, in order.
type fakeRefineAgents struct {
	t         *testing.T
	db        *store.Store
	mu        sync.Mutex
	spawns    []refineSpawn
	prompts   map[string][]string
	events    []string
	resumable bool
	// executions records an execution for each agent started, linked to
	// its run and attempt as SpawnAgent links it, so the store's unique
	// index on executions.workflow_attempt_id applies.
	executions bool
}

func newFakeRefineAgents(t *testing.T, db *store.Store) *fakeRefineAgents {
	return &fakeRefineAgents{t: t, db: db, prompts: map[string][]string{}}
}

func (f *fakeRefineAgents) start(ctx context.Context, taskID, slot string) (*store.AgentSession, error) {
	if err := f.db.InsertAgentSession(ctx, store.AgentSession{TaskID: taskID, Slot: slot, TmuxSession: AgentTmuxSession(taskID, slot), Command: "fake", Status: "running"}); err != nil {
		return nil, err
	}
	return f.db.GetAgentSessionInSlot(ctx, taskID, slot)
}

func (f *fakeRefineAgents) SpawnWorkflowAgent(ctx context.Context, taskID, name string, opts AgentSpawnOptions) (*store.AgentSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.executions {
		if err := f.db.CreateExecution(ctx, store.Execution{
			ID: "ex-" + store.GenerateTaskID(), Kind: store.ExecutionWorkflowAgent, Status: store.ExecutionRunning,
			TaskID: opts.AttributionTaskID, ExecutionTaskID: taskID,
			WorkflowRunID: opts.WorkflowRunID, WorkflowAttemptID: opts.WorkflowAttemptID,
			AgentKind: "fake", WorkingDir: opts.WorkingDir, StartedAt: time.Now().UTC(),
		}); err != nil {
			return nil, fmt.Errorf("creating execution: %w", err)
		}
	}
	session, err := f.start(ctx, taskID, opts.Slot)
	if err != nil {
		return nil, err
	}
	var files []string
	entries, _ := os.ReadDir(opts.WorkingDir)
	for _, entry := range entries {
		files = append(files, entry.Name())
	}
	f.spawns = append(f.spawns, refineSpawn{taskID: taskID, name: name, opts: opts, session: session, files: files})
	f.events = append(f.events, "spawn:"+AgentSlotKey(taskID, opts.Slot))
	return session, nil
}

func (f *fakeRefineAgents) AgentSessionInSlot(ctx context.Context, taskID, slot string) (*store.AgentSession, error) {
	return f.db.GetAgentSessionInSlot(ctx, taskID, slot)
}

func (f *fakeRefineAgents) stop(ctx context.Context, agentID string) {
	ctx, taskID := agentAddress(ctx, agentID)
	if session, err := f.db.GetAgentSessionInSlot(ctx, taskID, AgentSlotFrom(ctx)); err == nil {
		_ = f.db.DeleteAgentSession(ctx, session.ID)
	}
	f.events = append(f.events, "stop:"+agentID)
}

func (f *fakeRefineAgents) KillAgent(ctx context.Context, agentID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stop(ctx, agentID)
	return nil
}

func (f *fakeRefineAgents) FinishWorkflowAgent(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if attempt.AgentSessionID == nil {
		return nil
	}
	session, err := f.db.GetAgentSessionByID(ctx, *attempt.AgentSessionID)
	// codeeval-ignore lost-errors/error-to-success: a fake: a session that is gone has no agent to stop
	if err != nil {
		return nil
	}
	f.stop(ctx, AgentSlotKey(session.TaskID, session.Slot))
	return nil
}

func (f *fakeRefineAgents) PromptAgent(_ context.Context, agentID, prompt string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts[agentID] = append(f.prompts[agentID], prompt)
	f.events = append(f.events, "prompt:"+agentID)
	return nil
}

func (f *fakeRefineAgents) ResumeAgentInSlot(ctx context.Context, taskID, slot string) (*store.AgentSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.resumable {
		return nil, errors.New("it has no saved conversation")
	}
	f.events = append(f.events, "resume:"+AgentSlotKey(taskID, slot))
	return f.start(ctx, taskID, slot)
}

// critics are the critics started, in order.
func (f *fakeRefineAgents) critics() []refineSpawn {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []refineSpawn
	for _, spawn := range f.spawns {
		if strings.HasPrefix(spawn.opts.Slot, "goldfish") || strings.HasPrefix(spawn.opts.Slot, "critic") {
			out = append(out, spawn)
		}
	}
	return out
}

// refineFixture runs the built-in refine on a card with fake agents.
type refineFixture struct {
	t       *testing.T
	db      *store.Store
	svc     *WorkflowService
	agents  *fakeRefineAgents
	dataDir string
	runID   string
}

func newRefineFixture(t *testing.T) *refineFixture {
	t.Helper()
	db := storetest.New(t)
	createTask(t, db, "card-1")
	agents := newFakeRefineAgents(t, db)
	dataDir := t.TempDir()
	steps := NewRefineSteps(agents, dataDir, "", nil)
	svc := NewWorkflowServiceWithOutputs(db, steps.Executors(), t.TempDir())
	return &refineFixture{t: t, db: db, svc: svc, agents: agents, dataDir: dataDir}
}

func (f *refineFixture) start(inputs map[string]string) {
	f.t.Helper()
	view, err := f.svc.Start(context.Background(), workflowengine.BuiltInRefine(), inputs)
	if err != nil {
		f.t.Fatal(err)
	}
	f.runID = view.Run.ID
}

func (f *refineFixture) view() *store.WorkflowRunView {
	f.t.Helper()
	view, err := f.svc.Show(context.Background(), f.runID)
	if err != nil {
		f.t.Fatal(err)
	}
	return view
}

// waiting is the attempt that waits for its agent now.
func (f *refineFixture) waiting(stepID string) store.WorkflowStepAttempt {
	f.t.Helper()
	view := f.view()
	for i := len(view.Attempts) - 1; i >= 0; i-- {
		if attempt := view.Attempts[i]; attempt.Status == "waiting_agent" {
			if attempt.StepID != stepID {
				f.t.Fatalf("waiting at %s (%s), want %s; run %+v", attempt.StepID, attempt.Path, stepID, view.Run)
			}
			return attempt
		}
	}
	f.t.Fatalf("nothing waits for an agent; run %+v", view.Run)
	return store.WorkflowStepAttempt{}
}

// critique has the waiting critic write its findings and complete.
func (f *refineFixture) critique(findings string) error {
	f.t.Helper()
	critics := f.agents.critics()
	return f.critiqueAs(critics[len(critics)-1], findings, "")
}

// critiqueAs has one of the round's critics write its findings, and a
// paraphrase when one is given, and complete its part of the step.
func (f *refineFixture) critiqueAs(critic refineSpawn, findings, paraphrase string) error {
	f.t.Helper()
	attempt := f.waiting("critique")
	folder := critic.opts.WorkingDir
	if err := os.WriteFile(filepath.Join(folder, "findings.json"), []byte(findings), 0o600); err != nil {
		f.t.Fatal(err)
	}
	if paraphrase != "" {
		if err := os.WriteFile(filepath.Join(folder, "paraphrase.md"), []byte(paraphrase), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	_, err := f.svc.Complete(context.Background(), f.runID, attempt.Path, attempt.ID, map[string]string{"lens": critic.opts.ExtraEnv["LEGATO_REFINE_LENS"]}, nil)
	return err
}

// answer has the waiting author complete with its resolutions.
func (f *refineFixture) answer(resolutions string) error {
	f.t.Helper()
	attempt := f.waiting("answer")
	_, err := f.svc.Complete(context.Background(), f.runID, attempt.Path, attempt.ID, map[string]string{"resolutions": resolutions}, nil)
	return err
}

func (f *refineFixture) outputs() map[string]any {
	f.t.Helper()
	view := f.view()
	var outputs map[string]any
	_ = json.Unmarshal([]byte(view.Run.OutputsJSON), &outputs)
	return outputs
}

// authorWrote is an author with its agent running and its artifact.
func (f *refineFixture) authorWrote(content string) string {
	f.t.Helper()
	createTask(f.t, f.db, "author-1")
	if _, err := f.agents.start(context.Background(), "author-1", store.SlotMain); err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(f.t.TempDir(), "spec.md")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

const refineTwoFindings = `[{"id":"f1","severity":"blocking","title":"Which database?","detail":"It never says"},{"id":"f2","severity":"minor","title":"Typo in the title"}]`

func TestAGoldfishLoopEndsCleanOnceTheAuthorAnswersInTheArtifact(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n\nStore the rows.\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "brief": "SENTINEL-BRIEF: build a row store"})

	if err := f.critique(refineTwoFindings); err != nil {
		t.Fatal(err)
	}
	// The blocking finding reaches the author, tagged, with its step; the
	// minor one comes after it, to fix or decline.
	prompts := f.agents.prompts["author-1"]
	if len(prompts) != 1 || !strings.HasPrefix(prompts[0], "[legato refine] ") || !strings.Contains(prompts[0], "f1: Which database?") {
		t.Fatalf("the author was told %q", prompts)
	}
	if blocking, minor := strings.Index(prompts[0], "f1: Which database?"), strings.Index(prompts[0], "f2: Typo in the title"); minor < blocking || !strings.Contains(prompts[0][blocking:minor], "Minor findings") {
		t.Fatalf("the minor finding is not apart from the blocking one: %q", prompts[0])
	}
	if !strings.Contains(prompts[0], "--attempt "+f.waiting("answer").ID) {
		t.Fatalf("the author was not told how to complete its step: %q", prompts[0])
	}
	if err := os.WriteFile(spec, []byte("# Spec\n\nStore the rows in SQLite.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.answer(`[{"finding":"f1","how":"edited","quote":"Store the rows in SQLite."}]`); err != nil {
		t.Fatal(err)
	}
	if err := f.critique(`[{"id":"g1","severity":"minor","title":"Say which version"}]`); err != nil {
		t.Fatal(err)
	}
	view := f.view()
	if view.Run.Status != "succeeded" {
		t.Fatalf("run = %+v", view.Run)
	}
	out := f.outputs()
	if out["outcome"] != "clean" || out["rounds"] != float64(2) || out["artifact"] != spec {
		t.Fatalf("outputs = %v", out)
	}
	logged, _ := json.Marshal(out["findings"])
	if !strings.Contains(string(logged), `"resolution":{"finding":"f1","how":"edited","quote":"Store the rows in SQLite."}`) || !strings.Contains(string(logged), `"g1"`) {
		t.Fatalf("findings log = %s", logged)
	}
	log, err := os.ReadFile(out["log_path"].(string))
	if err != nil || !strings.Contains(string(log), "Which database?") || !strings.Contains(string(log), "Resolved (edited)") {
		t.Fatalf("log = %q, %v", log, err)
	}
}

// A fresh goldfish every round: the round before's is stopped first, a new
// agent is started, blind, never resumed, on a copy of the artifact alone.
func TestEachRoundStartsAFreshBlindGoldfishOnTheArtifactAlone(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "brief": "SENTINEL-BRIEF"})
	if err := f.critique(refineTwoFindings); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(spec, []byte("# Spec\n\nUse SQLite.\n"), 0o600)
	if err := f.answer(`[{"finding":"f1","how":"edited","quote":"Use SQLite."}]`); err != nil {
		t.Fatal(err)
	}
	critics := f.agents.critics()
	if len(critics) != 2 {
		t.Fatalf("critics = %d, want 2", len(critics))
	}
	for i, critic := range critics {
		o := critic.opts
		if !o.Blind || !o.Unattended || o.SessionPolicy != "new" || o.ResumeSessionID != "" || o.Slot != "goldfish" || critic.taskID != "card-1" {
			t.Fatalf("critic %d: %+v", i, o)
		}
		// The first round sees the artifact alone; the second also what
		// changed since and the first round's findings, never the brief.
		want := []string{"spec.md"}
		if i == 1 {
			want = []string{"changes.diff", "earlier-findings.md", "spec.md"}
		}
		if !slices.Equal(critic.files, want) {
			t.Fatalf("critic %d's folder held %v, want %v", i, critic.files, want)
		}
		for _, name := range critic.files {
			if raw, _ := os.ReadFile(filepath.Join(o.WorkingDir, name)); strings.Contains(string(raw), "SENTINEL-BRIEF") {
				t.Fatalf("critic %d's %s holds the brief", i, name)
			}
		}
		if strings.Contains(o.LaunchPrompt+o.Prompt, "SENTINEL-BRIEF") || !strings.HasPrefix(o.Prompt, "[legato refine] ") {
			t.Fatalf("critic %d was told %q / %q", i, o.LaunchPrompt, o.Prompt)
		}
	}
	if critics[0].session.ID == critics[1].session.ID || critics[0].opts.WorkingDir == critics[1].opts.WorkingDir {
		t.Fatal("the second round's goldfish is the first's")
	}
	// The first goldfish was stopped before the second started.
	events := strings.Join(f.agents.events, ",")
	first, second := strings.Index(events, "stop:card-1_goldfish"), strings.LastIndex(events, "spawn:card-1_goldfish")
	if first < 0 || second < first {
		t.Fatalf("events = %s", events)
	}
}

func TestMinorFindingsAloneEndTheLoopCleanWithoutTheAuthor(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1"})
	if err := f.critique(`[{"id":"m1","severity":"minor","title":"Wording"}]`); err != nil {
		t.Fatal(err)
	}
	if got := f.outputs()["outcome"]; got != "clean" || len(f.agents.prompts["author-1"]) != 0 {
		t.Fatalf("outcome %v, author told %v", got, f.agents.prompts)
	}
}

// At max_rounds the author is not asked again: the run waits at a gate with
// the open findings, and ends max_rounds.
func TestTheLastRoundsBlockingFindingsGoToTheOperator(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "max_rounds": "2"})
	for round := 1; round <= 2; round++ {
		if err := f.critique(fmt.Sprintf(`[{"id":"b%d","severity":"blocking","title":"Still unclear %d"}]`, round, round)); err != nil {
			t.Fatal(err)
		}
		if round == 1 {
			_ = os.WriteFile(spec, []byte("# Spec\n\nClearer.\n"), 0o600)
			if err := f.answer(`[{"finding":"b1","how":"edited","quote":"Clearer."}]`); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := len(f.agents.prompts["author-1"]); n != 1 {
		t.Fatalf("the author was asked %d times, want once", n)
	}
	view := f.view()
	if view.Run.CurrentStepID != "decide" || view.Run.Status != "running" {
		t.Fatalf("run = %+v, want it at the gate", view.Run)
	}
	if !strings.Contains(readOpen(t, f), "Still unclear 2") {
		t.Fatalf("the gate's findings = %q", readOpen(t, f))
	}
	if _, err := f.svc.StepAction(context.Background(), f.runID, "decide", GateChoiceAction("Accept as it stands"), ""); err != nil {
		t.Fatal(err)
	}
	out := f.outputs()
	if out["outcome"] != "max_rounds" {
		t.Fatalf("outputs = %v", out)
	}
	openFindings, _ := json.Marshal(out["open_findings"])
	if !strings.Contains(string(openFindings), "Still unclear 2") || strings.Contains(string(openFindings), "Still unclear 1") {
		t.Fatalf("open findings = %s", openFindings)
	}
}

func TestAnAuthorThatCannotBeReachedLeavesTheRoundStuck(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n")
	if err := f.db.DeleteAgentSession(context.Background(), mustSession(t, f.db, "author-1").ID); err != nil {
		t.Fatal(err)
	}
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1"})
	if err := f.critique(refineTwoFindings); err != nil {
		t.Fatal(err)
	}
	if view := f.view(); view.Run.CurrentStepID != "decide" {
		t.Fatalf("run = %+v, want it at the gate", view.Run)
	}
	if !strings.Contains(readOpen(t, f), "could not be reached") {
		t.Fatalf("open = %q", readOpen(t, f))
	}
}

func TestAnAuthorThatIsNotRunningIsResumedForItsAnswer(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	f.agents.resumable = true
	spec := f.authorWrote("# Spec\n")
	_ = f.db.DeleteAgentSession(context.Background(), mustSession(t, f.db, "author-1").ID)
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1"})
	if err := f.critique(refineTwoFindings); err != nil {
		t.Fatal(err)
	}
	if events := strings.Join(f.agents.events, ","); !strings.Contains(events, "resume:author-1,prompt:author-1") {
		t.Fatalf("events = %s", events)
	}
	f.waiting("answer")
}

// Answers go into the artifact, never into a reply: an edit that changed
// nothing, a quote the artifact does not hold, and a finding with no
// resolution are refused back to the author; after two refusals the round
// goes stuck.
func TestAnAnswerOutsideTheArtifactIsRefusedThenStuck(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n\nStore the rows.\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1"})
	if err := f.critique(refineTwoFindings); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct{ resolutions, says string }{
		{`[{"finding":"f1","how":"edited","quote":"Store the rows."}]`, "has not changed"},
		{`[{"finding":"f1","how":"out_of_scope","quote":"We chose SQLite in chat."}]`, "not in the artifact"},
	} {
		err := f.answer(bad.resolutions)
		var refused *WorkflowCompletionRefused
		if !errors.As(err, &refused) || !strings.Contains(refused.Reason, bad.says) {
			t.Fatalf("%s: %v, want it refused for %q", bad.resolutions, err, bad.says)
		}
		f.waiting("answer")
	}
	if err := f.answer(`[]`); err != nil {
		t.Fatalf("the third answer outside the artifact: %v", err)
	}
	if view := f.view(); view.Run.CurrentStepID != "decide" {
		t.Fatalf("run = %+v, want it at the gate", view.Run)
	}
	if !strings.Contains(readOpen(t, f), "kept answering outside the artifact") {
		t.Fatalf("open = %q", readOpen(t, f))
	}
}

// An artifact unchanged across a round, with blocking findings still, is
// stuck: the author answered them all as out of scope, and the critic
// raised them again.
func TestAnUnchangedArtifactWithBlockingFindingsIsStuck(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n\nCaching is out of scope.\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1"})
	finding := `[{"id":"f1","severity":"blocking","title":"No cache"}]`
	if err := f.critique(finding); err != nil {
		t.Fatal(err)
	}
	if err := f.answer(`[{"finding":"f1","how":"out_of_scope","quote":"Caching is out of scope."}]`); err != nil {
		t.Fatal(err)
	}
	if err := f.critique(finding); err != nil {
		t.Fatal(err)
	}
	if view := f.view(); view.Run.CurrentStepID != "decide" {
		t.Fatalf("run = %+v, want it at the gate", view.Run)
	}
}

func TestMalformedFindingsAreRefusedBackToTheCritic(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1"})
	for _, bad := range []struct{ findings, says string }{
		{`not json`, "JSON list"},
		{`[{"id":"f1","severity":"major","title":"x"}]`, "blocking or minor"},
		{`[{"id":"f1","severity":"minor","title":"x"},{"id":"f1","severity":"minor","title":"y"}]`, "used twice"},
		{`[{"id":"f1","severity":"minor","title":""}]`, "no title"},
	} {
		err := f.critique(bad.findings)
		var refused *WorkflowCompletionRefused
		if !errors.As(err, &refused) || !strings.Contains(refused.Reason, bad.says) {
			t.Fatalf("%s: %v, want it refused for %q", bad.findings, err, bad.says)
		}
	}
	if err := f.critique(`[]`); err != nil {
		t.Fatal(err)
	}
	if got := f.outputs()["outcome"]; got != "clean" {
		t.Fatalf("outcome = %v", got)
	}
}

// author new: the refinement starts the author in the card's author slot
// on the brief, and the rounds message that same agent.
func TestANewAuthorDraftsFromTheBriefAndAnswersTheCritic(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	f.start(map[string]string{"task": "card-1", "author": "new", "brief": "Write a spec for a row store", "critic": "informed"})
	draft := f.waiting("draft")
	if len(f.agents.spawns) != 1 {
		t.Fatalf("spawns = %+v", f.agents.spawns)
	}
	author := f.agents.spawns[0]
	if author.opts.Slot != "author" || author.taskID != "card-1" || !strings.HasPrefix(author.opts.Assignment, "[legato refine] ") {
		t.Fatalf("author = %+v", author.opts)
	}
	brief, err := os.ReadFile(filepath.Join(author.opts.WorkingDir, "brief.md"))
	if err != nil || string(brief) != "Write a spec for a row store" {
		t.Fatalf("the author's brief = %q, %v", brief, err)
	}
	// No artifact yet: the draft is refused back.
	if _, err := f.svc.Complete(context.Background(), f.runID, draft.Path, draft.ID, nil, nil); err == nil {
		t.Fatal("a draft with no artifact was accepted")
	}
	artifact := filepath.Join(author.opts.WorkingDir, "artifact.md")
	_ = os.WriteFile(artifact, []byte("# Row store\n"), 0o600)
	if _, err := f.svc.Complete(context.Background(), f.runID, draft.Path, draft.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	// The informed critic is not blind, and sees the brief beside the artifact.
	critic := f.agents.critics()[0]
	if critic.opts.Blind || critic.opts.Slot != "critic" {
		t.Fatalf("informed critic = %+v", critic.opts)
	}
	if !slices.Contains(critic.files, "brief.md") || !slices.Contains(critic.files, "artifact.md") {
		t.Fatalf("the informed critic's folder held %v", critic.files)
	}
	if err := f.critique(refineTwoFindings); err != nil {
		t.Fatal(err)
	}
	if len(f.agents.prompts["card-1_author"]) != 1 {
		t.Fatalf("prompts = %v", f.agents.prompts)
	}
	_ = os.WriteFile(artifact, []byte("# Row store\n\nIn SQLite.\n"), 0o600)
	if err := f.answer(`[{"finding":"f1","how":"edited","quote":"In SQLite."}]`); err != nil {
		t.Fatal(err)
	}
	if err := f.critique(`[]`); err != nil {
		t.Fatal(err)
	}
	if out := f.outputs(); out["outcome"] != "clean" || out["artifact"] != artifact {
		t.Fatalf("outputs = %v", out)
	}
	// Not kept: the author's slot ends with the refinement.
	if _, err := f.db.GetAgentSessionInSlot(context.Background(), "card-1", "author"); err == nil {
		t.Fatal("the new author is still running")
	}
}

func TestRefineRefusesWhatItCannotDo(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n")
	for name, inputs := range map[string]map[string]string{
		"an informed critic without a brief": {"task": "card-1", "artifact": spec, "author": "author-1", "critic": "informed"},
		"a new author without a brief":       {"task": "card-1", "author": "new"},
		"an unknown critic":                  {"task": "card-1", "artifact": spec, "author": "author-1", "critic": "shark"},
		"the reviewer's slot":                {"task": "card-1", "artifact": spec, "author": "author-1", "critic_slot": "reviewer"},
		"too many rounds":                    {"task": "card-1", "artifact": spec, "author": "author-1", "max_rounds": "21"},
		"an artifact that is not there":      {"task": "card-1", "artifact": "/no/such/spec.md", "author": "author-1"},
	} {
		view, err := f.svc.Start(context.Background(), workflowengine.BuiltInRefine(), inputs)
		if err == nil && view.Run.Status != "failed" {
			t.Errorf("%s: run %+v", name, view.Run)
		}
	}
}

func mustSession(t *testing.T, db *store.Store, taskID string) *store.AgentSession {
	t.Helper()
	session, err := db.GetAgentSessionInSlot(context.Background(), taskID, store.SlotMain)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

// readOpen is the open findings file of the fixture's one refinement.
func readOpen(t *testing.T, f *refineFixture) string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(f.dataDir, RefineFolder, "*", "open.md"))
	if len(matches) != 1 {
		t.Fatalf("open files = %v", matches)
	}
	raw, _ := os.ReadFile(matches[0])
	return string(raw)
}

// The service's names of the refine step types are the catalog's.
func TestTheRefineStepTypesAreTheCatalogs(t *testing.T) {
	t.Parallel()
	for mine, catalog := range map[string]string{refineOpenStep: workflowengine.RefineOpenStepType, refineDraftStep: workflowengine.RefineDraftStepType,
		refineCritiqueStep: workflowengine.RefineCritiqueStepType, refineAnswerStep: workflowengine.RefineAnswerStepType, refineCloseStep: workflowengine.RefineCloseStepType} {
		if mine != catalog {
			t.Errorf("%s is %s in the catalog", mine, catalog)
		}
	}
}

// A run that ends without reaching close (Stop at its gate) still stops
// the refinement's new author and its critic; a task's own author stays.
func TestStoppingTheRunAtItsGateStopsTheNewAuthor(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	f.start(map[string]string{"task": "card-1", "author": "new", "brief": "Write a spec", "max_rounds": "1"})
	draft := f.waiting("draft")
	_ = os.WriteFile(filepath.Join(f.agents.spawns[0].opts.WorkingDir, "artifact.md"), []byte("# Spec\n"), 0o600)
	if _, err := f.svc.Complete(context.Background(), f.runID, draft.Path, draft.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.critique(refineTwoFindings); err != nil {
		t.Fatal(err)
	}
	if view := f.view(); view.Run.CurrentStepID != "decide" {
		t.Fatalf("run = %+v, want it at the gate", view.Run)
	}
	if _, err := f.svc.StepAction(context.Background(), f.runID, "decide", GateChoiceAction("Stop"), ""); err != nil {
		t.Fatal(err)
	}
	if view := f.view(); view.Run.Status != WorkflowRunStopped {
		t.Fatalf("run = %+v", view.Run)
	}
	for _, slot := range []string{"author", "goldfish"} {
		if _, err := f.db.GetAgentSessionInSlot(context.Background(), "card-1", slot); err == nil {
			t.Errorf("the %s is still running after the run stopped", slot)
		}
	}
}

func TestCancellingTheRunLeavesATasksOwnAuthor(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	spec := f.authorWrote("# Spec\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1"})
	if err := f.critique(refineTwoFindings); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Cancel(context.Background(), f.runID, "no"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.GetAgentSessionInSlot(context.Background(), "author-1", store.SlotMain); err != nil {
		t.Fatalf("the task's own author was stopped: %v", err)
	}
}

// A retried draft starts a new author after the run's failure let the run
// go: the cleanup is armed again, so Stop at the gate still stops it.
func TestARetriedRefinementStillStopsItsNewAuthor(t *testing.T) {
	t.Parallel()
	f := newRefineFixture(t)
	ctx := context.Background()
	f.start(map[string]string{"task": "card-1", "author": "new", "brief": "Write a spec", "max_rounds": "1"})
	draft := f.waiting("draft")
	if _, err := f.svc.Fail(ctx, f.runID, draft.Path, draft.ID, "no"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Retry(ctx, f.runID, draft.Path, false); err != nil {
		t.Fatal(err)
	}
	draft = f.waiting("draft")
	author := f.agents.spawns[len(f.agents.spawns)-1]
	_ = os.WriteFile(filepath.Join(author.opts.WorkingDir, "artifact.md"), []byte("# Spec\n"), 0o600)
	if _, err := f.svc.Complete(ctx, f.runID, draft.Path, draft.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.critique(refineTwoFindings); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.StepAction(ctx, f.runID, "decide", GateChoiceAction("Stop"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.GetAgentSessionInSlot(ctx, "card-1", "author"); err == nil {
		t.Fatal("the retried refinement's author is still running after the run stopped")
	}
}
