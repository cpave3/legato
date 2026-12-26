package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/service"
)

// The runner seam (spec LEG-687, Testing Decisions): `legato agent
// managed-hooks run` run as a process, this test binary started as legato,
// against a fixture bundle laid out as the bundle writer lays it out and a
// fake broker socket, fed Claude Code's recorded payloads.

// Recorded from Claude Code 2.1.322 (internal/cli/testdata/claude-hooks).
const (
	claudeStopPayload          = `{"background_tasks": [], "cwd": "/work", "effort": {"level": "medium"}, "hook_event_name": "Stop", "last_assistant_message": "scheduled", "permission_mode": "bypassPermissions", "prompt_id": "1a8eab80-9636-4e6b-8bf4-f8de0050d8bd", "session_id": "11111111-2222-3333-4444-555555555555", "stop_hook_active": false, "transcript_path": "/redacted"}`
	claudeSessionStartPayload  = `{"cwd": "/work", "hook_event_name": "SessionStart", "model": "claude-haiku-5-5", "session_id": "11111111-2222-3333-4444-555555555555", "source": "compact", "transcript_path": "/redacted"}`
	claudePromptSubmitPayload  = `{"cwd": "/work", "hook_event_name": "UserPromptSubmit", "permission_mode": "bypassPermissions", "prompt": "Reply 'scheduled' and end your turn.", "prompt_id": "1a8eab80-9636-4e6b-8bf4-f8de0050d8bd", "session_id": "11111111-2222-3333-4444-555555555555", "transcript_path": "/redacted"}`
	runnerTestBrokerTokenValue = "runner-test-token"
)

// fixtureHook is one hook of a fixture bundle: a shell script per event.
type fixtureHook struct {
	name    string
	scripts map[string]string // event -> script body
	timeout int
	missing bool // list the stop command without writing its script
}

type runnerFixture struct {
	bundle    string
	execution string
	stateRoot string
}

func newExecutionID(t *testing.T) string {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	id := "ex-runner-" + hex.EncodeToString(b)
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(service.ManagedHookStateRoot, id)) })
	return id
}

// writeRunnerBundle lays out a bundle as writeHooksContract does.
func writeRunnerBundle(t *testing.T, hooks ...fixtureHook) runnerFixture {
	t.Helper()
	return writeToolBundle(t, "claude-code", hooks...)
}

func writeToolBundle(t *testing.T, tool string, hooks ...fixtureHook) runnerFixture {
	t.Helper()
	execution := newExecutionID(t)
	bundle := filepath.Join(t.TempDir(), "legato-hooks")
	seed := filepath.Join(bundle, "seed.json")
	writeJSONFile(t, seed, map[string]any{"version": 1, "head": "abc123", "branch": "legato/x"})
	writeJSONFile(t, filepath.Join(bundle, "context.json"), service.ManagedHookContext{
		Version: 1, Tool: tool, TaskID: "task-r", ExecutionID: execution, Slot: "main", Role: "worker",
		Repo: "github.com/o/n", WorkDir: "/work",
		Workflow: service.ManagedHookWorkflow{RunID: "run-1", AttemptID: "att-1", StepID: "step-1"}, Seed: seed,
	})
	index := service.ManagedHookIndex{Version: 1, Hooks: []service.ManagedHookIndexEntry{}}
	for _, hook := range hooks {
		entry := service.ManagedHookIndexEntry{
			Name: hook.name, Dir: filepath.Join(bundle, "copies", hook.name), Env: filepath.Join(bundle, "env", hook.name+".env"),
			StateDir: filepath.Join(service.ManagedHookStateRoot, execution, hook.name), Events: map[string]service.ManagedHookHandler{},
		}
		if err := os.MkdirAll(entry.Dir, 0o755); err != nil {
			t.Fatal(err)
		}
		timeout := hook.timeout
		if timeout == 0 {
			timeout = 30
		}
		for event, body := range hook.scripts {
			script := event + ".sh"
			entry.Events[event] = service.ManagedHookHandler{Command: "./" + script, Timeout: timeout}
			if hook.missing {
				continue
			}
			if err := os.WriteFile(filepath.Join(entry.Dir, script), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		env := "LEGATO_HOOK_NAME=" + hook.name + "\nLEGATO_HOOK_DIR=" + entry.Dir + "\nLEGATO_HOOK_STATE_DIR=" + entry.StateDir + "\nLEGATO_HOOK_SEED=" + seed + "\n"
		if err := os.MkdirAll(filepath.Dir(entry.Env), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(entry.Env, []byte(env), 0o444); err != nil {
			t.Fatal(err)
		}
		index.Hooks = append(index.Hooks, entry)
	}
	writeJSONFile(t, filepath.Join(bundle, "index.json"), index)
	return runnerFixture{bundle: bundle, execution: execution}
}

func writeJSONFile(t *testing.T, path string, value any) {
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

// runnerBroker is a fake host broker: it records every request it gets.
type runnerBroker struct {
	socket string
	mu     sync.Mutex
	got    []broker.Request
}

func startRunnerBroker(t *testing.T) *runnerBroker {
	t.Helper()
	dir, err := os.MkdirTemp("", "lmh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return startRunnerBrokerAt(t, filepath.Join(dir, "b.sock"))
}

// startRunnerBrokerAt starts the fake broker on a socket path of the test's
// choosing, such as one a run found no broker on.
func startRunnerBrokerAt(t *testing.T, socket string) *runnerBroker {
	t.Helper()
	b := &runnerBroker{socket: socket}
	srv, err := broker.Listen(b.socket, func(_ context.Context, req broker.Request) (any, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.got = append(b.got, req)
		return map[string]any{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return b
}

// reports are the agent.managed_hooks reports received, oldest first.
func (b *runnerBroker) reports(t *testing.T) []cli.ManagedHooksReport {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []cli.ManagedHooksReport
	for _, req := range b.got {
		if req.Op != cli.ManagedHooksOp {
			t.Fatalf("broker got op %q, want %q", req.Op, cli.ManagedHooksOp)
		}
		if req.Token != runnerTestBrokerTokenValue {
			t.Fatalf("broker got token %q", req.Token)
		}
		var report cli.ManagedHooksReport
		if err := json.Unmarshal(req.Args, &report); err != nil {
			t.Fatalf("report %s: %v", req.Args, err)
		}
		out = append(out, report)
	}
	return out
}

func (b *runnerBroker) last(t *testing.T) cli.ManagedHooksReport {
	t.Helper()
	reports := b.reports(t)
	if len(reports) == 0 {
		t.Fatal("the broker got no report")
	}
	return reports[len(reports)-1]
}

type runnerResult struct {
	stdout, stderr string
	code           int
	elapsed        time.Duration
}

// runRunner runs `legato agent managed-hooks run` as a process.
func runRunner(t *testing.T, b *runnerBroker, bundle, event, payload string) runnerResult {
	t.Helper()
	return runToolRunner(t, b, "claude-code", bundle, event, payload)
}

func runToolRunner(t *testing.T, b *runnerBroker, tool, bundle, event, payload string) runnerResult {
	t.Helper()
	cmd := exec.Command(os.Args[0], "agent", "managed-hooks", "run", "--tool", tool, "--event", event, "--bundle", bundle)
	env := []string{runCLIChildEnv + "=1"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "LEGATO_BROKER_") {
			env = append(env, kv)
		}
	}
	if b != nil {
		env = append(env, "LEGATO_BROKER_SOCKET="+b.socket, "LEGATO_BROKER_TOKEN="+runnerTestBrokerTokenValue)
	}
	cmd.Env = env
	cmd.Stdin = strings.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	err := cmd.Run()
	res := runnerResult{stdout: stdout.String(), stderr: stderr.String(), elapsed: time.Since(start)}
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		res.code = exitErr.ExitCode()
	case err != nil:
		t.Fatal(err)
	}
	return res
}

func TestCodexManagedStop(t *testing.T) {
	t.Parallel()
	b := startRunnerBroker(t)
	fx := writeToolBundle(t, "codex", fixtureHook{name: "gate", scripts: map[string]string{
		"stop": `grep -q '"turn_id":"turn-1"' || exit 1
echo "fix the tests" >&2
exit 2`,
	}})
	var previous string
	for i := 0; i <= cli.ManagedHookStopBlocksPerTurn; i++ {
		r := runToolRunner(t, b, "codex", fx.bundle, "stop", `{"hook_event_name":"Stop","session_id":"s","turn_id":"turn-1","last_assistant_message":"done"}`)
		if r.code != 0 || r.stderr != "" {
			t.Fatalf("runner: %+v", r)
		}
		want := cli.ManagedHookBlock
		if i == cli.ManagedHookStopBlocksPerTurn {
			want = cli.ManagedHookCapped
			if r.stdout != "" {
				t.Fatalf("cap did not pass: %s", r.stdout)
			}
		} else if decision, reason := stopDecision(t, r.stdout); decision != "block" || !strings.Contains(reason, "fix the tests") {
			t.Fatal(r.stdout)
		}
		b.mu.Lock()
		requests := slices.Clone(b.got)
		b.mu.Unlock()
		if len(requests) != 2*(i+1) || requests[2*i].Op != cli.StopHoldOp || requests[2*i+1].Op != cli.ManagedHooksOp {
			t.Fatalf("requests: %+v", requests)
		}
		var hold struct {
			StopID string `json:"stop_id"`
		}
		var report cli.ManagedHooksReport
		if err := json.Unmarshal(requests[2*i].Args, &hold); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(requests[2*i+1].Args, &report); err != nil {
			t.Fatal(err)
		}
		if report.StopID == previous || report.StopID != hold.StopID || report.Tool != "codex" || outcomes(report)["gate"] != want {
			t.Fatalf("hold %+v, report %+v", hold, report)
		}
		previous = report.StopID
	}
}

func outcomes(report cli.ManagedHooksReport) map[string]string {
	got := map[string]string{}
	for _, run := range report.Runs {
		got[run.Hook] = run.Outcome
	}
	return got
}

func stopDecision(t *testing.T, stdout string) (decision, reason string) {
	t.Helper()
	var answer struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(stdout), &answer); err != nil {
		t.Fatalf("stdout %q is not Claude Code's JSON: %v", stdout, err)
	}
	return answer.Decision, answer.Reason
}

func TestManagedHooksRunnerRunsStopHooksInParallel(t *testing.T) {
	t.Parallel()
	marks := t.TempDir()
	hook := func(name string) fixtureHook {
		at := filepath.Join(marks, name)
		return fixtureHook{name: name, scripts: map[string]string{"stop": "date +%s%N > " + at + ".start; sleep 1; date +%s%N > " + at + ".end"}}
	}
	fx := writeRunnerBundle(t, hook("one"), hook("two"))
	b := startRunnerBroker(t)
	res := runRunner(t, b, fx.bundle, "stop", claudeStopPayload)
	if res.code != 0 || res.stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q; want a silent pass", res.code, res.stdout, res.stderr)
	}
	// Measured by the hooks themselves, so a slow start of the process
	// (under -race, on a loaded machine) does not count.
	mark := func(name string) int64 {
		raw, err := os.ReadFile(filepath.Join(marks, name))
		if err != nil {
			t.Fatal(err)
		}
		n, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
		if err != nil {
			t.Skipf("date cannot give nanoseconds here: %q", raw)
		}
		return n
	}
	first := min(mark("one.start"), mark("two.start"))
	lastEnd := max(mark("one.end"), mark("two.end"))
	if took := time.Duration(lastEnd - first); took >= 1800*time.Millisecond {
		t.Fatalf("two hooks of 1 s took %s from the first start to the last end; they should run in parallel", took)
	}
	report := b.last(t)
	if report.Event != "stop" || report.TaskID != "task-r" || report.ExecutionID != fx.execution || report.Tool != "claude-code" {
		t.Fatalf("report header = %+v", report)
	}
	if got := outcomes(report); got["one"] != "pass" || got["two"] != "pass" || len(got) != 2 {
		t.Fatalf("outcomes = %v", got)
	}
	for _, run := range report.Runs {
		if run.DurationMS < 900 || run.Event != "stop" {
			t.Fatalf("run %+v: want a stop run of about a second", run)
		}
	}
}

func TestManagedHooksRunnerAnyBlockWinsWithEveryReasonInNameOrder(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 8000)
	fx := writeRunnerBundle(t,
		fixtureHook{name: "b-json", scripts: map[string]string{"stop": `printf '{"decision":"block","reason":"json says no ` + long + `"}'`}},
		fixtureHook{name: "a-exit2", scripts: map[string]string{"stop": `echo "exit two says no ` + long + `" >&2; exit 2`}},
		fixtureHook{name: "c-pass", scripts: map[string]string{"stop": "exit 0"}},
	)
	b := startRunnerBroker(t)
	res := runRunner(t, b, fx.bundle, "stop", claudeStopPayload)
	if res.code != 0 {
		t.Fatalf("exit %d: the entry turns anything but 0 into a pass", res.code)
	}
	decision, reason := stopDecision(t, res.stdout)
	if decision != "block" {
		t.Fatalf("decision = %q", decision)
	}
	if n := utf8.RuneCountInString(reason); n > 10000 {
		t.Fatalf("combined reason is %d characters, over 10,000", n)
	}
	a := strings.Index(reason, "[legato hook a-exit2] exit two says no")
	bi := strings.Index(reason, "[legato hook b-json] json says no")
	if a != 0 || bi < 0 {
		t.Fatalf("reason does not open with a-exit2 then b-json:\n%.300s", reason)
	}
	if strings.Contains(reason, "c-pass") {
		t.Fatal("a passing hook's name is in the reason")
	}
	if got := outcomes(b.last(t)); got["a-exit2"] != "block" || got["b-json"] != "block" || got["c-pass"] != "pass" {
		t.Fatalf("outcomes = %v", got)
	}
	for _, run := range b.last(t).Runs {
		if run.Hook == "a-exit2" && !strings.HasPrefix(run.Feedback, "exit two says no") {
			t.Fatalf("feedback excerpt = %.80q", run.Feedback)
		}
		if utf8.RuneCountInString(run.Feedback) > cli.ManagedHookFeedbackExcerpt {
			t.Fatalf("feedback excerpt of %s is %d characters", run.Hook, utf8.RuneCountInString(run.Feedback))
		}
	}
}

func TestManagedHooksRunnerFailuresPass(t *testing.T) {
	t.Parallel()
	pidFile := filepath.Join(t.TempDir(), "pid")
	fx := writeRunnerBundle(t,
		fixtureHook{name: "exits-one", scripts: map[string]string{"stop": "echo broken >&2; exit 1"}},
		fixtureHook{name: "missing", scripts: map[string]string{"stop": ""}, missing: true},
		fixtureHook{name: "slow", timeout: 1, scripts: map[string]string{"stop": "sleep 30 & echo $! > " + pidFile + "; wait"}},
		fixtureHook{name: "plain-text", scripts: map[string]string{"stop": "echo not json; exit 0"}},
	)
	b := startRunnerBroker(t)
	res := runRunner(t, b, fx.bundle, "stop", claudeStopPayload)
	if res.code != 0 || res.stdout != "" {
		t.Fatalf("exit %d, stdout %q; failures must pass", res.code, res.stdout)
	}
	if res.elapsed > 5*time.Second {
		t.Fatalf("took %s with a 1 s time limit", res.elapsed)
	}
	got := outcomes(b.last(t))
	want := map[string]string{"exits-one": "failed", "missing": "failed", "slow": "timeout", "plain-text": "pass"}
	for name, outcome := range want {
		if got[name] != outcome {
			t.Fatalf("outcomes = %v, want %v", got, want)
		}
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if pid <= 0 {
		t.Fatalf("pid file %q", raw)
	}
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("the timed-out hook's child %d still runs", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestManagedHooksRunnerCapsStopBlocks(t *testing.T) {
	t.Parallel()
	runs := filepath.Join(t.TempDir(), "runs")
	fx := writeRunnerBundle(t, fixtureHook{name: "gate", scripts: map[string]string{"stop": "echo run >> " + runs + "; echo still failing >&2; exit 2"}})
	b := startRunnerBroker(t)
	countRuns := func() int {
		raw, _ := os.ReadFile(runs)
		return strings.Count(string(raw), "run")
	}
	for i := 1; i <= 3; i++ {
		res := runRunner(t, b, fx.bundle, "stop", claudeStopPayload)
		if decision, _ := stopDecision(t, res.stdout); decision != "block" {
			t.Fatalf("stop %d: decision %q", i, decision)
		}
	}
	res := runRunner(t, b, fx.bundle, "stop", claudeStopPayload)
	if res.code != 0 || res.stdout != "" {
		t.Fatalf("fourth stop: exit %d, stdout %q; want a silent pass", res.code, res.stdout)
	}
	if countRuns() != 3 {
		t.Fatalf("the hook ran %d times; a capped stop runs none", countRuns())
	}
	if got := outcomes(b.last(t)); got["gate"] != "capped" {
		t.Fatalf("fourth stop outcomes = %v", got)
	}

	// The prompt entry starts the turn again.
	if res := runRunner(t, b, fx.bundle, "turn_reset", claudePromptSubmitPayload); res.code != 0 || res.stdout != "" {
		t.Fatalf("turn reset: exit %d, stdout %q", res.code, res.stdout)
	}
	if decision, _ := stopDecision(t, runRunner(t, b, fx.bundle, "stop", claudeStopPayload).stdout); decision != "block" {
		t.Fatal("a stop after the prompt entry is gated again")
	}
	if last := b.last(t); last.Turn != 1 || last.Runs[0].Turn != 1 {
		t.Fatalf("turn after one reset = %d", last.Turn)
	}

	// 4 blocks so far. 16 more, three to a turn, reach the session's 20.
	blocks := 4
	for blocks < 20 {
		if blocks%3 == 0 {
			runRunner(t, b, fx.bundle, "turn_reset", claudePromptSubmitPayload)
		}
		if decision, _ := stopDecision(t, runRunner(t, b, fx.bundle, "stop", claudeStopPayload).stdout); decision != "block" {
			t.Fatalf("block %d did not block", blocks+1)
		}
		blocks++
	}
	runRunner(t, b, fx.bundle, "turn_reset", claudePromptSubmitPayload)
	res = runRunner(t, b, fx.bundle, "stop", claudeStopPayload)
	if res.stdout != "" || outcomes(b.last(t))["gate"] != "capped" {
		t.Fatalf("the 21st block in a session: stdout %q, outcomes %v", res.stdout, outcomes(b.last(t)))
	}
}

func TestManagedHooksRunnerGivesEachHookClaudeCodesPayloadAndTheLegatoObject(t *testing.T) {
	t.Parallel()
	dump := filepath.Join(t.TempDir(), "stdin.json")
	fx := writeRunnerBundle(t, fixtureHook{name: "dumper", scripts: map[string]string{
		"stop": `cat > ` + dump + `; [ "$LEGATO_HOOK_NAME" = dumper ] || exit 1; [ -d "$LEGATO_HOOK_STATE_DIR" ] || exit 1; [ "$PWD" = "$LEGATO_HOOK_DIR" ] || exit 1`,
	}})
	b := startRunnerBroker(t)
	runRunner(t, b, fx.bundle, "turn_reset", claudePromptSubmitPayload)
	runRunner(t, b, fx.bundle, "turn_reset", claudePromptSubmitPayload)
	if res := runRunner(t, b, fx.bundle, "stop", claudeStopPayload); res.code != 0 || res.stdout != "" {
		t.Fatalf("exit %d stdout %q", res.code, res.stdout)
	}
	if got := outcomes(b.last(t)); got["dumper"] != "pass" {
		t.Fatalf("the hook's environment or folder is wrong: outcomes %v", got)
	}
	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		SessionID      string            `json:"session_id"`
		HookEventName  string            `json:"hook_event_name"`
		StopHookActive *bool             `json:"stop_hook_active"`
		Last           string            `json:"last_assistant_message"`
		Legato         cli.LegatoHookCtx `json:"legato"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if payload.SessionID != "11111111-2222-3333-4444-555555555555" || payload.HookEventName != "Stop" || payload.StopHookActive == nil || payload.Last != "scheduled" {
		t.Fatalf("Claude Code's fields are not passed on: %s", raw)
	}
	want := cli.LegatoHookCtx{
		Version: 1, Tool: "claude-code", Event: "stop", TaskID: "task-r", ExecutionID: fx.execution, Slot: "main", Role: "worker",
		Repo: "github.com/o/n", WorkDir: "/work", Workflow: service.ManagedHookWorkflow{RunID: "run-1", AttemptID: "att-1", StepID: "step-1"},
		Seed: filepath.Join(fx.bundle, "seed.json"), StateDir: filepath.Join(service.ManagedHookStateRoot, fx.execution, "dumper"),
		StopID: cli.ManagedHookStopID([]byte(claudeStopPayload)), Turn: 2, StopBlocksThisTurn: 0,
	}
	if payload.Legato != want {
		t.Fatalf("legato object =\n%+v\nwant\n%+v", payload.Legato, want)
	}
}

func TestManagedHooksRunnerStopBlocksThisTurnCountsEarlierBlocks(t *testing.T) {
	t.Parallel()
	dump := filepath.Join(t.TempDir(), "stdin.json")
	fx := writeRunnerBundle(t, fixtureHook{name: "gate", scripts: map[string]string{"stop": "cat > " + dump + "; echo no >&2; exit 2"}})
	b := startRunnerBroker(t)
	runRunner(t, b, fx.bundle, "stop", claudeStopPayload)
	runRunner(t, b, fx.bundle, "stop", strings.Replace(claudeStopPayload, `"stop_hook_active": false`, `"stop_hook_active": true`, 1))
	raw, _ := os.ReadFile(dump)
	var payload struct {
		StopHookActive bool              `json:"stop_hook_active"`
		Legato         cli.LegatoHookCtx `json:"legato"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.StopHookActive || payload.Legato.StopBlocksThisTurn != 1 {
		t.Fatalf("second stop: stop_hook_active %v, stop_blocks_this_turn %d", payload.StopHookActive, payload.Legato.StopBlocksThisTurn)
	}
}

func TestManagedHooksRunnerSessionStartAddsContext(t *testing.T) {
	t.Parallel()
	fx := writeRunnerBundle(t,
		fixtureHook{name: "ctx", scripts: map[string]string{"session_start": `printf '{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"base is abc123"}}'`}},
	)
	b := startRunnerBroker(t)
	res := runRunner(t, b, fx.bundle, "session_start", claudeSessionStartPayload)
	if res.code != 0 {
		t.Fatalf("exit %d", res.code)
	}
	var answer struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &answer); err != nil {
		t.Fatalf("stdout %q: %v", res.stdout, err)
	}
	if answer.HookSpecificOutput.HookEventName != "SessionStart" || answer.HookSpecificOutput.AdditionalContext != "[legato hook ctx] base is abc123" {
		t.Fatalf("answer = %+v", answer)
	}
	if got := outcomes(b.last(t)); got["ctx"] != "pass" {
		t.Fatalf("outcomes = %v", got)
	}
}

func TestManagedHooksRunnerCanaryReportsWithoutSessionStartHooks(t *testing.T) {
	t.Parallel()
	fx := writeRunnerBundle(t, fixtureHook{name: "gate", scripts: map[string]string{"stop": "exit 0"}})
	b := startRunnerBroker(t)
	res := runRunner(t, b, fx.bundle, "canary", claudeSessionStartPayload)
	if res.code != 0 || res.stdout != "" {
		t.Fatalf("canary: exit %d stdout %q", res.code, res.stdout)
	}
	report := b.last(t)
	if report.Event != "canary" || len(report.Runs) != 1 || report.Runs[0].Outcome != "canary" || report.Runs[0].Hook != "" {
		t.Fatalf("canary report = %+v", report)
	}
}

func TestManagedHooksRunnerTurnResetReportsNothing(t *testing.T) {
	t.Parallel()
	fx := writeRunnerBundle(t, fixtureHook{name: "gate", scripts: map[string]string{"stop": "exit 0"}})
	b := startRunnerBroker(t)
	if res := runRunner(t, b, fx.bundle, "turn_reset", claudePromptSubmitPayload); res.code != 0 || res.stdout != "" {
		t.Fatalf("exit %d stdout %q", res.code, res.stdout)
	}
	if n := len(b.reports(t)); n != 0 {
		t.Fatalf("turn reset sent %d reports", n)
	}
}

func TestManagedHooksRunnerFailsOpen(t *testing.T) {
	t.Parallel()
	b := startRunnerBroker(t)
	missing := filepath.Join(t.TempDir(), "no-bundle")
	for _, event := range []string{"stop", "session_start", "canary", "turn_reset"} {
		if res := runRunner(t, b, missing, event, claudeStopPayload); res.code != 0 || res.stdout != "" {
			t.Fatalf("%s with no bundle: exit %d stdout %q", event, res.code, res.stdout)
		}
	}
	fx := writeRunnerBundle(t, fixtureHook{name: "gate", scripts: map[string]string{"stop": "echo no >&2; exit 2"}})
	if res := runRunner(t, b, fx.bundle, "stop", "not json"); res.code != 0 || res.stdout != "" {
		t.Fatalf("a bad payload: exit %d stdout %q", res.code, res.stdout)
	}
	bad := writeRunnerBundle(t)
	if err := os.Chmod(filepath.Join(bad.bundle, "index.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad.bundle, "index.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := runRunner(t, b, bad.bundle, "stop", claudeStopPayload); res.code != 0 || res.stdout != "" {
		t.Fatalf("an unreadable index: exit %d stdout %q", res.code, res.stdout)
	}
}

func TestManagedHooksRunnerDecidesWithoutABroker(t *testing.T) {
	t.Parallel()
	fx := writeRunnerBundle(t, fixtureHook{name: "gate", scripts: map[string]string{"stop": "echo no >&2; exit 2"}})
	dead := &runnerBroker{socket: filepath.Join(t.TempDir(), "gone.sock")}
	res := runRunner(t, dead, fx.bundle, "stop", claudeStopPayload)
	if decision, reason := stopDecision(t, res.stdout); decision != "block" || reason != "[legato hook gate] no" {
		t.Fatalf("decision %q reason %q", decision, reason)
	}
	if res.elapsed > 5*time.Second {
		t.Fatalf("took %s with no broker; the report never waits for one", res.elapsed)
	}
}

func TestManagedHooksRunnerCombinedFeedbackFitsForManyHooks(t *testing.T) {
	t.Parallel()
	var hooks []fixtureHook
	var names []string
	for i := range 12 {
		name := "h" + strconv.Itoa(10+i)
		names = append(names, name)
		hooks = append(hooks, fixtureHook{name: name, scripts: map[string]string{"stop": `yes é | head -n 3000 | tr -d '\n' >&2; exit 2`}})
	}
	fx := writeRunnerBundle(t, hooks...)
	_, reason := stopDecision(t, runRunner(t, startRunnerBroker(t), fx.bundle, "stop", claudeStopPayload).stdout)
	if n := utf8.RuneCountInString(reason); n > 10000 {
		t.Fatalf("combined reason is %d characters", n)
	}
	last := -1
	for _, name := range names {
		i := strings.Index(reason, "[legato hook "+name+"]")
		if i <= last {
			t.Fatalf("%s is missing or out of order", name)
		}
		last = i
	}
	if !slices.IsSorted(names) {
		t.Fatal("fixture names unsorted")
	}
}

func TestManagedHooksRunnerKeepsAnUnsentReportForTheNextOne(t *testing.T) {
	t.Parallel()
	fx := writeRunnerBundle(t, fixtureHook{name: "gate", scripts: map[string]string{"stop": "echo no >&2; exit 2"}})
	dir, err := os.MkdirTemp("", "lmh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "b.sock")

	// No broker: the run still decides.
	down := runRunner(t, &runnerBroker{socket: socket}, fx.bundle, "stop", claudeStopPayload)
	if decision, _ := stopDecision(t, down.stdout); decision != "block" {
		t.Fatalf("with the broker down: decision %q", decision)
	}

	// The broker is back: the next run delivers both, the kept one first.
	b := startRunnerBrokerAt(t, socket)
	up := runRunner(t, b, fx.bundle, "stop", claudeStopPayload)
	if decision, _ := stopDecision(t, up.stdout); decision != "block" {
		t.Fatalf("with the broker up: decision %q", decision)
	}
	reports := b.reports(t)
	if len(reports) != 1 {
		t.Fatalf("the broker got %d calls, want 1 carrying both reports", len(reports))
	}
	got := reports[0]
	if len(got.Earlier) != 1 || got.Earlier[0].Event != "stop" || outcomes(got.Earlier[0])["gate"] != "block" || got.Earlier[0].ExecutionID != fx.execution {
		t.Fatalf("earlier = %+v, want the unsent block", got.Earlier)
	}
	if outcomes(got)["gate"] != "block" {
		t.Fatalf("report = %+v", got)
	}

	// Delivered once: a third run sends only its own.
	runRunner(t, b, fx.bundle, "stop", claudeStopPayload)
	if third := b.last(t); len(third.Earlier) != 0 {
		t.Fatalf("the outbox was sent again: %+v", third.Earlier)
	}
}

// The runner and Legato's state hook name a Stop alike, whatever newline
// the state plugin strips (G1, LEG-700).
func TestManagedHooksRunnerNamesTheStopAsTheStateHookDoes(t *testing.T) {
	t.Parallel()
	seen := filepath.Join(t.TempDir(), "legato.json")
	fx := writeRunnerBundle(t, fixtureHook{name: "gate", scripts: map[string]string{"stop": "cat > " + seen}})
	b := startRunnerBroker(t)
	runRunner(t, b, fx.bundle, "stop", claudeStopPayload+"\n")
	hook, err := cli.ParseClaudeHook([]byte(claudeStopPayload))
	if err != nil || hook.StopID == "" {
		t.Fatalf("state hook's stop_id %q (%v)", hook.StopID, err)
	}
	report := b.last(t)
	if report.StopID != hook.StopID || len(report.Runs) != 1 || report.Runs[0].StopID != hook.StopID {
		t.Fatalf("report stop_id %q, runs %+v; want %q", report.StopID, report.Runs, hook.StopID)
	}
	var input struct {
		Legato cli.LegatoHookCtx `json:"legato"`
	}
	raw, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &input); err != nil || input.Legato.StopID != hook.StopID {
		t.Fatalf("the hook's legato.stop_id = %q (%v), want %q", input.Legato.StopID, err, hook.StopID)
	}
	capped := writeRunnerBundle(t, fixtureHook{name: "gate", scripts: map[string]string{"stop": "echo no >&2; exit 2"}})
	for range 4 {
		runRunner(t, b, capped.bundle, "stop", claudeStopPayload)
	}
	if last := b.last(t); outcomes(last)["gate"] != "capped" || last.StopID != hook.StopID {
		t.Fatalf("capped report %+v, want stop_id %q", last, hook.StopID)
	}
}
