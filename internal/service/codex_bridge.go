package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/codexbridge"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/leaf/bridgelock"
)

// codexAgentKind is the adapter name of Codex agents.
const codexAgentKind = "codex"

// discoverCodexBridge binds a Codex agent to the bridge its session is
// running.
//
// A bridge binds itself once its terminal has attached, so this is the way
// back after the binding was lost while the session lived on: a downgrade to
// tmux, a snapshot failure that invalidated it, or a Legato restart. The
// bridge speaks the native protocol Chimera endpoints speak and is bound in
// the same columns, which is why the rest of Legato cannot tell them apart.
func (a *agentService) discoverCodexBridge(ctx context.Context, taskID string, agentSessionID int) error {
	return a.discoverBridge(ctx, taskID, agentSessionID, "Codex", codexbridge.ReadLockfile)
}

// discoverBridge binds an agent to the bridge a lockfile in Legato's runtime
// directory advertises for its task, once it checks that the endpoint is
// loopback, alive and serving that task.
func (a *agentService) discoverBridge(ctx context.Context, taskID string, agentSessionID int, kind string, read func(runtimeDir, taskID string) (bridgelock.Lockfile, error)) error {
	lockfile, err := read(ipc.SocketDir(), taskID)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrChimeraDiscoveryNotFound
	}
	if err != nil {
		return fmt.Errorf("reading the %s bridge lockfile: %w", kind, err)
	}
	if !isLoopbackHTTPURL(lockfile.URL) || !nativeEndpointServes(ctx, lockfile.URL, lockfile.SessionID, taskID) {
		return ErrChimeraDiscoveryNotFound
	}
	if err := a.bindBridge(ctx, agentSessionID, lockfile.SessionID, lockfile.URL); err != nil {
		return fmt.Errorf("persisting %s bridge discovery: %w", kind, err)
	}
	if a.bus != nil {
		a.bus.PublishAgentChimeraDiscovered(taskID)
	}
	return nil
}

// NativeEndpointRecoverer restores the native connections of running agents.
type NativeEndpointRecoverer interface {
	// RecoverNativeEndpoints returns how many agents it bound again.
	RecoverNativeEndpoints(ctx context.Context) int
}

// RecoverNativeEndpoints brings running agents' native connections back to
// what is actually alive. It is run when Legato starts.
//
// A native endpoint (a Chimera instance, a Claude Code or Codex bridge) lives
// with its agent session, not with Legato, and its binding is stored. Most
// connections therefore survive a restart untouched. What does not is a
// binding that was lost while the endpoint lived on (a snapshot that failed
// at the wrong moment, a launch-time discovery the old process never
// finished) and a binding to an endpoint that has since gone:
//
//   - a binding whose endpoint still answers is left exactly as it is;
//   - an agent with no usable binding is bound to the endpoint its session
//     advertises, when one is alive and serves that agent;
//   - a binding to an endpoint that is gone, with nothing to replace it, is
//     cleared, so the agent is shown through its terminal.
//
// An agent the person switched to its terminal on purpose (native_off) is
// left there; upgrading it again clears the mark.
func (a *agentService) RecoverNativeEndpoints(ctx context.Context) int {
	sessions, err := a.store.ListAgentSessions(ctx)
	if err != nil {
		return 0
	}
	recovered, live, unbound := 0, 0, 0
	// One line for every pass, so a log without "recovered" lines still
	// says recovery ran: a live binding is kept silently, and a Claude Code
	// bridge hosted by the broker binds itself again without passing here.
	defer func() {
		log.Printf("native recovery: %d binding(s) live, %d recovered, %d agent(s) left on their terminal", live, recovered, unbound)
	}()
	for _, session := range sessions {
		if session.Status != "running" || session.NativeOff {
			continue
		}
		bound := session.ChimeraEndpoint != nil && session.ChimeraSessionID != nil
		if bound {
			class := probeNativeEndpoint(ctx, *session.ChimeraEndpoint, *session.ChimeraSessionID)
			if class == "" {
				live++
				continue
			}
			if class != chimera.FailureGone && class != chimera.FailureRefused {
				// Alive but failing for the moment, or refusing Legato's
				// credentials: nothing proves it gone, so keep it.
				log.Printf("native binding for %s kept: startup probe failed (%s)", session.TaskID, class)
				continue
			}
			if session.AgentKind == "chimera" {
				cleared, err := a.store.ClearChimeraDiscoveryForSession(ctx, session.ID, *session.ChimeraSessionID, *session.ChimeraEndpoint)
				if err != nil || !cleared {
					continue
				}
				log.Printf("native binding for %s cleared: startup_probe_%s", session.TaskID, class)
			}
		}
		err := a.DiscoverChimera(WithAgentSlot(ctx, session.Slot), session.TaskID)
		switch {
		case err == nil:
			recovered++
			log.Printf("native endpoint recovered for %s (%s)", session.TaskID, session.AgentKind)
		case bound:
			unbound++
			log.Printf("native endpoint not recovered for %s (%s): %v", session.TaskID, session.AgentKind, err)
			if _, err := a.store.ClearChimeraDiscoveryForSession(ctx, session.ID, *session.ChimeraSessionID, *session.ChimeraEndpoint); err == nil && a.bus != nil {
				a.bus.PublishAgentChimeraDiscovered(session.TaskID)
			}
		default:
			unbound++
		}
	}
	return recovered
}

// probeNativeEndpoint asks endpoint for the session it was bound for and
// returns "" when it answers, else the chimera failure class of why not. The
// session's name is not checked: the binding was verified when it was made,
// and an ephemeral session has a name of its own.
func probeNativeEndpoint(ctx context.Context, endpoint, sessionID string) string {
	requestCtx, cancel := context.WithTimeout(ctx, chimeraDiscoveryRequestTimeout)
	defer cancel()
	client := chimera.NewClientWithHTTPClient(endpoint, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}})
	_, err := client.GetSession(requestCtx, sessionID)
	return chimera.FailureClass(err)
}
