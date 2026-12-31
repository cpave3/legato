package cli

import (
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"time"

	"github.com/cpave3/legato/internal/engine/acpbridge"
	"github.com/cpave3/legato/internal/engine/pibridge"
	"github.com/cpave3/legato/internal/service"
)

// acpHooks runs an ACP agent's managed hooks in its bridge (LEG-979). An
// ACP agent has no hooks Legato can give it, but its bridge sees every turn
// start and end, so it runs the runner's core (RunManagedHookEvent) on the
// bundle the spawn laid out: the canary and session_start as the session
// opens, the turn reset as a turn starts, and the stop hooks as a turn ends
// cleanly, holding the stop with the host first so the agent's card names
// them and its answer settles the agent as Claude Code's does. See
// docs/ai/managed-hooks.md § ACP agents.
type acpHooks struct {
	tool, bundle, stateRoot string
	host                    BridgeHost
	// stopHooks says the bundle has a stop hook, so a stop is held.
	stopHooks bool
	// run tells this bridge's stops apart from those of another run of a
	// bridge for the same execution.
	run string
}

// hooks is the run's managed hooks, nil without a bundle that can be read.
func (r *acpRun) hooks() *acpHooks {
	return loadManagedHooks(r.opts.Tool, r.opts.HooksBundle, r.opts.HooksStateRoot, r.host)
}

func loadManagedHooks(tool, bundle, stateRoot string, host BridgeHost) *acpHooks {
	if bundle == "" {
		return nil
	}
	var index service.ManagedHookIndex
	if err := readContractFile(filepath.Join(bundle, "index.json"), &index); err != nil {
		log.Printf("%s bridge: the managed hooks are not run: %v", tool, err)
		return nil
	}
	h := &acpHooks{tool: tool, bundle: bundle, stateRoot: stateRoot, host: host, run: newReportID()}
	for _, hook := range index.Hooks {
		if _, ok := hook.Events["stop"]; ok {
			h.stopHooks = true
		}
	}
	return h
}

func (h *acpHooks) event(ctx context.Context, event string, payload []byte) ManagedHookOutcome {
	return RunManagedHookEvent(ctx, ManagedHooksRunOptions{
		Tool: h.tool, Event: event, Bundle: h.bundle, StateRoot: h.stateRoot, Stderr: log.Writer(),
		Report: func(report ManagedHooksReport) error {
			reportCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer stop()
			return h.host.ManagedHooks(reportCtx, report)
		},
	}, payload)
}

// open runs the canary, then the session_start hooks, whose context leads
// the first prompt.
func (h *acpHooks) open(ctx context.Context, opened acpbridge.Opened) string {
	h.event(ctx, managedHookEventCanary, nil)
	source := "startup"
	if opened.Resumed {
		source = "resume"
	}
	payload, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "source": source, "session_id": opened.SessionID, "cwd": opened.CWD})
	return h.event(ctx, "session_start", payload).Context
}

func (h *acpHooks) turnStart() {
	h.event(context.Background(), managedHookEventTurnReset, nil)
}

// stop runs the stop hooks of a turn that ended cleanly. The payload is
// Claude Code's Stop as far as ACP can give it, with what tells this stop
// apart from every other (its stop_id comes from it).
func (h *acpHooks) stop(ctx context.Context, stop acpbridge.Stop) acpbridge.StopDecision {
	payload, err := json.Marshal(map[string]any{
		"hook_event_name": "Stop", "session_id": stop.SessionID, "cwd": stop.CWD,
		"stop_hook_active": stop.ContinuationActive, "last_assistant_message": stop.LastAssistantMessage,
		"stop_seq": stop.Seq, "bridge_run": h.run,
	})
	if err != nil {
		return acpbridge.StopDecision{}
	}
	if h.stopHooks {
		holdCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		// codeeval-ignore lost-errors/log-and-continue: the hooks still run and decide; only the card's "checking" line and the host's hold are missing, and the bridge's own idle report settles the agent
		if err := h.host.HoldStop(holdCtx, ManagedHookStopID(payload)); err != nil {
			log.Printf("%s bridge: holding the stop: %v", h.tool, err)
		}
		cancel()
	}
	outcome := h.event(ctx, "stop", payload)
	return acpbridge.StopDecision{Block: outcome.Block, Reason: outcome.Reason}
}

func (h *acpHooks) openPi(ctx context.Context, opened pibridge.Opened) string {
	return h.open(ctx, acpbridge.Opened{SessionID: opened.SessionID, CWD: opened.CWD, Resumed: opened.Resumed})
}

func (h *acpHooks) stopPi(ctx context.Context, stop pibridge.Stop) pibridge.StopDecision {
	decision := h.stop(ctx, acpbridge.Stop{
		SessionID:            stop.SessionID,
		CWD:                  stop.CWD,
		Seq:                  stop.Seq,
		ContinuationActive:   stop.ContinuationActive,
		LastAssistantMessage: stop.LastAssistantMessage,
	})
	return pibridge.StopDecision{Block: decision.Block, Reason: decision.Reason}
}
