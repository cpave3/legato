package main

import (
	"context"
	"time"

	"github.com/cpave3/legato/internal/service"
)

// nativeRecoveryTimeout bounds the startup pass over running agents: each
// endpoint is probed with a short timeout of its own.
const nativeRecoveryTimeout = time.Minute

// recoverNativeEndpoints restores the native connections of agents that were
// already running when Legato started. Their endpoints (Chimera instances,
// Claude Code and Codex bridges) live with the agent sessions, so a restart
// of Legato leaves them up; this binds again the ones whose binding was lost
// and clears bindings to endpoints that are gone. It runs in the background:
// startup does not wait on other processes. Then, for as long as this Legato
// runs, it adopts the launch messages of processes that ended before
// delivering them, such as `legato workflow run` from a shell (LEG-871).
func recoverNativeEndpoints(agents service.AgentService) {
	recoverer, ok := agents.(service.NativeEndpointRecoverer)
	if !ok {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), nativeRecoveryTimeout)
		recoverer.RecoverNativeEndpoints(ctx)
		cancel()
		// With the endpoints bound again, launch messages a restart
		// interrupted go out over them, with a budget of their own: a slow
		// scan above does not use it up.
		if resumer, ok := agents.(service.LaunchMessageResumer); ok {
			ctx, cancel := context.WithTimeout(context.Background(), nativeRecoveryTimeout)
			resumer.ResumeLaunchMessages(ctx)
			cancel()
			sweepOrphanedLaunchMessages(resumer, service.LaunchOrphanSweep)
		}
	}()
}

// sweepOrphanedLaunchMessages adopts orphaned launch messages every interval,
// for the life of the process.
func sweepOrphanedLaunchMessages(resumer service.LaunchMessageResumer, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		ctx, cancel := context.WithTimeout(context.Background(), nativeRecoveryTimeout)
		resumer.AdoptOrphanedLaunchMessages(ctx)
		cancel()
	}
}
