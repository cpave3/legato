package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

func TestSpawnAgentLaunchModelPrecedenceAndValidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateTask(ctx, store.Task{ID: "t-1", Title: "Model test", Status: "Backlog"}); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	chimeraDir := filepath.Join(home, ".chimera")
	if err := os.MkdirAll(chimeraDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(chimeraDir, "config.json")
	cfgContent := `{"defaultModel":"default-prov/small","providers":{"default-prov":{"apiKey":"tok"},"local-prov":{"apiKey":"tok"}},"models":{"default-prov/small":{},"local-prov/My Model":{}}}`
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgStatBefore, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	chimera := hooks.NewChimeraAdapter("/usr/bin/legato")
	chimera.SetConfigReader(os.ReadFile, func(key string) string {
		if key == "HOME" {
			return home
		}
		return ""
	})
	chimera.SetTiers(map[string][]string{"small": {"--model", "default-prov/small"}})

	claude := hooks.NewClaudeCodeAdapter("/usr/bin/legato")
	claude.SetModels([]string{"claude-sonnet-4-6"})

	tm := newMockTmux()
	workDir := t.TempDir()
	svc := NewAgentService(st, tm, workDir, AgentServiceOptions{
		Adapter: chimera,
		Adapters: map[string]AIToolAdapter{
			"chimera":     chimera,
			"claude-code": claude,
		},
		NewWorkDefaults: func(context.Context, string) (NewWorkDefaults, error) {
			return NewWorkDefaults{Agent: "chimera", Tier: "small", Profile: "Economy"}, nil
		},
	})

	// 1. Capabilities include registered adapters and shell.
	reader, ok := svc.(AdapterModelCapabilitiesReader)
	if !ok {
		t.Fatal("AgentService does not implement AdapterModelCapabilitiesReader")
	}
	caps := reader.AdapterModelCapabilities(ctx, workDir)
	if !caps["chimera"].SupportsSelection || !caps["chimera"].ProviderQualified {
		t.Fatalf("chimera caps = %+v", caps["chimera"])
	}
	if !caps["claude-code"].SupportsSelection || len(caps["claude-code"].Models) != 1 {
		t.Fatalf("claude caps = %+v", caps["claude-code"])
	}
	if caps["shell"].SupportsSelection {
		t.Fatalf("shell caps should not support selection: %+v", caps["shell"])
	}

	// 2. Rejections leave zero tmux sessions started.
	for _, tc := range []struct {
		name string
		opt  AgentSpawnOptions
		want error
	}{
		{"model and tier conflict", AgentSpawnOptions{AgentKind: "chimera", Model: "local-prov/My Model", Tier: "small", WorkingDir: workDir}, ErrModelConflict},
		{"model on resume conflict", AgentSpawnOptions{AgentKind: "claude-code", Model: "claude-sonnet-4-6", SessionPolicy: "resume", ResumeSessionID: "s-1", WorkingDir: workDir}, ErrModelConflict},
		{"model and launch_args --model conflict", AgentSpawnOptions{AgentKind: "claude-code", Model: "claude-sonnet-4-6", LaunchArgs: []string{"--model", "other"}, WorkingDir: workDir}, ErrModelConflict},
		{"model on shell rejected", AgentSpawnOptions{AgentKind: "shell", Model: "claude-sonnet-4-6", WorkingDir: workDir}, ErrInvalidModel},
		{"unknown chimera provider rejected", AgentSpawnOptions{AgentKind: "chimera", Model: "ghost/model", WorkingDir: workDir}, ErrInvalidModel},
	} {
		if err := svc.SpawnAgent(ctx, "t-1", 80, 24, tc.opt); !errors.Is(err, tc.want) {
			t.Errorf("%s: SpawnAgent() err = %v, want %v", tc.name, err, tc.want)
		}
		tm.mu.Lock()
		n := len(tm.sessions)
		tm.mu.Unlock()
		if n != 0 {
			t.Fatalf("%s: expected zero tmux sessions spawned, got %d", tc.name, n)
		}
	}

	// 3. Explicit model on default agent suppresses usage profile tier (does NOT emit default-prov/small).
	if err := svc.SpawnAgent(ctx, "t-1", 80, 24, AgentSpawnOptions{Model: "local-prov/My Model", WorkingDir: workDir}); err != nil {
		t.Fatalf("SpawnAgent(explicit model) error = %v", err)
	}
	launched := strings.Join(tm.sentLinesFor("legato-t-1"), "\n")
	if !strings.Contains(launched, "local-prov/My Model") {
		t.Fatalf("launch command did not contain chosen model: %q", launched)
	}
	if strings.Contains(launched, "default-prov/small") {
		t.Fatalf("profile tier leaked into launch command despite explicit model: %q", launched)
	}

	// 4. Omitted model preserves usage profile tier.
	if err := st.CreateTask(ctx, store.Task{ID: "t-2", Title: "Default tier", Status: "Backlog"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SpawnAgent(ctx, "t-2", 80, 24, AgentSpawnOptions{WorkingDir: workDir}); err != nil {
		t.Fatalf("SpawnAgent(omitted model) error = %v", err)
	}
	launchedDefault := strings.Join(tm.sentLinesFor("legato-t-2"), "\n")
	if !strings.Contains(launchedDefault, "default-prov/small") {
		t.Fatalf("omitted model did not preserve profile tier: %q", launchedDefault)
	}

	// 5. Global Chimera config was never modified.
	cfgStatAfter, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !cfgStatAfter.ModTime().Equal(cfgStatBefore.ModTime()) || cfgStatAfter.Size() != cfgStatBefore.Size() {
		t.Fatalf("global chimera config was modified during spawn")
	}
}
