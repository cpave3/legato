package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/leaf/evalsession"
	"github.com/cpave3/legato/internal/leaf/toolclock"
	"github.com/cpave3/legato/internal/service"
)

// BridgeHost is what a native bridge needs of the host Legato: the running
// agent session it serves, binding its endpoint to that session, and saving
// the conversation it can be resumed from. The store does it for a bridge
// that can open the store; the broker does it for one in Legato's sandbox.
type BridgeHost interface {
	// Session checks that the task's running agent belongs to executionID
	// (when given) and returns what the bridge needs to know of it.
	Session(ctx context.Context, taskID, executionID string) (BridgeSession, error)
	Bind(ctx context.Context, endpoint string) error
	// Unbind clears the binding when it is still endpoint's.
	Unbind(ctx context.Context, endpoint string) error
	// SaveIdentity records the provider's session ID, where it works and
	// where the provider keeps it, to resume the task's conversation.
	SaveIdentity(ctx context.Context, kind, providerSessionID, cwd, storageDir string) error
	// TurnEnded reports a main turn that ended without an answer (an
	// interrupt, an error), which no hook of the agent tool reports.
	TurnEnded(ctx context.Context, reason string) error
	// OperatorTurn reports a user message the bridge saw reach its agent
	// live, so the agent's operator items close when the operator wrote it.
	OperatorTurn(ctx context.Context, text string) error
	// ToolCalls reports when the agent last called a tool, and since when a
	// call runs, zero for none (the progress clock).
	ToolCalls(ctx context.Context, at, since time.Time) error
	// Activity reports what the agent does ("working", "waiting", "error",
	// "" between turns) and where, for an agent tool with no hooks of its
	// own to report it (an ACP agent).
	Activity(ctx context.Context, activity, workingDir string) error
	// HoldStop holds a stop of the agent while the bridge runs its managed
	// stop hooks, as Claude Code's state hook does at a Stop: its card names
	// the hooks, and the runner's report (ManagedHooks) settles it.
	HoldStop(ctx context.Context, stopID string) error
	// ManagedHooks records a report of the managed hooks the bridge ran.
	ManagedHooks(ctx context.Context, report ManagedHooksReport) error
}

// BridgeSession is the running agent session a bridge serves.
type BridgeSession struct {
	Eval      *evalsession.Plan `json:"eval,omitempty"`
	Verify    bool              `json:"verify,omitempty"`
	AgentKind string            `json:"agent_kind,omitempty"`
	// Endpoint is the endpoint bound now, "" when none.
	Endpoint string `json:"endpoint"`
	// RecordsIdentity is false for a session whose conversation the task
	// does not resume (a swarm worker, a child agent).
	RecordsIdentity bool `json:"records_identity"`
	// Models are the model IDs the native panel offers, from the host's
	// configuration, for a bridge that cannot read it.
	Models []string `json:"models,omitempty"`
}

// storeBridgeHost is the host as the store: a bridge that can open it.
type storeBridgeHost struct {
	s       *store.Store
	taskID  string
	session *store.AgentSession
	// push and os tell the person of an agent that waits, as
	// `legato agent state` does; nil tells nobody.
	push, os service.Notifier
}

// StoreBridgeHost is the host as reached through the store.
func StoreBridgeHost(s *store.Store) BridgeHost { return &storeBridgeHost{s: s} }

// WithNotifiers makes a host reached through the store tell the person of
// the activity it reports, as `legato agent state` does. A host reached
// through the broker is returned as it is: the broker tells them.
func WithNotifiers(host BridgeHost, push, os service.Notifier) BridgeHost {
	if stored, ok := host.(*storeBridgeHost); ok {
		stored.push, stored.os = push, os
	}
	return host
}

func (h *storeBridgeHost) Session(ctx context.Context, taskID, executionID string) (BridgeSession, error) {
	session, err := h.s.GetRunningAgentSession(ctx, taskID, executionID)
	if err != nil {
		return BridgeSession{}, fmt.Errorf("no running agent to bridge for task %s: %w", taskID, err)
	}
	if executionID != "" && session.ExecutionID != "" && session.ExecutionID != executionID {
		return BridgeSession{}, fmt.Errorf("execution %s does not own the running agent for task %s", executionID, taskID)
	}
	h.taskID, h.session = taskID, session
	// The store's own ownership rule decides, so a bridge never saves an
	// identity the store would refuse: the refusal would end its panel.
	owns, err := h.s.OwnsTaskConversation(ctx, taskID, session.ID, session.ExecutionID, session.AgentKind)
	if err != nil {
		return BridgeSession{}, fmt.Errorf("checking whether task %s resumes this agent's conversation: %w", taskID, err)
	}
	out := BridgeSession{AgentKind: session.AgentKind, RecordsIdentity: owns}
	if session.ExecutionID != "" {
		plan, err := h.s.EvalSessionPlan(ctx, session.ExecutionID)
		if err != nil {
			return BridgeSession{}, err
		}
		if plan != nil {
			out.Verify = len(plan.Verify) > 0
			plan.Verify = nil // expected content stays on the host
			out.Eval = plan
		}
	}
	// Chimera pushes its binding instead of reattaching from this reply;
	// its secret-bearing URL must not cross the agent's broker.
	if session.ChimeraEndpoint != nil && session.AgentKind != "chimera" {
		out.Endpoint = *session.ChimeraEndpoint
	}
	return out, nil
}

func (h *storeBridgeHost) Bind(ctx context.Context, endpoint string) error {
	var err error
	if h.session.AgentKind == "claude-code" {
		_, err = h.s.BindNativeEndpointUnlessOff(ctx, h.session.ID, h.taskID, endpoint)
	} else {
		err = h.s.UpdateChimeraDiscoveryForSession(ctx, h.session.ID, h.taskID, endpoint)
	}
	if err != nil {
		return fmt.Errorf("binding the bridge to task %s: %w", h.taskID, err)
	}
	ipc.Broadcast(ipc.Message{Type: "agents_changed", TaskID: h.taskID})
	return nil
}

func (h *storeBridgeHost) Unbind(ctx context.Context, endpoint string) error {
	cleared, err := h.s.ClearChimeraDiscoveryForSession(ctx, h.session.ID, h.taskID, endpoint)
	if err == nil && cleared {
		ipc.Broadcast(ipc.Message{Type: "agents_changed", TaskID: h.taskID})
	}
	return err
}

func (h *storeBridgeHost) SaveIdentity(ctx context.Context, kind, providerSessionID, cwd, storageDir string) error {
	changed, err := h.s.RecordTaskNativeSession(ctx, h.taskID, h.session.ID, h.session.ExecutionID, kind, providerSessionID, cwd, storageDir)
	if err != nil {
		return err
	}
	if changed {
		ipc.Broadcast(ipc.Message{Type: "agents_changed", TaskID: h.taskID})
	}
	return nil
}

func (h *storeBridgeHost) TurnEnded(_ context.Context, reason string) error {
	return ApplyTurnEnded(h.s, h.taskID, h.session.ExecutionID, reason, nil, nil)
}

func (h *storeBridgeHost) OperatorTurn(ctx context.Context, text string) error {
	_, err := service.CloseOperatorItemsOnTurn(ctx, h.s, h.taskID, h.session.ExecutionID, text)
	return err
}

func (h *storeBridgeHost) ToolCalls(_ context.Context, at, since time.Time) error {
	return ApplyClaudeHook(h.s, ClaudeHookReport{TaskID: h.taskID, ExecutionID: h.session.ExecutionID, Hook: toolCallsHook(at, since)}, nil, nil)
}

func (h *storeBridgeHost) Activity(_ context.Context, activity, workingDir string) error {
	return AgentState(h.s, AgentStateReport{TaskID: h.taskID, ExecutionID: h.session.ExecutionID, Activity: activity, WorkingDir: workingDir}, h.push, h.os)
}

func (h *storeBridgeHost) HoldStop(ctx context.Context, stopID string) error {
	return applyStopHold(ctx, h.s, BrokerCaller{TaskID: h.taskID, ExecutionID: h.session.ExecutionID}, stopID)
}

func (h *storeBridgeHost) ManagedHooks(ctx context.Context, report ManagedHooksReport) error {
	return recordManagedHooks(ctx, h.s, BrokerDeps{Push: h.push, OS: h.os}, BrokerCaller{TaskID: h.taskID, ExecutionID: h.session.ExecutionID}, report)
}

// brokerBridgeHost is the host as reached through the broker.
type brokerBridgeHost struct{ socket, token string }

// BrokerBridgeHost is the host as reached through the broker at socket,
// for the session token names.
func BrokerBridgeHost(socket, token string) BridgeHost {
	return &brokerBridgeHost{socket: socket, token: token}
}

// bridgeCallTimeout is longer than a hook's: a bridge that cannot bind
// serves nothing.
const bridgeCallTimeout = 10 * time.Second

func (h *brokerBridgeHost) call(ctx context.Context, op string, args, out any) error {
	ctx, cancel := context.WithTimeout(ctx, bridgeCallTimeout)
	defer cancel()
	return broker.Call(ctx, h.socket, h.token, op, args, out)
}

func (h *brokerBridgeHost) Session(ctx context.Context, taskID, executionID string) (BridgeSession, error) {
	var out BridgeSession
	err := h.call(ctx, "endpoint.session", map[string]string{"task_id": taskID, "execution_id": executionID}, &out)
	return out, err
}

func (h *brokerBridgeHost) Bind(ctx context.Context, endpoint string) error {
	return h.call(ctx, "endpoint.bind", map[string]string{"endpoint": endpoint}, nil)
}

func (h *brokerBridgeHost) Unbind(ctx context.Context, endpoint string) error {
	return h.call(ctx, "endpoint.unbind", map[string]string{"endpoint": endpoint}, nil)
}

func (h *brokerBridgeHost) SaveIdentity(ctx context.Context, kind, providerSessionID, cwd, storageDir string) error {
	return h.call(ctx, "resume.save", map[string]string{"kind": kind, "provider_session_id": providerSessionID, "cwd": cwd, "storage_dir": storageDir}, nil)
}

func (h *brokerBridgeHost) TurnEnded(ctx context.Context, reason string) error {
	return h.call(ctx, "agent.hook", map[string]any{"hook": ClaudeHook{Event: HookTurnEnded, Reason: reason}}, nil)
}

func (h *brokerBridgeHost) OperatorTurn(ctx context.Context, text string) error {
	if !service.IsOperatorText(text) {
		return nil
	}
	return h.call(ctx, "agent.hook", map[string]any{"hook": OperatorTurnHook(text)}, nil)
}

func (h *brokerBridgeHost) ToolCalls(ctx context.Context, at, since time.Time) error {
	return h.call(ctx, "agent.hook", map[string]any{"hook": toolCallsHook(at, since)}, nil)
}

func (h *brokerBridgeHost) Activity(ctx context.Context, activity, workingDir string) error {
	return h.call(ctx, "agent.state", map[string]string{"activity": activity, "working_dir": workingDir}, nil)
}

func (h *brokerBridgeHost) HoldStop(ctx context.Context, stopID string) error {
	return h.call(ctx, StopHoldOp, map[string]string{"stop_id": stopID}, nil)
}

// ManagedHooks reports as the runner does: never waiting for a broker that
// is not listening, so the report goes to the runner's outbox instead.
func (h *brokerBridgeHost) ManagedHooks(ctx context.Context, report ManagedHooksReport) error {
	ctx, cancel := context.WithTimeout(broker.WithoutWaiting(ctx), 2*time.Second)
	defer cancel()
	return broker.Call(ctx, h.socket, h.token, ManagedHooksOp, report, nil)
}

// reportToolCalls reports a bridge's tool calls to its host, without waiting.
func reportToolCalls(ctx context.Context, host BridgeHost, tool string) func(toolclock.Report) {
	return func(r toolclock.Report) {
		go func() {
			reportCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer stop()
			if err := host.ToolCalls(reportCtx, r.At, r.Since); err != nil {
				log.Printf("%s bridge: a tool call was not reported: %v", tool, err)
			}
		}()
	}
}

type evalHost interface {
	ObserveEval(context.Context, *evalsession.Report) error
}

func (h *storeBridgeHost) ObserveEval(ctx context.Context, r *evalsession.Report) error {
	return service.ObserveEvalSession(ctx, h.s, h.session.ExecutionID, r)
}
func (h *brokerBridgeHost) ObserveEval(ctx context.Context, r *evalsession.Report) error {
	return h.call(ctx, "endpoint.eval", struct{ Report *evalsession.Report }{r}, nil)
}

// bridgeOps serve BridgeHost over the broker, through the store, for the
// caller's own task.
func bridgeOps(db *store.Store, deps BrokerDeps) map[string]BrokerOp {
	host := func(ctx context.Context, caller BrokerCaller) (*storeBridgeHost, error) {
		h := &storeBridgeHost{s: db}
		if _, err := h.Session(ctx, caller.TaskID, caller.ExecutionID); err != nil {
			return nil, refuse("rejected", err.Error())
		}
		return h, nil
	}
	endpointArg := func(raw json.RawMessage) (string, error) {
		var args struct {
			Endpoint string `json:"endpoint"`
		}
		if err := json.Unmarshal(raw, &args); err != nil || args.Endpoint == "" {
			return "", refuse("bad_request", "endpoint is required")
		}
		return args.Endpoint, nil
	}
	return map[string]BrokerOp{
		"endpoint.eval": func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
			var args struct{ Report *evalsession.Report }
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, err
			}
			if caller.ExecutionID == "" {
				return nil, refuse("rejected", "missing execution")
			}
			return nil, service.ObserveEvalSession(ctx, db, caller.ExecutionID, args.Report)
		},
		"endpoint.session": func(ctx context.Context, caller BrokerCaller, _ json.RawMessage) (any, error) {
			h := &storeBridgeHost{s: db}
			session, err := h.Session(ctx, caller.TaskID, caller.ExecutionID)
			if err != nil {
				return nil, refuse("rejected", err.Error())
			}
			if h.session.AgentKind == "claude-code" {
				session.Endpoint = ""
				registration, lookupErr := db.NativeBridgeRegistration(ctx, h.session.ID)
				if lookupErr == nil {
					session.Endpoint = registration.PublicEndpoint
				} else if lookupErr != store.ErrNotFound {
					return nil, lookupErr
				}
			}
			session.Models = deps.ClaudeModels
			return session, nil
		},
		"endpoint.bind": func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
			owner, err := db.GetRunningAgentSession(ctx, caller.TaskID, caller.ExecutionID)
			if err != nil {
				return nil, err
			}
			if owner.AgentKind == "claude-code" {
				return nil, refuse("forbidden", "Claude bridge bindings are host-owned")
			}

			endpoint, err := endpointArg(raw)
			if err != nil {
				return nil, err
			}
			h, err := host(ctx, caller)
			if err != nil {
				return nil, err
			}
			var args struct {
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, refuse("bad_request", err.Error())
			}
			if args.SessionID != "" {
				if err := validateChimeraLinkURL(endpoint); err != nil {
					return nil, refuse("bad_request", err.Error())
				}
				return map[string]bool{"ok": true}, h.bindChimera(ctx, args.SessionID, endpoint)
			}
			return map[string]bool{"ok": true}, h.Bind(ctx, endpoint)
		},
		"endpoint.unbind": func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
			owner, err := db.GetRunningAgentSession(ctx, caller.TaskID, caller.ExecutionID)
			if err != nil {
				return nil, err
			}
			if owner.AgentKind == "claude-code" {
				return nil, refuse("forbidden", "Claude bridge bindings are host-owned")
			}

			endpoint, err := endpointArg(raw)
			if err != nil {
				return nil, err
			}
			h, err := host(ctx, caller)
			if err != nil {
				return nil, err
			}
			var args struct {
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, refuse("bad_request", err.Error())
			}
			if args.SessionID != "" {
				return map[string]bool{"ok": true}, h.unbindChimera(ctx, args.SessionID, endpoint)
			}
			return map[string]bool{"ok": true}, h.Unbind(ctx, endpoint)
		},
		// endpoint.ensure is how a Chimera link checks, and with bind
		// restores, its own session's binding. The row is the caller's, from
		// its token; the endpoint must be loopback, as endpoint.bind's is.
		"endpoint.ensure": func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
			owner, err := db.GetRunningAgentSession(ctx, caller.TaskID, caller.ExecutionID)
			if err != nil {
				return nil, err
			}
			if owner.AgentKind == "claude-code" {
				return nil, refuse("forbidden", "Claude bridge bindings are host-owned")
			}

			endpoint, err := endpointArg(raw)
			if err != nil {
				return nil, err
			}
			var args struct {
				SessionID string `json:"session_id"`
				Bind      bool   `json:"bind"`
			}
			if err := json.Unmarshal(raw, &args); err != nil || args.SessionID == "" {
				return nil, refuse("bad_request", "session_id is required")
			}
			if err := validateChimeraLinkURL(endpoint); err != nil {
				return nil, refuse("bad_request", err.Error())
			}
			h, err := host(ctx, caller)
			if err != nil {
				return nil, err
			}
			if args.Bind {
				if _, err := h.rebindChimera(ctx, args.SessionID, endpoint); err != nil {
					return nil, err
				}
			}
			state, err := h.chimeraBindingState(ctx, args.SessionID, endpoint)
			if err != nil {
				return nil, err
			}
			return map[string]string{"state": state}, nil
		},
		"resume.save": func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
			var args struct {
				Kind              string `json:"kind"`
				ProviderSessionID string `json:"provider_session_id"`
				CWD               string `json:"cwd"`
				StorageDir        string `json:"storage_dir"`
			}
			if err := json.Unmarshal(raw, &args); err != nil || args.Kind == "" || args.ProviderSessionID == "" {
				return nil, refuse("bad_request", "kind and provider_session_id are required")
			}
			h, err := host(ctx, caller)
			if err != nil {
				return nil, err
			}
			session, _ := h.Session(ctx, caller.TaskID, caller.ExecutionID)
			if !session.RecordsIdentity {
				return nil, refuse("forbidden", "this session's conversation is not the task's to resume")
			}
			if err := h.SaveIdentity(ctx, args.Kind, args.ProviderSessionID, args.CWD, args.StorageDir); err != nil {
				return nil, refuse("rejected", err.Error())
			}
			return map[string]bool{"ok": true}, nil
		},
	}
}
