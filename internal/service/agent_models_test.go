package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	if !caps["claude-code"].SupportsSelection || len(caps["claude-code"].Models) < 4 {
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

// TestPiSpawnResolvesLaunchModelThroughSharedInterface pins LEG-1135 at the
// spawn level: the picker, alias resolution and pre-prompt rejection all go
// through the Pi adapter's ModelCapabilities / ResolveLaunchModel, and a
// rejected choice starts no session (so no first prompt can reach Pi's
// default model).
func TestPiSpawnResolvesLaunchModelThroughSharedInterface(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := storetest.Open(t, filepath.Join(t.TempDir(), "pi-models.db"))
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "models.json"), []byte(`{
  "providers": {
    "citron": {"apiKey": "citron", "models": [
      {"id": "Muse Glimmer 1.5 30B INT4 (Q4_K)", "name": "muse-glimmer-1.5"},
      {"id": "ternary-bonsai"}
    ]},
    "ollama": {"models": [{"id": "qwen2.5-coder:7b"}]}
  }
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	pi := hooks.NewPiAdapter("/usr/bin/legato", "pi")
	pi.SetModelsFileReader(os.ReadFile, func(key string) string {
		if key == "HOME" {
			return home
		}
		return ""
	})
	pi.SetLaunchArgs([]string{"--offline", "--model", "base/old-model"})
	pi.SetTiers(map[string][]string{"local": {"--model", "citron/ternary-bonsai"}})

	tm := newMockTmux()
	workDir := t.TempDir()
	svc := NewAgentService(st, tm, workDir, AgentServiceOptions{
		Adapter:  pi,
		Adapters: map[string]AIToolAdapter{"pi": pi},
		NewWorkDefaults: func(context.Context, string) (NewWorkDefaults, error) {
			return NewWorkDefaults{Agent: "pi"}, nil
		},
	})

	reader, ok := svc.(AdapterModelCapabilitiesReader)
	if !ok {
		t.Fatal("AgentService does not implement AdapterModelCapabilitiesReader")
	}
	caps := reader.AdapterModelCapabilities(ctx, workDir)["pi"]
	if !caps.SupportsSelection || !caps.ProviderQualified || !caps.AllowsCustom {
		t.Fatalf("pi caps = %+v, want selection, provider-qualified, custom", caps)
	}
	if !slices.ContainsFunc(caps.Models, func(m LaunchModelOption) bool {
		return m.ID == "citron/Muse Glimmer 1.5 30B INT4 (Q4_K)" && m.Label == "muse-glimmer-1.5"
	}) {
		t.Fatalf("pi caps models = %+v, want the Glimmer ID offered under its name alias", caps.Models)
	}

	mustTask := func(id string) {
		t.Helper()
		if err := st.CreateTask(ctx, store.Task{ID: id, Title: "Pi model test", Status: "Backlog"}); err != nil {
			t.Fatal(err)
		}
	}
	mustTask("pi-alias")
	mustTask("pi-tier")
	mustTask("pi-default")

	// An alias resolves to the canonical ID in the launch command, and the
	// base launch_args --model is stripped.
	if err := svc.SpawnAgent(ctx, "pi-alias", 80, 24, AgentSpawnOptions{AgentKind: "pi", Model: "citron/muse-glimmer-1.5", WorkingDir: workDir}); err != nil {
		t.Fatalf("alias spawn: %v", err)
	}
	launched := strings.Join(tm.sentLinesFor("legato-pi-alias"), "\n")
	if !strings.Contains(launched, "--model 'citron/Muse Glimmer 1.5 30B INT4 (Q4_K)'") {
		t.Fatalf("alias did not resolve to the canonical ID: %q", launched)
	}
	if strings.Contains(launched, "muse-glimmer-1.5") || strings.Contains(launched, "base/old-model") {
		t.Fatalf("alias or base model leaked into launch: %q", launched)
	}

	// Rejections start no session.
	for _, tc := range []struct {
		name string
		opt  AgentSpawnOptions
		want error
	}{
		{"unknown model", AgentSpawnOptions{AgentKind: "pi", Model: "citron/not-a-model", WorkingDir: workDir}, ErrInvalidModel},
		{"unknown provider", AgentSpawnOptions{AgentKind: "pi", Model: "ghost/model", WorkingDir: workDir}, ErrInvalidModel},
		{"bare name", AgentSpawnOptions{AgentKind: "pi", Model: "ternary-bonsai", WorkingDir: workDir}, ErrInvalidModel},
		{"model and tier", AgentSpawnOptions{AgentKind: "pi", Model: "citron/ternary-bonsai", Tier: "local", WorkingDir: workDir}, ErrModelConflict},
		{"model and launch_args", AgentSpawnOptions{AgentKind: "pi", Model: "citron/ternary-bonsai", LaunchArgs: []string{"--model", "x"}, WorkingDir: workDir}, ErrModelConflict},
		{"model on resume", AgentSpawnOptions{AgentKind: "pi", Model: "citron/ternary-bonsai", SessionPolicy: "resume", ResumeSessionID: "s-1", WorkingDir: workDir}, ErrModelConflict},
	} {
		if err := svc.SpawnAgent(ctx, "pi-alias", 80, 24, tc.opt); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	tm.mu.Lock()
	n := len(tm.sessions)
	tm.mu.Unlock()
	if n != 1 {
		t.Fatalf("sessions = %d, want only the alias spawn", n)
	}

	// A tier without an explicit model keeps its own --model.
	if err := svc.SpawnAgent(ctx, "pi-tier", 80, 24, AgentSpawnOptions{AgentKind: "pi", Tier: "local", WorkingDir: workDir}); err != nil {
		t.Fatalf("tier spawn: %v", err)
	}
	if launched := strings.Join(tm.sentLinesFor("legato-pi-tier"), "\n"); !strings.Contains(launched, "--model citron/ternary-bonsai") {
		t.Fatalf("tier model missing: %q", launched)
	}

	// No model and no tier preserves the base launch_args, model included.
	if err := svc.SpawnAgent(ctx, "pi-default", 80, 24, AgentSpawnOptions{AgentKind: "pi", WorkingDir: workDir}); err != nil {
		t.Fatalf("default spawn: %v", err)
	}
	if launched := strings.Join(tm.sentLinesFor("legato-pi-default"), "\n"); !strings.Contains(launched, "base/old-model") {
		t.Fatalf("base launch_args model dropped without an explicit model: %q", launched)
	}
}

func TestStaleWhileRevalidateModelCacheAndLiveObservation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := storetest.Open(t, filepath.Join(t.TempDir(), "swr.db"))
	if err != nil {
		t.Fatal(err)
	}

	var probes atomic.Int32
	var offered atomic.Pointer[[]LaunchModelOption]
	v1 := []LaunchModelOption{{ID: "gemini-4-neon-high", Label: "Gemini Neon (High)", Provider: "google", Source: "cli"}}
	v2 := []LaunchModelOption{
		{ID: "gemini-4-neon-high", Label: "Gemini Neon (High)", Provider: "google", Source: "cli"},
		{ID: "gemini-4-carbon-high", Label: "Gemini Carbon (High)", Provider: "google", Source: "cli"},
	}
	offered.Store(&v1)

	agy := hooks.NewAntigravityAdapter("/usr/bin/legato", "agy")
	agy.SetModelLister(func(context.Context) ([]LaunchModelOption, error) {
		probes.Add(1)
		return append([]LaunchModelOption(nil), (*offered.Load())...), nil
	})
	claude := hooks.NewClaudeCodeAdapter("/usr/bin/legato")
	claude.SetConfigReader(func(string) ([]byte, error) { return nil, os.ErrNotExist }, func(string) string { return "" })

	clock := time.Date(2026, 12, 31, 5, 0, 0, 0, time.UTC)
	svc := NewAgentService(st, newMockTmux(), t.TempDir(), AgentServiceOptions{
		Adapter: claude,
		Adapters: map[string]AIToolAdapter{
			"antigravity": agy,
			"claude-code": claude,
		},
	}).(*agentService)
	svc.modelCacheNow = func() time.Time { return clock }
	svc.modelCacheTTL = 5 * time.Minute

	// 1. Cold read probes live once and caches v1.
	caps := svc.AdapterModelCapabilities(ctx, "")
	if probes.Load() != 1 || len(caps["antigravity"].Models) != 1 || caps["antigravity"].Stale {
		t.Fatalf("cold read: probes=%d caps=%+v", probes.Load(), caps["antigravity"])
	}

	// 2. Fresh cache hit (2m later) serves v1 without probing again.
	clock = clock.Add(2 * time.Minute)
	offered.Store(&v2)
	caps = svc.AdapterModelCapabilities(ctx, "")
	if probes.Load() != 1 || len(caps["antigravity"].Models) != 1 || caps["antigravity"].Stale {
		t.Fatalf("fresh hit: probes=%d caps=%+v", probes.Load(), caps["antigravity"])
	}

	// 3. Stale read (6m later) returns v1 immediately with Stale=true, Refreshing=true,
	//    and updates the cache to v2 in the background.
	clock = clock.Add(4 * time.Minute)
	caps = svc.AdapterModelCapabilities(ctx, "")
	if len(caps["antigravity"].Models) != 1 || !caps["antigravity"].Stale || !caps["antigravity"].Refreshing {
		t.Fatalf("stale read: caps=%+v", caps["antigravity"])
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if probes.Load() >= 2 {
			row, err := st.GetAdapterModelCache(ctx, "antigravity", "")
			if err == nil && len(row.Models) == 2 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	caps = svc.AdapterModelCapabilities(ctx, "")
	if len(caps["antigravity"].Models) != 2 || caps["antigravity"].Stale {
		t.Fatalf("post-revalidate read: caps=%+v", caps["antigravity"])
	}

	// 4. Passive observation from a live Claude session populates the Claude launch picker.
	svc.RecordObservedAdapterModels(ctx, "claude-code", []ObservedModelRef{
		{Ref: "anthropic/claude-opus-4-7", IsDefault: true},
		{Ref: "anthropic/claude-sonnet-4-6"},
	})
	caps = svc.AdapterModelCapabilities(ctx, "")
	var claudeIDs []string
	for _, m := range caps["claude-code"].Models {
		claudeIDs = append(claudeIDs, m.ID)
	}
	for _, want := range []string{"claude-opus-4-7", "claude-sonnet-4-6", "sonnet", "opus", "haiku"} {
		if !slices.Contains(claudeIDs, want) {
			t.Fatalf("claude launch picker models = %v, missing %q", claudeIDs, want)
		}
	}
}

func TestQuaverSpawnUsesPiModelValidation(t *testing.T) {
	t.Parallel()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "quaver.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	createTask(t, s, "local")
	tm := newMockTmux()
	pi := hooks.NewPiAdapter("legato", "pi")
	root := t.TempDir()
	common, err := hooks.InstallPiMod(root)
	if err != nil {
		t.Fatal(err)
	}
	ext, err := hooks.InstallQuaverMod(root)
	if err != nil {
		t.Fatal(err)
	}
	pi.SetModDir(common)
	pi.SetModelsFileReader(func(string) ([]byte, error) {
		return []byte(`{"providers":{"local":{"models":[{"id":"coder","name":"small"}]}}}`), nil
	}, func(string) string { return "/fixture" })
	q := pi.Quaver(ext)
	svc := NewAgentService(s, tm, t.TempDir(), AgentServiceOptions{Adapter: pi, Adapters: map[string]AIToolAdapter{"pi": pi, "quaver": q}})
	if !slices.Contains(svc.RegisteredAdapters(), "quaver") || !CanCompact("quaver") {
		t.Fatal("Quaver not selectable or compactable")
	}
	opt := AgentSpawnOptions{AgentKind: "quaver", Model: "local/missing"}
	if err := svc.SpawnAgent(t.Context(), "local", 80, 24, opt); !errors.Is(err, ErrInvalidModel) {
		t.Fatal(err)
	}
	opt.Model = "local/small"
	if err := svc.SpawnAgent(t.Context(), "local", 80, 24, opt); err != nil {
		t.Fatal(err)
	}
	launch := strings.Join(tm.sentLinesFor("legato-local"), " ")
	if !strings.Contains(launch, "-e "+filepath.Join(ext, "index.ts")) || !strings.Contains(launch, "--model local/coder") {
		t.Fatal(launch)
	}
}
