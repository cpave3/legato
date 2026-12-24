package cli

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// The host side of the broker: what agent-side processes of a session may
// ask the host Legato to do, each for its own execution only. Each operation
// calls the same code the CLI command does when it opens the store itself.

// BrokerCaller is who a request comes from: the session its token names.
type BrokerCaller struct {
	TaskID      string
	ExecutionID string
}

// BrokerOp is one operation.
type BrokerOp func(ctx context.Context, caller BrokerCaller, args json.RawMessage) (any, error)

// BrokerDeps is what the operations need of the host.
type BrokerDeps struct {
	Push, OS service.Notifier
	// ClaudeModels are adapters.claude-code.models, which a bridge in the
	// sandbox cannot read from the configuration.
	ClaudeModels []string
	// ClaudeRuntimeDir overrides host bridge advertisement storage in isolated instances.
	ClaudeRuntimeDir string
	ClaudeTmpDir     func(executionID string) string
	// ClaudeBridgeWait is how long claude.bridge.endpoint waits for a
	// bridge to be ready; zero means claudeBridgeEndpointWait.
	ClaudeBridgeWait time.Duration
	// TypeOperatorMessage types a message the operator wrote into the
	// terminal of an execution's agent (service.OperatorTyper); nil when this
	// host has no tmux.
	TypeOperatorMessage func(ctx context.Context, taskID, executionID, text string) error
	// Ops adds operations served by other parts of the host (tools, bridges).
	Ops map[string]BrokerOp
}

func refuse(code, message string) error { return &broker.Error{Code: code, Message: message} }

// NewBrokerHandler answers requests with the operations an agent session
// may use, after resolving its token to a running execution. A request
// that names another task or execution is refused.
func NewBrokerHandler(db *store.Store, deps BrokerDeps) broker.Handler {
	ops := map[string]BrokerOp{
		"agent.state":           brokerAgentState(db, deps),
		"agent.hook":            brokerAgentHook(db, deps),
		"agent.session_created": brokerSessionCreated(db),
		"agent.stage":           brokerAgentStage(db),
		ManagedHooksOp:          brokerManagedHooks(db, deps),
		StopHoldOp:              brokerStopHold(db),
		AgentUsageOp:            brokerAgentUsage(db),
	}
	// What a blind session may ask (LEG-762): its tool's hooks and state,
	// its bridge, Legato's MCP server, which offers it only the show tools,
	// and legato, which runs for it only workflow step (blindCommand).
	blindAllowed := map[string]bool{"agent.state": true, "agent.hook": true, "agent.session_created": true, "agent.stage": true,
		AgentUsageOp: true, "mcp.list": true, "mcp.call": true, "cli.run": true}
	for name, op := range claudeHostOps(db, deps) {
		ops[name], blindAllowed[name] = op, true
	}
	for name, op := range bridgeOps(db, deps) {
		ops[name], blindAllowed[name] = op, true
	}
	for name, op := range deps.Ops {
		ops[name] = op
	}
	// What a shadow run's agent may ask (LEG-921): what a blind session may,
	// and credential values, which the credential broker lets it only read.
	shadowAllowed := maps.Clone(blindAllowed)
	shadowAllowed["credential.value"] = true
	// A pure trial's agent (LEG-928) may ask the same; of legato it may
	// also note on its own task (trialCommand).
	return func(ctx context.Context, req broker.Request) (out any, runErr error) {
		// Broker ownership can move during authentication as well as during a
		// long poll. Do not turn host shutdown into a permanent relay failure.
		defer func() {
			if ctx.Err() != nil {
				out = nil
				runErr = refuse("host_unavailable", "Legato host is stopping")
			}
		}()
		execution, err := db.ExecutionByBrokerToken(ctx, service.HashBrokerToken(req.Token))
		if errors.Is(err, store.ErrNotFound) {
			return nil, refuse("unauthorized", "this token names no running agent session")
		}
		if err != nil {
			return nil, err
		}
		caller := BrokerCaller{TaskID: execution.ExecutionTaskID, ExecutionID: execution.ID}
		if caller.TaskID == "" {
			caller.TaskID = execution.TaskID
		}
		var named struct {
			TaskID      string `json:"task_id"`
			ExecutionID string `json:"execution_id"`
		}
		if len(req.Args) > 0 {
			if err := json.Unmarshal(req.Args, &named); err != nil {
				return nil, refuse("bad_request", "the arguments do not read")
			}
		}
		if named.TaskID != "" && named.TaskID != caller.TaskID || named.ExecutionID != "" && named.ExecutionID != caller.ExecutionID {
			return nil, refuse("forbidden", "a session can act only for itself")
		}
		op, ok := ops[req.Op]
		if !ok {
			return nil, refuse("unknown_op", "no such operation: "+req.Op)
		}
		if err := refuseTrial(ctx, db, caller, req, shadowAllowed); err != nil {
			return nil, err
		}
		return serveBlindAware(ctx, db, execution.ID, req, blindAllowed, func() (any, error) { return op(ctx, caller, req.Args) })
	}
}

// serveBlindAware runs an operation, as a blind session may (LEG-762): one
// it may not ask is refused, and what its legato command prints is
// replaced by an acknowledgement. Any other session's runs as it is.
func serveBlindAware(ctx context.Context, db *store.Store, executionID string, req broker.Request, allowed map[string]bool, run func() (any, error)) (any, error) {
	blind, err := refuseBlind(ctx, db, executionID, req, allowed)
	if err != nil {
		return nil, err
	}
	out, err := run()
	if blind && req.Op == "cli.run" && err == nil {
		return blindCommandResult(out)
	}
	return out, err
}

// blindRunResult is what cli.run answers, as it reaches the agent.
type blindRunResult struct {
	Stdout []byte `json:"stdout"`
	Stderr []byte `json:"stderr"`
	Exit   int    `json:"exit"`
}

// blindAcknowledgement is all a blind session reads of a workflow step
// command that succeeded: the run it prints holds the brief and the rounds
// before (LEG-762). Its errors, which say what to fix, reach it as they are.
var blindAcknowledgement = []byte(`{"ok":true}` + "\n")

// blindCommandResult is a blind session's command result with its output
// replaced by the acknowledgement.
func blindCommandResult(out any) (any, error) {
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	var result blindRunResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	result.Stdout = nil
	if result.Exit == 0 {
		result.Stdout = blindAcknowledgement
	}
	return result, nil
}

// refuseBlind refuses a blind session (LEG-762) what it may not ask: any
// operation but those allowed, and any legato command but workflow step
// complete and fail. It says whether the session is blind; one whose
// blindness cannot be read is refused.
func refuseBlind(ctx context.Context, db *store.Store, executionID string, req broker.Request, allowed map[string]bool) (bool, error) {
	blind, err := db.ExecutionBlind(ctx, executionID)
	if err != nil || !blind {
		return false, err
	}
	const message = "this agent is blind: it sees only what it was given, and Legato serves it nothing else"
	if !allowed[req.Op] {
		return true, refuse("blind_session", message)
	}
	if req.Op == "cli.run" && !blindCommand(req.Args) {
		return true, refuse("blind_session", message+"; of legato, it may run only workflow step complete and workflow step fail")
	}
	return true, nil
}

// blindCommand says whether a forwarded legato command is one a blind
// session may run: completing or failing its own workflow step.
func blindCommand(raw json.RawMessage) bool {
	var in struct {
		Args []string `json:"args"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || len(in.Args) < 3 {
		return false
	}
	return in.Args[0] == "workflow" && in.Args[1] == "step" && (in.Args[2] == "complete" || in.Args[2] == "fail")
}

// brokerAgentState is `legato agent state`. The hooks of `agent stopped`
// and `agent permission-resolved` read their payload on their side and
// send the activity it comes to.
func brokerAgentState(db *store.Store, deps BrokerDeps) BrokerOp {
	return func(_ context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
		var args struct {
			Activity   string `json:"activity"`
			WorkingDir string `json:"working_dir"`
			SessionID  string `json:"session_id"`
			Event      string `json:"event"`
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, refuse("bad_request", "the arguments do not read")
			}
		}
		if err := AgentState(db, AgentStateReport{TaskID: caller.TaskID, ExecutionID: caller.ExecutionID, Activity: args.Activity,
			WorkingDir: args.WorkingDir, SessionID: args.SessionID, Event: args.Event}, deps.Push, deps.OS); err != nil {
			return nil, refuse("rejected", err.Error())
		}
		return map[string]bool{"ok": true}, nil
	}
}

// brokerAgentHook is `legato agent hook claude-code`: one Claude Code hook,
// read on the agent's side by ParseClaudeHook.
func brokerAgentHook(db *store.Store, deps BrokerDeps) BrokerOp {
	return func(_ context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
		var kind struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(raw, &kind); err != nil {
			return nil, refuse("bad_request", err.Error())
		}
		if kind.Kind == "chimera" {
			var args struct {
				Hook       ChimeraHook `json:"hook"`
				WorkingDir string      `json:"working_dir"`
			}
			if err := json.Unmarshal(raw, &args); err != nil || args.Hook.Event == "" {
				return nil, refuse("bad_request", "a hook with its event is required")
			}
			if err := ApplyChimeraHook(db, ChimeraHookReport{TaskID: caller.TaskID, ExecutionID: caller.ExecutionID, WorkingDir: args.WorkingDir, Hook: args.Hook}, deps.Push, deps.OS); err != nil {
				return nil, refuse("rejected", err.Error())
			}
			return map[string]bool{"ok": true}, nil
		}
		var args struct {
			Hook       ClaudeHook `json:"hook"`
			WorkingDir string     `json:"working_dir"`
		}
		if err := json.Unmarshal(raw, &args); err != nil || args.Hook.Event == "" {
			return nil, refuse("bad_request", "a hook with its event is required")
		}
		if err := ApplyClaudeHook(db, ClaudeHookReport{TaskID: caller.TaskID, ExecutionID: caller.ExecutionID, WorkingDir: args.WorkingDir, Hook: args.Hook}, deps.Push, deps.OS); err != nil {
			return nil, refuse("rejected", err.Error())
		}
		return map[string]bool{"ok": true}, nil
	}
}

// brokerAgentUsage records the model requests a session's own agent made.
func brokerAgentUsage(db *store.Store) BrokerOp {
	return func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
		var args struct {
			Requests []service.ChimeraUsage `json:"requests"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, refuse("bad_request", "the arguments do not read")
		}
		if err := service.RecordChimeraUsage(ctx, db, caller.ExecutionID, args.Requests, time.Now().UTC()); err != nil {
			return nil, refuse("rejected", err.Error())
		}
		return map[string]bool{"ok": true}, nil
	}
}

// brokerSessionCreated is `legato agent session-created`, once the hook
// has checked the payload names the session's own task.
func brokerSessionCreated(db *store.Store) BrokerOp {
	return func(_ context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
		var args struct {
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal(raw, &args); err != nil || args.SessionID == "" {
			return nil, refuse("bad_request", "session_id is required")
		}
		if err := AgentSessionCreatedFor(db, caller.TaskID, caller.ExecutionID, args.SessionID); err != nil {
			return nil, refuse("rejected", err.Error())
		}
		return map[string]bool{"ok": true}, nil
	}
}

// callBroker is a call from an agent-side process. A tool call may run for
// a while (show_video copies a large file), so it waits longer than a hook.
func callBroker(ctx context.Context, socket, token, op string, args, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return broker.Call(ctx, socket, token, op, args, out)
}

// refuseTrial refuses a trial's agent what it may not ask: a shadow run's
// (LEG-921) or a pure trial's (LEG-928). Of the operations, only those
// allowed; of legato, only workflow step complete and fail, and for a pure
// trial a note on its own task (trialCommand). It fails closed: one whose
// mark cannot be read is refused as a shadow's. Each refusal is audited
// (auditTrialRefusal), so the trace counts it, and none asks anyone.
func refuseTrial(ctx context.Context, db *store.Store, caller BrokerCaller, req broker.Request, allowed map[string]bool) error {
	mark, err := db.ExecutionEvalMark(ctx, caller.ExecutionID)
	if err == nil && mark == "" {
		return nil
	}
	if err != nil {
		mark = store.ExecutionEvalShadow
	}
	operation := req.Op
	switch {
	case err != nil, !allowed[req.Op]:
	case req.Op == "cli.run" && !trialCommand(mark, caller, req.Args):
		operation = "legato " + strings.Join(commandArgs(req.Args, 2), " ")
	default:
		return nil
	}
	return refuseForTrial(ctx, db, caller, mark, operation)
}

// trialCommand says whether a forwarded legato command is one a trial's
// agent may run: completing or failing its step, and for a pure trial a
// note on its own task (task note <text>, or task note <its task> <text>).
func trialCommand(mark string, caller BrokerCaller, raw json.RawMessage) bool {
	if blindCommand(raw) {
		return true
	}
	if mark != store.ExecutionEvalTrial {
		return false
	}
	var in struct {
		Args []string `json:"args"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || len(in.Args) < 3 || in.Args[0] != "task" || in.Args[1] != "note" {
		return false
	}
	var positionals []string
	for _, arg := range in.Args[2:] {
		switch {
		case arg == "--json":
		case strings.HasPrefix(arg, "-"):
			return false
		default:
			positionals = append(positionals, arg)
		}
	}
	return len(positionals) == 1 || len(positionals) == 2 && positionals[0] == caller.TaskID
}

// refuseForTrial refuses a trial's agent an operation, auditing it as the
// credential broker audits its own refusals, so the trace counts it
// (broker_refusals). Its code is shadow_session or eval_session.
func refuseForTrial(ctx context.Context, db *store.Store, caller BrokerCaller, mark, operation string) error {
	code, message := "shadow_session", "this agent is a shadow run's: it may only read, so "+operation+" is refused without asking"
	if mark == store.ExecutionEvalTrial {
		code, message = "eval_session", "this agent is an eval trial's: it may act only inside its trial, so "+operation+" is refused without asking"
	}
	if _, auditErr := db.AppendCredentialAudit(ctx, store.CredentialAuditEntry{Event: "refuse", ExecutionID: caller.ExecutionID, TaskID: caller.TaskID,
		Credential: shadowAuditCredential, Operation: operation, Detail: message}); auditErr != nil {
		// codeeval-ignore lost-errors/log-and-continue: the refusal stands whether or not it is recorded; a row not written is one the trace does not count, as with the credential broker's own audit
		log.Printf("broker: auditing a trial's refusal: %v", auditErr)
	}
	return refuse(code, message)
}

// shadowAuditCredential is what an audited refusal of the host broker names
// in place of a credential: Legato itself.
const shadowAuditCredential = "legato"

// commandArgs are the first n arguments of a forwarded legato command.
func commandArgs(raw json.RawMessage, n int) []string {
	var in struct {
		Args []string `json:"args"`
	}
	_ = json.Unmarshal(raw, &in)
	if len(in.Args) > n {
		return in.Args[:n]
	}
	return in.Args
}
