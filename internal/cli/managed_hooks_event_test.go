package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/service"
)

// The runner's core as an ACP bridge calls it in its own process
// (RunManagedHookEvent): the same bundle, caps and reports as the
// `legato agent managed-hooks run` command, for any agent tool, answering
// with a decision instead of Claude Code's JSON.

// eventHook is one hook of an event-test bundle: a shell script per event.
type eventHook struct {
	name    string
	scripts map[string]string
	timeout int
}

type eventBundle struct {
	dir, stateRoot, execution string
	mu                        sync.Mutex
	reports                   []ManagedHooksReport
}

func writeEventBundle(t *testing.T, tool string, hooks ...eventHook) *eventBundle {
	t.Helper()
	root := t.TempDir()
	b := &eventBundle{dir: filepath.Join(root, "legato-hooks"), stateRoot: filepath.Join(root, "state"), execution: "ex-event"}
	seed := filepath.Join(b.dir, "seed.json")
	writeEventJSON(t, seed, map[string]any{"version": 1, "head": "abc123"})
	writeEventJSON(t, filepath.Join(b.dir, "context.json"), service.ManagedHookContext{
		Version: service.ManagedHookContractVersion, Tool: tool, TaskID: "task-e", ExecutionID: b.execution, Slot: "main", WorkDir: "/work", Seed: seed,
	})
	index := service.ManagedHookIndex{Version: service.ManagedHookContractVersion, Hooks: []service.ManagedHookIndexEntry{}}
	for _, hook := range hooks {
		entry := service.ManagedHookIndexEntry{
			Name: hook.name, Dir: filepath.Join(b.dir, "copies", hook.name), Env: filepath.Join(b.dir, "env", hook.name+".env"),
			StateDir: filepath.Join(b.stateRoot, b.execution, hook.name), Events: map[string]service.ManagedHookHandler{},
		}
		if err := os.MkdirAll(entry.Dir, 0o755); err != nil {
			t.Fatal(err)
		}
		timeout := hook.timeout
		if timeout == 0 {
			timeout = 30
		}
		for event, body := range hook.scripts {
			entry.Events[event] = service.ManagedHookHandler{Command: "./" + event + ".sh", Timeout: timeout}
			if err := os.WriteFile(filepath.Join(entry.Dir, event+".sh"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(filepath.Dir(entry.Env), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(entry.Env, []byte("LEGATO_HOOK_NAME="+hook.name+"\n"), 0o444); err != nil {
			t.Fatal(err)
		}
		index.Hooks = append(index.Hooks, entry)
	}
	writeEventJSON(t, filepath.Join(b.dir, "index.json"), index)
	return b
}

func writeEventJSON(t *testing.T, path string, value any) {
	t.Helper()
	content, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o444); err != nil {
		t.Fatal(err)
	}
}

func (b *eventBundle) run(ctx context.Context, event, payload string) ManagedHookOutcome {
	return RunManagedHookEvent(ctx, ManagedHooksRunOptions{
		Tool: "antigravity", Event: event, Bundle: b.dir, StateRoot: b.stateRoot,
		Report: func(report ManagedHooksReport) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.reports = append(b.reports, report)
			return nil
		},
	}, []byte(payload))
}

func (b *eventBundle) stop(t *testing.T, seq int) ManagedHookOutcome {
	t.Helper()
	return b.run(context.Background(), "stop", `{"hook_event_name":"Stop","session_id":"s-1","cwd":"/work","stop_seq":`+strconv.Itoa(seq)+`}`)
}

func (b *eventBundle) last(t *testing.T) ManagedHooksReport {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.reports) == 0 {
		t.Fatal("no report")
	}
	return b.reports[len(b.reports)-1]
}

func runOutcome(report ManagedHooksReport, hook string) string {
	for _, run := range report.Runs {
		if run.Hook == hook {
			return run.Outcome
		}
	}
	return ""
}

func TestAManagedHookEventRunsForAnyAgentTool(t *testing.T) {
	t.Parallel()
	b := writeEventBundle(t, "antigravity", eventHook{name: "gate", scripts: map[string]string{"stop": `cat > "$LEGATO_HOOK_NAME.in"; exit 0`}})
	got := b.stop(t, 1)
	if got.Block || got.Reason != "" || got.StopID == "" {
		t.Errorf("outcome = %+v, want a pass with a stop ID", got)
	}
	report := b.last(t)
	if report.Tool != "antigravity" || report.Event != "stop" || runOutcome(report, "gate") != ManagedHookPass || report.StopID != got.StopID {
		t.Errorf("report = %+v", report)
	}
	content, err := os.ReadFile(filepath.Join(b.dir, "copies", "gate", "gate.in"))
	if err != nil {
		t.Fatal(err)
	}
	var input struct {
		StopHookActive bool          `json:"stop_hook_active"`
		Legato         LegatoHookCtx `json:"legato"`
	}
	if err := json.Unmarshal(content, &input); err != nil {
		t.Fatal(err)
	}
	if input.Legato.Tool != "antigravity" || input.Legato.StopID != got.StopID || input.StopHookActive {
		t.Errorf("hook input = %s", content)
	}
	if other := b.stop(t, 2); other.StopID == got.StopID {
		t.Error("two stops of a session have one stop ID")
	}
}

func TestAManagedHookEventBlocksFailsAndTimesOut(t *testing.T) {
	t.Parallel()
	b := writeEventBundle(t, "antigravity",
		eventHook{name: "blocker", scripts: map[string]string{"stop": `echo "fix the lint" >&2; exit 2`}},
		eventHook{name: "broken", scripts: map[string]string{"stop": `echo oops >&2; exit 1`}},
		eventHook{name: "json", scripts: map[string]string{"stop": `echo '{"decision":"block","reason":"and the tests"}'`}},
		eventHook{name: "slow", timeout: 1, scripts: map[string]string{"stop": `sleep 10`}},
	)
	got := b.stop(t, 1)
	want := "[legato hook blocker] fix the lint\n\n[legato hook json] and the tests"
	if !got.Block || got.Reason != want {
		t.Errorf("outcome = %+v, want a block with %q", got, want)
	}
	report := b.last(t)
	for hook, outcome := range map[string]string{"blocker": ManagedHookBlock, "broken": ManagedHookFailed, "json": ManagedHookBlock, "slow": ManagedHookTimeout} {
		if got := runOutcome(report, hook); got != outcome {
			t.Errorf("%s = %s, want %s", hook, got, outcome)
		}
	}
}

func TestAManagedHookEventCapsStopBlocks(t *testing.T) {
	t.Parallel()
	b := writeEventBundle(t, "antigravity", eventHook{name: "gate", scripts: map[string]string{"stop": `echo no >&2; exit 2`}})
	seq := 0
	stop := func() ManagedHookOutcome { seq++; return b.stop(t, seq) }
	for i := range ManagedHookStopBlocksPerTurn {
		if !stop().Block {
			t.Fatalf("stop %d of the turn passed", i+1)
		}
	}
	if got := stop(); got.Block || runOutcome(b.last(t), "gate") != ManagedHookCapped {
		t.Fatalf("a stop past the turn's cap = %+v, %+v", got, b.last(t))
	}
	blocks := ManagedHookStopBlocksPerTurn
	for blocks < ManagedHookStopBlocksPerSession {
		b.run(context.Background(), managedHookEventTurnReset, "")
		for range min(ManagedHookStopBlocksPerTurn, ManagedHookStopBlocksPerSession-blocks) {
			if !stop().Block {
				t.Fatalf("block %d passed", blocks+1)
			}
			blocks++
		}
	}
	b.run(context.Background(), managedHookEventTurnReset, "")
	if got := stop(); got.Block || runOutcome(b.last(t), "gate") != ManagedHookCapped {
		t.Fatalf("a stop past the session's cap = %+v", got)
	}
}

func TestAManagedHookEventPassesStopHookActiveOn(t *testing.T) {
	t.Parallel()
	b := writeEventBundle(t, "antigravity", eventHook{name: "gate", scripts: map[string]string{"stop": `cat > in.json`}})
	b.run(context.Background(), "stop", `{"hook_event_name":"Stop","session_id":"s-1","stop_hook_active":true}`)
	content, err := os.ReadFile(filepath.Join(b.dir, "copies", "gate", "in.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), `"stop_hook_active":true`) {
		t.Errorf("hook input = %s", content)
	}
}

func TestAManagedHookEventGivesSessionStartContextAndACanary(t *testing.T) {
	t.Parallel()
	b := writeEventBundle(t, "antigravity", eventHook{name: "intro", scripts: map[string]string{"session_start": `echo '{"hookSpecificOutput":{"additionalContext":"Use make."}}'`}})
	if got := b.run(context.Background(), managedHookEventCanary, ""); got.Block || got.Context != "" {
		t.Errorf("canary = %+v", got)
	}
	if report := b.last(t); report.Event != managedHookEventCanary || len(report.Runs) != 1 || report.Runs[0].Outcome != ManagedHookCanary {
		t.Errorf("canary report = %+v", report)
	}
	got := b.run(context.Background(), "session_start", `{"hook_event_name":"SessionStart","source":"startup","session_id":"s-1"}`)
	if got.Block || got.Context != "[legato hook intro] Use make." {
		t.Errorf("session_start = %+v", got)
	}
}

func TestACancelledManagedHookEventEndsItsHooks(t *testing.T) {
	t.Parallel()
	b := writeEventBundle(t, "antigravity", eventHook{name: "slow", scripts: map[string]string{"stop": `sleep 20`}})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	got := b.run(ctx, "stop", `{"hook_event_name":"Stop","session_id":"s-1"}`)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("the cancelled hook ran on for %s", elapsed)
	}
	if got.Block {
		t.Errorf("a cancelled hook blocked: %+v", got)
	}
	run := b.last(t).Runs[0]
	if run.Outcome != ManagedHookFailed || run.Feedback != "interrupted" {
		t.Errorf("run = %+v", run)
	}
}
