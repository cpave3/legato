package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// hookPolicyFixture is an agent service in Legato's sandbox (the Reeve and
// a read-only checkout run only there) whose managed hooks come from a
// real ManagedHookService, with Claude Code as a tool that takes hooks and
// Codex and Chimera as tools that do not (Phase 1).
type hookPolicyFixture struct {
	svc   AgentService
	store *store.Store
	tmux  *mockTmux
	hooks *ManagedHookService
	dir   string // the managed-hooks folder
	root  string // the capability folders
	// backend records each sandbox plan the spawns made.
	backend *fakeBackend
}

func newHookPolicyFixture(t *testing.T) hookPolicyFixture {
	t.Helper()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "policy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	dir := filepath.Join(t.TempDir(), "managed-hooks")
	hookSvc := NewManagedHookService(dir, s)
	dataDir := t.TempDir()
	root := filepath.Join(dataDir, "capabilities")
	mt := newMockTmux()
	backend := &fakeBackend{}
	claude := hooks.NewClaudeCodeAdapter("legato")
	svc := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{
		Adapter: claude,
		Adapters: map[string]AIToolAdapter{
			"claude-code": claude, "codex": hooks.NewCodexAdapter("legato"), "chimera": hooks.NewChimeraAdapter("legato"),
			"antigravity": hooks.NewAntigravityAdapter("legato", "agy"),
		},
		Sandbox: &SandboxSettings{Backend: backend, Base: SandboxPlanInput{
			Home: t.TempDir(), DataDir: dataDir, RuntimeDir: filepath.Join(t.TempDir(), "legato"), DefaultMounts: true,
			ManagedHooksDir: dir,
		}},
		ManagedHooks:         hookSvc,
		CapabilityFolders:    CapabilityFolders{Root: root},
		DisablePeerAwareness: true, BriefKickoffDelay: time.Millisecond,
	})
	svc.(*agentService).nativeBindTimeout = time.Millisecond
	svc.(*agentService).SetBrokerEnv(testBrokerEnv(t))
	return hookPolicyFixture{svc: svc, store: s, tmux: mt, hooks: hookSvc, dir: dir, root: root, backend: backend}
}

// hook writes a managed hook that runs ./stop.sh at stop, whose manifest
// has extra lines added.
func (f hookPolicyFixture) hook(t *testing.T, name string, extra ...string) {
	t.Helper()
	f.hookOn(t, name, "  stop: {command: ./stop.sh}", extra...)
}

// hookOn writes a managed hook with the given events: block, with extra
// lines added to its manifest, and a script ./stop.sh.
func (f hookPolicyFixture) hookOn(t *testing.T, name, events string, extra ...string) {
	t.Helper()
	manifest := "name: " + name + "\ndescription: " + name + ".\n" + strings.Join(extra, "\n") + "\nevents:\n" + events + "\n"
	writeHookManifest(t, f.dir, name, manifest)
	if err := os.WriteFile(filepath.Join(f.dir, name, "stop.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (f hookPolicyFixture) spawn(t *testing.T, taskID string, opt AgentSpawnOptions) {
	t.Helper()
	if _, err := f.store.GetTask(context.Background(), taskID); err != nil {
		createTask(t, f.store, taskID)
	}
	if opt.WorkingDir == "" {
		opt.WorkingDir = t.TempDir()
	}
	if err := f.svc.SpawnAgent(context.Background(), taskID, 0, 0, opt); err != nil {
		t.Fatal(err)
	}
}

// offs is what an agent's spawn recorded: each hook's off reasons, none
// for a hook that is on.
func (f hookPolicyFixture) offs(t *testing.T, ctx context.Context, taskID string) map[string][]string {
	t.Helper()
	got, err := f.svc.(ManagedHooksReader).AgentManagedHooks(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Recorded {
		t.Fatalf("%s: nothing recorded", taskID)
	}
	offs := map[string][]string{}
	for _, hook := range got.Hooks {
		if hook.On != (len(hook.Off) == 0) {
			t.Fatalf("%s: %+v is on and off at once", taskID, hook)
		}
		offs[hook.Name] = append([]string{}, hook.Off...)
	}
	return offs
}

func wantOffs(t *testing.T, who string, got map[string][]string, want map[string][]string) {
	t.Helper()
	for name, reasons := range want {
		if reasons == nil {
			reasons = []string{}
		}
		if g, ok := got[name]; !ok || !slices.Equal(g, reasons) {
			t.Errorf("%s: %s off = %v (recorded %v), want %v", who, name, g, ok, reasons)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%s: recorded %v, want exactly %v", who, got, want)
	}
}

func (f hookPolicyFixture) notes(t *testing.T, taskID string) []store.TaskNote {
	t.Helper()
	notes, err := f.store.ListTaskNotes(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	return notes
}

// given names the hooks in a session's hooks bundle.
func (f hookPolicyFixture) given(t *testing.T, session string) []string {
	t.Helper()
	env := f.tmux.envVarsFor(session)
	entries, _ := os.ReadDir(filepath.Join(f.root, env["LEGATO_EXECUTION_ID"], "claude-code", "legato-hooks", "copies"))
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestEveryLayerOfTheHookPolicyIsRecordedAndAnyOffWins(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.hook(t, "gate")
	f.hook(t, "quiet")
	f.hook(t, "codex-only", "agent_tools: [codex]")
	f.hook(t, "twice-off", "agent_tools: [chimera]")
	f.hook(t, "unchecked")
	writeHookManifest(t, f.dir, "broken", "name: other\ndescription: Typo.\nevents:\n  stop: {command: ./a}\n")
	for _, name := range []string{"quiet", "twice-off"} {
		if err := f.hooks.SetEnabled(ctx, name, false); err != nil {
			t.Fatal(err)
		}
	}

	f.spawn(t, "task-a", AgentSpawnOptions{HooksOff: []string{"unchecked", "no-such-hook"}})

	wantOffs(t, "task-a", f.offs(t, ctx, "task-a"), map[string][]string{
		"gate":       nil,
		"quiet":      {"off:global"},
		"codex-only": {"off:unsupported-tool"},
		"twice-off":  {"off:global", "off:unsupported-tool"},
		"unchecked":  {"off:spawn"},
		"broken":     {"off:invalid"},
	})
	if got := f.given(t, "legato-task-a"); !slices.Equal(got, []string{"gate"}) {
		t.Fatalf("given %v, want only the hook that is on", got)
	}
	recorded, err := f.svc.(ManagedHooksReader).AgentManagedHooks(ctx, "task-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, hook := range recorded.Hooks {
		if want := hook.Name == "unchecked"; slices.Equal(hook.ChosenOff, []string{"spawn"}) != want {
			t.Fatalf("%s chosen off %v", hook.Name, hook.ChosenOff)
		}
	}
	notes := f.notes(t, "task-a")
	if len(notes) != 1 || !strings.Contains(notes[0].Body, "no-such-hook") || notes[0].Source != "legato" {
		t.Fatalf("notes = %+v, want one saying no-such-hook was ignored", notes)
	}

	// A change on disk or to the global state reaches the next spawn
	// without a restart, and leaves the running agent's records alone.
	if err := f.hooks.SetEnabled(ctx, "gate", false); err != nil {
		t.Fatal(err)
	}
	f.hook(t, "added")
	f.spawn(t, "task-b", AgentSpawnOptions{})
	next := f.offs(t, ctx, "task-b")
	if !slices.Equal(next["gate"], []string{"off:global"}) || len(next["added"]) != 0 || len(next["unchecked"]) != 0 {
		t.Fatalf("the next spawn recorded %v", next)
	}
	if _, ok := next["added"]; !ok {
		t.Fatal("a hook added on disk did not reach the next spawn")
	}
	if first := f.offs(t, ctx, "task-a"); len(first["gate"]) != 0 || len(first) != 6 {
		t.Fatalf("the running agent's records changed: %v", first)
	}
}

func TestReadOnlyReviewerReeveAndFindOutAgentsAreOffByThemselves(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.hook(t, "gate")
	f.hook(t, "looker", "read_only: true")

	// A review loop: the author keeps its hooks, the reviewer slot does not.
	f.spawn(t, "task-r", AgentSpawnOptions{})
	f.spawn(t, "task-r", AgentSpawnOptions{Slot: SlotReviewer, ReadOnlyCheckout: true})
	wantOffs(t, "author", f.offs(t, ctx, "task-r"), map[string][]string{"gate": nil, "looker": nil})
	wantOffs(t, "reviewer", f.offs(t, WithAgentSlot(ctx, SlotReviewer), "task-r"), map[string][]string{
		"gate": {"off:read-only", "off:reviewer"}, "looker": nil,
	})

	f.spawn(t, "task-ro", AgentSpawnOptions{ReadOnlyCheckout: true})
	wantOffs(t, "read-only", f.offs(t, ctx, "task-ro"), map[string][]string{"gate": {"off:read-only"}, "looker": nil})

	reeve, err := f.store.CreateReeveTask(ctx, "Reeve")
	if err != nil {
		t.Fatal(err)
	}
	f.spawn(t, reeve, AgentSpawnOptions{Ephemeral: true})
	wantOffs(t, "the Reeve", f.offs(t, ctx, reeve), map[string][]string{"gate": {"off:reeve"}, "looker": {"off:reeve"}})

	f.spawn(t, "task-f", AgentSpawnOptions{HandoffPurpose: HandoffFindOut})
	wantOffs(t, "find-out", f.offs(t, ctx, "task-f"), map[string][]string{"gate": {"off:find-out"}, "looker": {"off:find-out"}})

}

func TestAWorkflowAgentGetsItsHooksAndTheWorkflowsOffsAreRecorded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	for _, name := range []string{"gate", "stepped", "flowed", "handed", "both"} {
		f.hook(t, name)
	}
	f.spawn(t, "task-w", AgentSpawnOptions{
		ExecutionKind: store.ExecutionWorkflowAgent, WorkflowRunID: "run-1", WorkflowAttemptID: "attempt-1",
		HooksOff: []string{"both"},
		ChosenHooksOff: []ManagedHookOffChoice{
			{Source: ChosenOffStep, Names: []string{"stepped", "both", "unknown-here"}},
			{Source: ChosenOffWorkflow, Names: []string{"flowed", "both"}},
			{Source: ChosenOffHandoff, Names: []string{"handed"}},
		},
	})
	wantOffs(t, "workflow", f.offs(t, ctx, "task-w"), map[string][]string{
		"gate": nil, "stepped": {"off:workflow-step"}, "flowed": {"off:workflow"}, "handed": {"off:handoff"},
		"both": {"off:workflow-step", "off:workflow", "off:spawn"},
	})
	if got := f.given(t, "legato-task-w"); !slices.Equal(got, []string{"gate"}) {
		t.Fatalf("given %v, want only the hook that is on", got)
	}
	if notes := f.notes(t, "task-w"); len(notes) != 0 {
		t.Fatalf("notes = %+v: a workflow file's unknown name is its file's warning, not the card's", notes)
	}

	f.spawn(t, "task-all", AgentSpawnOptions{ChosenHooksOff: []ManagedHookOffChoice{{Source: ChosenOffStep, Names: []string{AllManagedHooks}}}})
	for name, off := range f.offs(t, ctx, "task-all") {
		if !slices.Equal(off, []string{"off:workflow-step"}) {
			t.Fatalf("hooks_off: all left %s off for %v", name, off)
		}
	}
}

func TestAFindOutHandoffsAgentStaysOffWhenStartedAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.hook(t, "gate")
	if err := f.store.CreateHandoffCard(ctx, store.Task{ID: "task-h", Title: "Find out", Status: "Backlog"}, nil, store.Handoff{
		MainInstanceID: "main", HandoffID: "h-1", TaskID: "task-h", Purpose: HandoffFindOut, Kind: HandoffNewBranch,
		State: store.HandoffInProgress, CreatedAt: "2026-11-29T00:00:00Z", UpdatedAt: "2026-11-29T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	// A restart or resume does not say the purpose again.
	f.spawn(t, "task-h", AgentSpawnOptions{})
	wantOffs(t, "restarted find-out", f.offs(t, ctx, "task-h"), map[string][]string{"gate": {"off:find-out"}})
}

func TestAToolThatCannotRunHooksStartsWithNoneAndOneSkipNote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, kind := range []string{"codex", "chimera"} {
		t.Run(kind, func(t *testing.T) {
			f := newHookPolicyFixture(t)
			f.spawn(t, "task-none", AgentSpawnOptions{AgentKind: kind})
			if notes := f.notes(t, "task-none"); len(notes) != 0 {
				t.Fatalf("with no managed-hooks folder, notes = %+v", notes)
			}

			f.hook(t, "gate")
			f.hook(t, "claude-only", "agent_tools: [claude-code]")
			f.spawn(t, "task-u", AgentSpawnOptions{AgentKind: kind})
			if !f.tmux.sessions["legato-task-u"] {
				t.Fatal("the agent did not start")
			}
			wantOffs(t, kind, f.offs(t, ctx, "task-u"), map[string][]string{
				"gate": {"off:unsupported-tool"}, "claude-only": {"off:unsupported-tool"},
			})
			env := f.tmux.envVarsFor("legato-task-u")
			if pathExists(filepath.Join(f.root, env["LEGATO_EXECUTION_ID"])) {
				t.Fatal("a tool that cannot run hooks was given a bundle")
			}
			notes := f.notes(t, "task-u")
			if len(notes) != 1 || notes[0].Source != "legato" || !strings.Contains(notes[0].Body, kind) || !strings.Contains(notes[0].Body, "gate") || strings.Contains(notes[0].Body, "claude-only") {
				t.Fatalf("notes = %+v, want one skip note naming %s and gate", notes, kind)
			}
		})
	}
}

// An ACP agent's bridge runs its managed hooks (LEG-979): its adapter is a
// HooksAdapter, so it gets them as Claude Code does, by the same policy.
func TestAnACPAgentIsGivenItsManagedHooks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.hook(t, "gate")
	f.hook(t, "ag-only", "agent_tools: [antigravity]")
	f.hook(t, "claude-only", "agent_tools: [claude-code]")
	f.spawn(t, "task-ag", AgentSpawnOptions{AgentKind: "antigravity"})
	wantOffs(t, "antigravity", f.offs(t, ctx, "task-ag"), map[string][]string{
		"gate": nil, "ag-only": nil, "claude-only": {"off:unsupported-tool"},
	})
	bundle := f.tmux.envVarsFor("legato-task-ag")[hooks.ACPHooksBundleEnv]
	if bundle == "" {
		t.Fatal("the bridge is not told where its hooks are")
	}
	var index ManagedHookIndex
	content, err := os.ReadFile(filepath.Join(bundle, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, &index); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, hook := range index.Hooks {
		names = append(names, hook.Name)
	}
	if !slices.Equal(names, []string{"ag-only", "gate"}) {
		t.Errorf("bundle lists %v", names)
	}
	if notes := f.notes(t, "task-ag"); len(notes) != 0 {
		t.Errorf("notes = %+v: an ACP agent is not skipped", notes)
	}
	if tools := ManagedHookTools(f.svc.(AdapterLookup)); !slices.Contains(tools, "antigravity") {
		t.Errorf("tools that run managed hooks = %v", tools)
	}
}

func TestAnAgentFromBeforeManagedHooksHasNoneRecorded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.spawn(t, "task-old", AgentSpawnOptions{})
	got, err := f.svc.(ManagedHooksReader).AgentManagedHooks(ctx, "task-old")
	if err != nil {
		t.Fatal(err)
	}
	if got.Recorded || got.ExecutionID == "" || !reflect.DeepEqual(got.Hooks, []AgentManagedHook{}) {
		t.Fatalf("got %+v, want none recorded", got)
	}
}

func TestAStoppedAgentsManagedHooksCanStillBeRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.hook(t, "gate")
	f.spawn(t, "task-s", AgentSpawnOptions{})
	f.spawn(t, "task-s", AgentSpawnOptions{Slot: SlotReviewer, ReadOnlyCheckout: true})
	if err := f.svc.(SlotAgents).KillAgentInSlot(ctx, "task-s", SlotReviewer); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.KillAgent(ctx, "task-s"); err != nil {
		t.Fatal(err)
	}
	wantOffs(t, "stopped author", f.offs(t, ctx, "task-s"), map[string][]string{"gate": nil})
	wantOffs(t, "stopped reviewer", f.offs(t, WithAgentSlot(ctx, SlotReviewer), "task-s"), map[string][]string{
		"gate": {"off:read-only", "off:reviewer"},
	})
	wantOffs(t, "stopped reviewer by address", f.offs(t, ctx, "task-s_"+SlotReviewer), map[string][]string{
		"gate": {"off:read-only", "off:reviewer"},
	})
}

func TestAStoppedAgentWithNoHooksIsNotMistakenForAnEarlierOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.hook(t, "gate")
	f.spawn(t, "task-e", AgentSpawnOptions{})
	if err := f.svc.KillAgent(ctx, "task-e"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(f.dir, "gate")); err != nil {
		t.Fatal(err)
	}
	f.spawn(t, "task-e", AgentSpawnOptions{})
	running, err := f.svc.(ManagedHooksReader).AgentManagedHooks(ctx, "task-e")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.KillAgent(ctx, "task-e"); err != nil {
		t.Fatal(err)
	}
	stopped, err := f.svc.(ManagedHooksReader).AgentManagedHooks(ctx, "task-e")
	if err != nil {
		t.Fatal(err)
	}
	if stopped.ExecutionID != running.ExecutionID || stopped.Recorded || len(stopped.Hooks) != 0 {
		t.Fatalf("after stopping, got %+v, want the newest execution %s with none recorded", stopped, running.ExecutionID)
	}
}

func TestAnAgentsManagedHooksListItsRecentRunsNewestFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.hook(t, "gate")
	f.spawn(t, "task-r", AgentSpawnOptions{})
	before, err := f.svc.(ManagedHooksReader).AgentManagedHooks(ctx, "task-r")
	if err != nil {
		t.Fatal(err)
	}
	if before.Runs == nil || len(before.Runs) != 0 {
		t.Fatalf("runs before any = %#v, want an empty list", before.Runs)
	}
	if err := f.store.RecordManagedHookRuns(ctx, []store.ManagedHookRun{
		{ExecutionID: before.ExecutionID, TaskID: "task-r", Event: "canary", Outcome: "canary"},
		{ExecutionID: before.ExecutionID, TaskID: "task-r", Hook: "gate", Event: "stop", Outcome: "block", DurationMS: 1200, Turn: 1, StopID: "s1", Feedback: "too complex"},
		{ExecutionID: "ex-elsewhere", TaskID: "task-x", Hook: "gate", Event: "stop", Outcome: "pass"},
		{ExecutionID: before.ExecutionID, TaskID: "task-r", Hook: "gate", Event: "stop", Outcome: "pass", Turn: 2},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.(ManagedHooksReader).AgentManagedHooks(ctx, "task-r")
	if err != nil {
		t.Fatal(err)
	}
	var outcomes []string
	for _, run := range got.Runs {
		outcomes = append(outcomes, run.Event+":"+run.Outcome)
	}
	if strings.Join(outcomes, " ") != "stop:pass stop:block canary:canary" {
		t.Fatalf("runs = %v", outcomes)
	}
	block := got.Runs[1]
	if block.Hook != "gate" || block.DurationMS != 1200 || block.Turn != 1 || block.StopID != "s1" || block.Feedback != "too complex" || block.At.IsZero() {
		t.Fatalf("block = %+v", block)
	}
}

// The stop hold's deadline comes from what the spawn recorded: each on
// hook's stop timeout (LEG-700).
func TestASpawnRecordsItsStopHooksAndTheirLongestTimeout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.hookOn(t, "fast", "  stop: {command: ./stop.sh, timeout: 30}")
	f.hookOn(t, "slow", "  stop: {command: ./stop.sh, timeout: 300}")
	f.hookOn(t, "starter", "  session_start: {command: ./stop.sh}")
	f.hookOn(t, "slowest", "  stop: {command: ./stop.sh, timeout: 600}")
	if err := f.hooks.SetEnabled(ctx, "slowest", false); err != nil {
		t.Fatal(err)
	}
	f.spawn(t, "task-t", AgentSpawnOptions{})
	got, err := f.svc.(ManagedHooksReader).AgentManagedHooks(ctx, "task-t")
	if err != nil {
		t.Fatal(err)
	}
	names, longest, err := f.store.ExecutionStopHooks(ctx, got.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, ",") != "fast,slow" || longest != 300*time.Second {
		t.Fatalf("stop hooks %v, longest %s; want fast,slow and 5m0s", names, longest)
	}
}
