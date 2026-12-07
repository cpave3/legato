package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// A hook's resources are found among the configuration's resources, and
// the sandbox is told where the managed-hooks folder is, to hide it.
func TestManagedHooksFindTheConfiguredResourcesAndTheSandboxHidesTheirFolder(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	dir := t.TempDir()
	binary := filepath.Join(t.TempDir(), "codeeval")
	if err := os.WriteFile(binary, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "gate"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "name: gate\ndescription: gate.\nresources: [codeeval]\nevents:\n  stop: {command: ./stop.sh}\n"
	if err := os.WriteFile(filepath.Join(dir, "gate", "HOOK.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		ManagedHooks: config.ManagedHooksConfig{Dir: dir},
		Resources:    []config.ResourceConfig{{Name: "codeeval", Paths: []config.ResourcePathConfig{{Path: binary, Access: "read"}}}},
	}

	set, err := managedHookService(cfg, db).ManagedHooks(context.Background(), service.CapabilityRequest{AgentKind: "claude-code", ToolTakesHooks: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Hooks) != 1 || !set.Hooks[0].On() {
		t.Fatalf("hooks = %+v, want gate on with its configured resource", set.Hooks)
	}
	cfg.Agents.Sandbox.Enabled = true
	if got := sandboxSettings(cfg, nil).Base.ManagedHooksDir; got != dir {
		t.Fatalf("the sandbox's managed-hooks folder = %q, want %q", got, dir)
	}
}
