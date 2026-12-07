package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/acpbridge"
	"github.com/cpave3/legato/internal/engine/ipc"
)

// A Legato that restarted finds an Antigravity agent's bridge again from its
// lockfile, but only one on loopback that serves the task.
func TestDiscoverRebindsAnAntigravityAgentToItsBridge(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	svc, s, publisher := newDiscoveryTestService(t)
	runningAgent(t, s, "TASK-9", "antigravity")

	remote := "http://192.0.2.1:9/secret"
	if err := acpbridge.WriteLockfile(ipc.SocketDir(), "TASK-9", acpbridge.Lockfile{SessionID: "TASK-9", URL: remote}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DiscoverChimera(context.Background(), "TASK-9"); err != ErrChimeraDiscoveryNotFound {
		t.Fatalf("a bridge off loopback: %v", err)
	}

	endpoint := nativeEndpoint(t, "TASK-9", "TASK-9")
	if err := acpbridge.WriteLockfile(ipc.SocketDir(), "TASK-9", acpbridge.Lockfile{SessionID: "TASK-9", URL: endpoint}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DiscoverChimera(context.Background(), "TASK-9"); err != nil {
		t.Fatal(err)
	}
	if sessionID, bound := binding(t, s, "TASK-9"); sessionID != "TASK-9" || bound != endpoint {
		t.Fatalf("binding = %q / %q", sessionID, bound)
	}
	if len(publisher.discoveries) != 1 {
		t.Fatalf("discoveries = %v", publisher.discoveries)
	}
}
