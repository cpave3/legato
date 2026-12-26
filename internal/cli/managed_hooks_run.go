package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/service"
)

// The managed-hooks runner (spec LEG-687, "The runner"; LEG-698): `legato
// agent managed-hooks run --tool claude-code --event <event> --bundle
// <folder>`, which the entries of the legato-hooks plugin call. It reads the
// tool's payload on stdin, runs the event's hooks of the bundle in
// parallel, combines what they say and answers the tool. See
// docs/ai/managed-hooks.md § The runner.
//
// Every failure of the runner itself passes: it answers nothing and exits
// 0. It never answers with exit 2, which the plugin's entry turns into a
// pass (§ Entries fail open): a block is Claude Code's JSON decision on
// stdout.

// ManagedHooksOp is the broker op the runner reports its runs through
// (brokerManagedHooks, managed_hooks_report.go).
const ManagedHooksOp = "agent.managed_hooks"

// The runner's internal events, beside the author events it delivers
// (hooks.HooksEventCanary, hooks.HooksEventTurnReset name the same).
const (
	managedHookEventCanary    = "canary"
	managedHookEventTurnReset = "turn_reset"
)

// Outcomes of a run, as the runner reports them. The host adds
// skipped:step-complete and unreported (LEG-699, LEG-700).
const (
	ManagedHookPass    = "pass"
	ManagedHookBlock   = "block"
	ManagedHookFailed  = "failed"
	ManagedHookTimeout = "timeout"
	ManagedHookCapped  = "capped"
	ManagedHookCanary  = "canary"
)

// Limits of the runner.
const (
	// ManagedHookFeedbackLimit bounds the combined feedback a tool is
	// given, in characters (Chimera's limit on a reason, used for both).
	ManagedHookFeedbackLimit = 10000
	// ManagedHookFeedbackExcerpt bounds a run's feedback in its report.
	ManagedHookFeedbackExcerpt = 500
	// ManagedHookStopBlocksPerTurn and ManagedHookStopBlocksPerSession cap
	// the Stop blocks: past either, a Stop runs no hooks and goes through.
	ManagedHookStopBlocksPerTurn    = 3
	ManagedHookStopBlocksPerSession = 20
	// managedHookOutputCap bounds what is kept of a hook's stdout and of
	// its stderr.
	managedHookOutputCap = 64 << 10
	// managedHookPipeGrace is how long the runner waits, after a hook
	// exits, for a child it left in the background to let go of its
	// output.
	managedHookPipeGrace = 500 * time.Millisecond
)

// ManagedHooksReport is the wire contract of the broker op
// agent.managed_hooks: one report per runner call, with a run per hook.
type ManagedHooksReport struct {
	// ReportID names this report, so one sent again from the outbox after
	// the host recorded it is recorded once.
	ReportID    string           `json:"report_id,omitempty"`
	TaskID      string           `json:"task_id"`
	ExecutionID string           `json:"execution_id"`
	Tool        string           `json:"tool"`
	Event       string           `json:"event"`
	Turn        int              `json:"turn"`
	StopID      string           `json:"stop_id"`
	Runs        []ManagedHookRun `json:"runs"`
	// Earlier are reports a call could not send, from the runner's outbox,
	// oldest first: sent with the next report that reaches the host.
	Earlier []ManagedHooksReport `json:"earlier,omitempty"`
}

// ManagedHookRun is one hook's run. Hook is empty for the canary.
type ManagedHookRun struct {
	Hook       string `json:"hook"`
	Event      string `json:"event"`
	Outcome    string `json:"outcome"`
	DurationMS int64  `json:"duration_ms"`
	Turn       int    `json:"turn"`
	StopID     string `json:"stop_id"`
	// Feedback is an excerpt: the reason of a block, the end of a
	// failure's stderr, at most ManagedHookFeedbackExcerpt characters.
	Feedback string `json:"feedback,omitempty"`
}

// LegatoHookCtx is the legato object each hook finds in its payload.
type LegatoHookCtx struct {
	Version            int                         `json:"version"`
	Tool               string                      `json:"tool"`
	Event              string                      `json:"event"`
	TaskID             string                      `json:"task_id"`
	ExecutionID        string                      `json:"execution_id"`
	Slot               string                      `json:"slot"`
	Role               string                      `json:"role"`
	Repo               string                      `json:"repo"`
	WorkDir            string                      `json:"work_dir"`
	Workflow           service.ManagedHookWorkflow `json:"workflow"`
	Seed               string                      `json:"seed"`
	StateDir           string                      `json:"state_dir"`
	StopID             string                      `json:"stop_id"`
	Turn               int                         `json:"turn"`
	StopBlocksThisTurn int                         `json:"stop_blocks_this_turn"`
}

// ManagedHooksRunOptions is one call of the runner.
type ManagedHooksRunOptions struct {
	Tool, Event, Bundle string
	Stdin               io.Reader
	Stdout, Stderr      io.Writer
	// Report sends the call's report; its failure is the caller's to
	// ignore. Nil reports nothing.
	Report func(ManagedHooksReport) error
	// HoldStop is for a runner that also reports the start of a stop check.
	HoldStop func(context.Context, string) error
	// StateRoot holds each execution's runner state; empty is
	// service.ManagedHookStateRoot.
	StateRoot string
}

// RunManagedHooks runs one call of the runner and returns its exit code,
// which is always 0. Claude Code and Codex take the same JSON answer.
func RunManagedHooks(opts ManagedHooksRunOptions) int {
	r := newHookRunner(opts)
	if r.opts.Tool != "claude-code" && r.opts.Tool != "codex" {
		fmt.Fprintf(r.opts.Stderr, "legato managed hooks: the tool %q has no managed hooks runner; passing\n", r.opts.Tool)
		return 0
	}
	payload, payloadErr := io.ReadAll(io.LimitReader(r.opts.Stdin, 16<<20))
	outcome, err := r.run(context.Background(), payload, payloadErr)
	if err == nil {
		err = r.answer(outcome)
	}
	if err != nil {
		fmt.Fprintf(r.opts.Stderr, "legato managed hooks: %v; passing\n", err)
	}
	return 0
}

// ManagedHookOutcome is what one event's hooks decided.
type ManagedHookOutcome struct {
	// Block says a stop hook blocked; Reason is then every block's
	// feedback, combined, for the agent.
	Block  bool
	Reason string
	// Context is what session_start hooks said (their block reasons with
	// it, which a session's start cannot act on), combined.
	Context string
	// StopID names a stop as ManagedHookStopID does.
	StopID string
}

// RunManagedHookEvent runs one event of the bundle for an agent tool that
// runs its hooks in its own process (an ACP bridge), with the same caps
// and reports as RunManagedHooks, and returns what they decided. Every
// failure of the runner passes, written to opts.Stderr. Cancelling ctx
// ends the hooks still running, as failed.
func RunManagedHookEvent(ctx context.Context, opts ManagedHooksRunOptions, payload []byte) ManagedHookOutcome {
	r := newHookRunner(opts)
	outcome, err := r.run(ctx, payload, nil)
	if err != nil {
		fmt.Fprintf(r.opts.Stderr, "legato managed hooks: %v; passing\n", err)
		return ManagedHookOutcome{StopID: r.stopID}
	}
	return outcome
}

func newHookRunner(opts ManagedHooksRunOptions) *hookRunner {
	r := &hookRunner{opts: opts}
	if r.opts.StateRoot == "" {
		r.opts.StateRoot = service.ManagedHookStateRoot
	}
	if r.opts.Stderr == nil {
		r.opts.Stderr = io.Discard
	}
	if r.opts.Stdout == nil {
		r.opts.Stdout = io.Discard
	}
	if r.opts.Stdin == nil {
		r.opts.Stdin = strings.NewReader("")
	}
	return r
}

type hookRunner struct {
	opts  ManagedHooksRunOptions
	ctx   service.ManagedHookContext
	index service.ManagedHookIndex
	// stopID names a Stop as Legato's state hook does (ManagedHookStopID).
	stopID string
}

func (r *hookRunner) run(ctx context.Context, payload []byte, payloadErr error) (ManagedHookOutcome, error) {
	event := r.opts.Event
	if event != managedHookEventCanary && event != managedHookEventTurnReset && event != "session_start" && event != "stop" {
		return ManagedHookOutcome{}, fmt.Errorf("the event %q is not delivered", event)
	}
	if err := r.readBundle(); err != nil {
		return ManagedHookOutcome{}, err
	}
	state, err := r.openState()
	if err != nil {
		return ManagedHookOutcome{}, err
	}
	switch event {
	case managedHookEventTurnReset:
		_, err := state.update(func(s *runnerState) { s.Turn++; s.StopBlocksThisTurn = 0 })
		return ManagedHookOutcome{}, err
	case managedHookEventCanary:
		current, err := state.read()
		if err != nil {
			return ManagedHookOutcome{}, err
		}
		r.report(event, current.Turn, []ManagedHookRun{{Event: event, Outcome: ManagedHookCanary, Turn: current.Turn}})
		return ManagedHookOutcome{}, nil
	}
	if payloadErr != nil {
		return ManagedHookOutcome{}, payloadErr
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil || fields == nil {
		return ManagedHookOutcome{}, fmt.Errorf("the payload is not a JSON object")
	}
	if event == "stop" {
		r.stopID = ManagedHookStopID(payload)
		if r.opts.Tool == "codex" {
			// A continuation can return exactly the same message in the
			// same turn. Only this process needs to identify the stop.
			r.stopID = newReportID()
		}
	}
	outcome := ManagedHookOutcome{StopID: r.stopID}
	hooks := r.hooksFor(event)
	if len(hooks) == 0 {
		return outcome, nil
	}
	if event == "stop" && r.opts.HoldStop != nil {
		if err := r.opts.HoldStop(ctx, r.stopID); err != nil {
			fmt.Fprintf(r.opts.Stderr, "legato managed hooks: holding stop: %v\n", err)
		}
	}
	current, err := state.read()
	if err != nil {
		return outcome, err
	}
	if event == "stop" && (current.StopBlocksThisTurn >= ManagedHookStopBlocksPerTurn || current.StopBlocksSession >= ManagedHookStopBlocksPerSession) {
		runs := make([]ManagedHookRun, 0, len(hooks))
		for _, hook := range hooks {
			runs = append(runs, ManagedHookRun{Hook: hook.Name, Event: event, Outcome: ManagedHookCapped, Turn: current.Turn, StopID: r.stopID})
		}
		r.report(event, current.Turn, runs)
		return outcome, nil
	}
	if event == "stop" {
		if _, ok := fields["stop_hook_active"]; !ok {
			fields["stop_hook_active"] = json.RawMessage("false")
		}
	}
	results := r.runAll(ctx, hooks, fields, current)
	runs, blocks, contexts := splitResults(results)
	if event == "stop" && len(blocks) > 0 {
		if _, err := state.update(func(s *runnerState) { s.StopBlocksThisTurn++; s.StopBlocksSession++ }); err != nil {
			fmt.Fprintf(r.opts.Stderr, "legato managed hooks: counting the block: %v\n", err)
		}
	}
	r.report(event, current.Turn, runs)
	switch {
	case event == "stop" && len(blocks) > 0:
		outcome.Block, outcome.Reason = true, combineHookFeedback(blocks)
	case event == "session_start" && len(blocks)+len(contexts) > 0:
		outcome.Context = combineHookFeedback(append(blocks, contexts...))
	}
	return outcome, nil
}

// splitResults is each hook's run for the report, and what the blocking
// hooks and those with context said.
func splitResults(results []hookResult) (runs []ManagedHookRun, blocks, contexts []hookFeedback) {
	runs = make([]ManagedHookRun, 0, len(results))
	for _, res := range results {
		runs = append(runs, res.run)
		if res.run.Outcome == ManagedHookBlock {
			blocks = append(blocks, hookFeedback{name: res.run.Hook, text: res.reason})
		}
		if res.context != "" {
			contexts = append(contexts, hookFeedback{name: res.run.Hook, text: res.context})
		}
	}
	return runs, blocks, contexts
}

// answer tells Claude Code what the hooks decided, in its dialect: a
// Stop block as its JSON decision, SessionStart's context (and any block
// reasons, which SessionStart cannot act on) as additionalContext.
func (r *hookRunner) answer(outcome ManagedHookOutcome) error {
	var out any
	switch {
	case outcome.Block:
		out = map[string]string{"decision": "block", "reason": outcome.Reason}
	case outcome.Context != "":
		out = map[string]any{"hookSpecificOutput": map[string]string{
			"hookEventName":     "SessionStart",
			"additionalContext": outcome.Context,
		}}
	default:
		return nil
	}
	content, err := json.Marshal(out)
	if err != nil {
		return err
	}
	_, err = r.opts.Stdout.Write(content)
	return err
}

func (r *hookRunner) readBundle() error {
	if r.opts.Bundle == "" || !filepath.IsAbs(r.opts.Bundle) {
		return fmt.Errorf("the bundle %q is not an absolute path", r.opts.Bundle)
	}
	if err := readContractFile(filepath.Join(r.opts.Bundle, "context.json"), &r.ctx); err != nil {
		return err
	}
	if err := readContractFile(filepath.Join(r.opts.Bundle, "index.json"), &r.index); err != nil {
		return err
	}
	if r.ctx.Version != service.ManagedHookContractVersion || r.index.Version != service.ManagedHookContractVersion {
		return fmt.Errorf("the bundle is version %d/%d, not %d", r.ctx.Version, r.index.Version, service.ManagedHookContractVersion)
	}
	if !validStateName(r.ctx.ExecutionID) {
		return fmt.Errorf("the bundle's execution %q cannot name a state folder", r.ctx.ExecutionID)
	}
	return nil
}

func readContractFile(path string, into any) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(content, into); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return nil
}

// validStateName reports whether a name is one folder of the state root.
func validStateName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00")
}

// hooksFor are the index's hooks with a handler of event, in name order.
func (r *hookRunner) hooksFor(event string) []service.ManagedHookIndexEntry {
	var hooks []service.ManagedHookIndexEntry
	for _, hook := range r.index.Hooks {
		if _, ok := hook.Events[event]; ok && validStateName(hook.Name) {
			hooks = append(hooks, hook)
		}
	}
	slices.SortFunc(hooks, func(a, b service.ManagedHookIndexEntry) int { return strings.Compare(a.Name, b.Name) })
	return hooks
}

// report sends a call's report, with any its outbox kept, and keeps it in
// the outbox when the host cannot be reached.
func (r *hookRunner) report(event string, turn int, runs []ManagedHookRun) {
	if r.opts.Report == nil {
		return
	}
	report := ManagedHooksReport{ReportID: newReportID(), TaskID: r.ctx.TaskID, ExecutionID: r.ctx.ExecutionID, Tool: r.opts.Tool, Event: event, Turn: turn, StopID: r.stopID, Runs: runs}
	if err := r.outbox().send(report, r.opts.Report); err != nil {
		fmt.Fprintf(r.opts.Stderr, "legato managed hooks: the report was not sent: %v\n", err)
	}
}

// newReportID is a report's random name; "" only when the system has no
// randomness, and then the report is recorded each time it is sent.
func newReportID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

func (r *hookRunner) outbox() *hookOutbox {
	return &hookOutbox{dir: filepath.Join(r.opts.StateRoot, r.ctx.ExecutionID, ".runner")}
}

// managedHookOutboxLimit is how many unsent reports the outbox keeps; the
// oldest go first.
const managedHookOutboxLimit = 200

// hookOutbox holds the reports a runner call could not send, one JSON line
// each in <state root>/<execution>/.runner/outbox.jsonl, until a later call
// reaches the host and sends them with its own (LEG-699).
type hookOutbox struct{ dir string }

// send sends report with every kept one as its Earlier. When the host is
// unreachable, the report joins the outbox; when the host refuses it, the
// outbox is dropped with it, since sending it again would be refused again.
func (o *hookOutbox) send(report ManagedHooksReport, deliver func(ManagedHooksReport) error) error {
	if err := os.MkdirAll(o.dir, 0o700); err != nil {
		return deliver(report)
	}
	unlock, lockErr := (&stateFile{dir: o.dir}).lockNamed("outbox.lock")
	if lockErr != nil {
		return deliver(report)
	}
	defer unlock()
	path := filepath.Join(o.dir, "outbox.jsonl")
	kept := readOutbox(path)
	report.Earlier = kept
	err := deliver(report)
	var refusal *broker.Error
	switch {
	case err == nil, errors.As(err, &refusal):
		if len(kept) > 0 {
			_ = os.Remove(path)
		}
		return err
	}
	report.Earlier = nil
	kept = append(kept, report)
	if len(kept) > managedHookOutboxLimit {
		kept = kept[len(kept)-managedHookOutboxLimit:]
	}
	if writeErr := writeOutbox(path, kept); writeErr != nil {
		return fmt.Errorf("%w; and it was not kept: %v", err, writeErr)
	}
	return fmt.Errorf("%w; kept for the next report", err)
}

func readOutbox(path string) []ManagedHooksReport {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var kept []ManagedHooksReport
	for _, line := range bytes.Split(content, []byte("\n")) {
		var report ManagedHooksReport
		if len(bytes.TrimSpace(line)) == 0 || json.Unmarshal(line, &report) != nil {
			continue
		}
		report.Earlier = nil
		kept = append(kept, report)
	}
	return kept
}

func writeOutbox(path string, reports []ManagedHooksReport) error {
	var buf bytes.Buffer
	for _, report := range reports {
		line, err := json.Marshal(report)
		if err != nil {
			return err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

type hookFeedback struct{ name, text string }

type hookResult struct {
	run     ManagedHookRun
	reason  string
	context string
}

// runAll runs every hook at once and returns their results in name order.
func (r *hookRunner) runAll(ctx context.Context, hooks []service.ManagedHookIndexEntry, fields map[string]json.RawMessage, state runnerState) []hookResult {
	results := make([]hookResult, len(hooks))
	var wg sync.WaitGroup
	for i, hook := range hooks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = r.runHook(ctx, hook, fields, state)
		}()
	}
	wg.Wait()
	return results
}

func (r *hookRunner) runHook(ctx context.Context, hook service.ManagedHookIndexEntry, fields map[string]json.RawMessage, state runnerState) (res hookResult) {
	event := r.opts.Event
	handler := hook.Events[event]
	res = hookResult{run: ManagedHookRun{Hook: hook.Name, Event: event, Turn: state.Turn, StopID: r.stopID}}
	start := time.Now()
	defer func() { res.run.DurationMS = time.Since(start).Milliseconds() }()
	fail := func(outcome, feedback string) hookResult {
		res.run.Outcome, res.run.Feedback = outcome, excerpt(feedback, false)
		res.run.DurationMS = time.Since(start).Milliseconds()
		return res
	}

	legato := LegatoHookCtx{
		Version: service.ManagedHookContractVersion, Tool: r.opts.Tool, Event: event,
		TaskID: r.ctx.TaskID, ExecutionID: r.ctx.ExecutionID, Slot: r.ctx.Slot, Role: r.ctx.Role,
		Repo: r.ctx.Repo, WorkDir: r.ctx.WorkDir, Workflow: r.ctx.Workflow, Seed: r.ctx.Seed,
		StateDir: hook.StateDir, StopID: r.stopID, Turn: state.Turn, StopBlocksThisTurn: state.StopBlocksThisTurn,
	}
	input := make(map[string]any, len(fields)+1)
	for k, v := range fields {
		input[k] = v
	}
	input["legato"] = legato
	payload, err := json.Marshal(input)
	if err != nil {
		return fail(ManagedHookFailed, err.Error())
	}
	if hook.StateDir != "" {
		if err := os.MkdirAll(hook.StateDir, 0o700); err != nil {
			return fail(ManagedHookFailed, "its state folder: "+err.Error())
		}
	}
	env, err := hookEnv(hook.Env)
	if err != nil {
		return fail(ManagedHookFailed, "its hook.env: "+err.Error())
	}
	timeout := time.Duration(handler.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	cmd := exec.Command("/bin/sh", "-c", handler.Command)
	cmd.Dir = hook.Dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = bytes.NewReader(payload)
	stdout, stderr := &cappedBuffer{limit: managedHookOutputCap}, &cappedBuffer{limit: managedHookOutputCap}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = managedHookPipeGrace
	if err := cmd.Start(); err != nil {
		return fail(ManagedHookFailed, "it did not start: "+err.Error())
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err = <-done:
	case <-timer.C:
		// The outcome is decided before the group is killed, so a kill
		// that takes long cannot change it.
		res = fail(ManagedHookTimeout, fmt.Sprintf("timed out after %s", timeout))
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return res
	case <-ctx.Done():
		// The agent was interrupted: the hook's answer is no longer wanted.
		res = fail(ManagedHookFailed, "interrupted")
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return res
	}
	code := cmd.ProcessState.ExitCode()
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) && code < 0 {
		return fail(ManagedHookFailed, err.Error())
	}
	switch code {
	case 0:
		res.run.Outcome = ManagedHookPass
		res.reason, res.context = readClaudeAnswer(stdout.Bytes())
		if res.reason != "" {
			res.run.Outcome = ManagedHookBlock
			res.run.Feedback = excerpt(res.reason, false)
		}
	case 2:
		res.run.Outcome = ManagedHookBlock
		res.reason = strings.TrimSpace(string(stderr.Bytes()))
		if res.reason == "" {
			res.reason = "(the hook gave no reason)"
		}
		res.run.Feedback = excerpt(res.reason, false)
	default:
		feedback := fmt.Sprintf("exit %d", code)
		if tail := strings.TrimSpace(string(stderr.Bytes())); tail != "" {
			feedback += ": " + tail
		}
		return fail(ManagedHookFailed, excerpt(feedback, true))
	}
	return res
}

// readClaudeAnswer reads a hook's stdout on exit 0 as Claude Code's JSON:
// a block's reason, and any additionalContext. Anything else says nothing.
func readClaudeAnswer(stdout []byte) (reason, context string) {
	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return "", ""
	}
	var answer struct {
		Decision           string `json:"decision"`
		Reason             string `json:"reason"`
		AdditionalContext  string `json:"additionalContext"`
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if json.Unmarshal(trimmed, &answer) != nil {
		return "", ""
	}
	context = strings.TrimSpace(answer.HookSpecificOutput.AdditionalContext)
	if context == "" {
		context = strings.TrimSpace(answer.AdditionalContext)
	}
	if answer.Decision == "block" {
		reason = strings.TrimSpace(answer.Reason)
		if reason == "" {
			reason = "(the hook gave no reason)"
		}
	}
	return reason, context
}

// hookEnv reads a hook.env: KEY=VALUE lines, the value everything after
// the first =.
func hookEnv(path string) ([]string, error) {
	if path == "" {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var env []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		key, _, ok := strings.Cut(line, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("a line without KEY=: %q", line)
		}
		env = append(env, line)
	}
	return env, scanner.Err()
}

// combineHookFeedback joins each hook's feedback, prefixed [legato hook
// <name>], in name order, cut so the whole is at most
// ManagedHookFeedbackLimit characters: a short one keeps all of its text and
// leaves its share to the longer ones.
func combineHookFeedback(items []hookFeedback) string {
	items = slices.Clone(items)
	slices.SortStableFunc(items, func(a, b hookFeedback) int { return strings.Compare(a.name, b.name) })
	const separator = "\n\n"
	prefixes := make([]string, len(items))
	fixed := utf8.RuneCountInString(separator) * max(len(items)-1, 0)
	for i, item := range items {
		prefixes[i] = "[legato hook " + item.name + "] "
		fixed += utf8.RuneCountInString(prefixes[i])
	}
	budget := max(ManagedHookFeedbackLimit-fixed, 0)
	// Water-filling: the shortest first, each given at most an even share
	// of what is left.
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return utf8.RuneCountInString(items[a].text) - utf8.RuneCountInString(items[b].text)
	})
	allowed := make([]int, len(items))
	for n, i := range order {
		share := budget / (len(items) - n)
		allowed[i] = min(utf8.RuneCountInString(items[i].text), share)
		budget -= allowed[i]
	}
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = prefixes[i] + cutRunes(item.text, allowed[i])
	}
	return cutRunes(strings.Join(parts, separator), ManagedHookFeedbackLimit)
}

// cutRunes cuts text to at most n characters, ending a cut one with "…".
func cutRunes(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	if n <= 0 {
		return ""
	}
	runes := []rune(text)
	return string(runes[:n-1]) + "…"
}

// excerpt is a run's feedback for its report: the start of a reason, or
// the end (tail) of a failure's output.
func excerpt(text string, tail bool) string {
	n := ManagedHookFeedbackExcerpt
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	if !tail {
		return cutRunes(text, n)
	}
	runes := []rune(text)
	return "…" + string(runes[len(runes)-n+1:])
}

// cappedBuffer keeps the first limit bytes written to it and drops the rest.
type cappedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := b.limit - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *cappedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.buf.Bytes())
}

// runnerState is the runner's own state for one execution, kept in
// <state root>/<execution>/.runner/state.json (a hook's name cannot start
// with a dot, so it never meets a hook's state folder).
type runnerState struct {
	Version            int `json:"version"`
	Turn               int `json:"turn"`
	StopBlocksThisTurn int `json:"stop_blocks_this_turn"`
	StopBlocksSession  int `json:"stop_blocks_session"`
}

type stateFile struct{ dir string }

func (r *hookRunner) openState() (*stateFile, error) {
	dir := filepath.Join(r.opts.StateRoot, r.ctx.ExecutionID, ".runner")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &stateFile{dir: dir}, nil
}

// lock holds the state's lock until the returned func is called.
func (s *stateFile) lock() (func(), error) { return s.lockNamed("lock") }

// lockNamed holds the lock file name in the state's folder.
func (s *stateFile) lockNamed(name string) (func(), error) {
	file, err := os.OpenFile(filepath.Join(s.dir, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { _ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN); file.Close() }, nil
}

func (s *stateFile) load() (runnerState, error) {
	content, err := os.ReadFile(filepath.Join(s.dir, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return runnerState{Version: 1}, nil
	}
	if err != nil {
		return runnerState{}, err
	}
	var state runnerState
	// codeeval-ignore lost-errors/error-to-success: deliberate, as the comment below says: an unreadable state starts again rather than stopping every hook
	if err := json.Unmarshal(content, &state); err != nil {
		// A state file that cannot be read starts again rather than
		// stopping every hook.
		return runnerState{Version: 1}, nil
	}
	return state, nil
}

func (s *stateFile) read() (runnerState, error) {
	unlock, err := s.lock()
	if err != nil {
		return runnerState{}, err
	}
	defer unlock()
	return s.load()
}

// update changes the state under its lock and writes it whole.
func (s *stateFile) update(change func(*runnerState)) (runnerState, error) {
	unlock, err := s.lock()
	if err != nil {
		return runnerState{}, err
	}
	defer unlock()
	state, err := s.load()
	if err != nil {
		return state, err
	}
	change(&state)
	state.Version = 1
	content, err := json.Marshal(state)
	if err != nil {
		return state, err
	}
	tmp := filepath.Join(s.dir, "state.json.tmp")
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return state, err
	}
	return state, os.Rename(tmp, filepath.Join(s.dir, "state.json"))
}
