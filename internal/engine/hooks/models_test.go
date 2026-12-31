package hooks

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestClaudeCodeModelCapabilitiesAndValidation(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{"model":"claude-opus-4-7"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	a := NewClaudeCodeAdapter("legato")
	a.SetConfigReader(os.ReadFile, func(key string) string {
		if key == "HOME" {
			return home
		}
		return ""
	})
	a.SetModels([]string{"claude-sonnet-4-6", "claude-opus-4-7", "claude-sonnet-4-6"})
	a.SetTiers(map[string][]string{"fast": {"--model", "claude-haiku-4-5"}})
	a.SetLaunchArgs([]string{"--dangerously-skip-permissions", "--model", "old-default", "--verbose"})

	caps := a.ModelCapabilities(context.Background(), "")
	if !caps.SupportsSelection || caps.SupportsEnumeration || !caps.AllowsCustom {
		t.Fatalf("caps = %+v", caps)
	}
	if caps.DefaultModel != "claude-opus-4-7" {
		t.Fatalf("DefaultModel = %q, want claude-opus-4-7", caps.DefaultModel)
	}
	var gotIDs []string
	for _, m := range caps.Models {
		gotIDs = append(gotIDs, m.ID)
	}
	for _, want := range []string{"claude-opus-4-7", "claude-sonnet-4-6", "claude-haiku-4-5", "sonnet", "opus", "haiku"} {
		if !slices.Contains(gotIDs, want) {
			t.Fatalf("models = %v, missing %q", gotIDs, want)
		}
	}

	res, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: " anthropic/claude-sonnet-4-6 "})
	if err != nil {
		t.Fatalf("ResolveLaunchModel(anthropic/...) error = %v", err)
	}
	if res.CanonicalModel != "claude-sonnet-4-6" || res.Provider != "" {
		t.Fatalf("res = %+v", res)
	}

	if res, err = a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "sonnet"}); err != nil || res.CanonicalModel != "sonnet" {
		t.Fatalf("alias resolution = %+v, %v", res, err)
	}

	for _, bad := range []string{"", "   ", "openai/gpt-5", "anthropic/", "claude\n--danger"} {
		if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: bad}); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("ResolveLaunchModel(%q) err = %v, want ErrInvalidModel", bad, err)
		}
	}

	cmd := a.LaunchCommand(map[string]string{}, "", "claude-opus-4-7", "")
	if strings.Contains(cmd, "old-default") {
		t.Errorf("LaunchCommand kept stale base --model: %q", cmd)
	}
	if !strings.Contains(cmd, "--dangerously-skip-permissions") || !strings.Contains(cmd, "--verbose") || !strings.Contains(cmd, "--model claude-opus-4-7") {
		t.Errorf("LaunchCommand = %q", cmd)
	}
}

func TestChimeraModelCapabilitiesValidationAndArgvWithSpaces(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	chimeraDir := filepath.Join(home, ".chimera")
	if err := os.MkdirAll(chimeraDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgJSON := `{
		"defaultModel": "default-prov/fast-model",
		"providers": {
			"default-prov": {"apiKey": "env:UNSET_OTHER_KEY"},
			"local-prov": {"apiKey": "local-token"}
		},
		"models": {
			"default-prov/fast-model": {"displayName": "Fast"},
			"local-prov/My Model With Spaces": {"displayName": "Local Spaced"},
			"local-prov/O'Brien Model": {}
		}
	}`
	if err := os.WriteFile(filepath.Join(chimeraDir, "config.json"), []byte(cfgJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	a := NewChimeraAdapter("legato")
	a.SetConfigReader(os.ReadFile, func(key string) string {
		if key == "HOME" {
			return home
		}
		return ""
	})
	a.SetLaunchArgs([]string{"--model", "default-prov/fast-model", "--sandbox"})

	caps := a.ModelCapabilities(context.Background(), "")
	if !caps.SupportsSelection || !caps.SupportsEnumeration || !caps.AllowsCustom || !caps.ProviderQualified {
		t.Fatalf("caps = %+v", caps)
	}
	if caps.DefaultModel != "default-prov/fast-model" {
		t.Fatalf("DefaultModel = %q", caps.DefaultModel)
	}
	if len(caps.Models) != 3 || caps.Models[0].ID != "default-prov/fast-model" || !caps.Models[0].IsDefault {
		t.Fatalf("models = %+v", caps.Models)
	}
	if !slices.Contains(caps.Providers, "local-prov") || !slices.Contains(caps.Providers, "default-prov") {
		t.Fatalf("providers = %v", caps.Providers)
	}

	// Selecting local-prov works even though default-prov's env key is unset.
	for _, want := range []string{"local-prov/My Model With Spaces", "local-prov/O'Brien Model", "local-prov/dynamic-model"} {
		res, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "  " + want + "  "})
		if err != nil {
			t.Fatalf("ResolveLaunchModel(%q) error = %v", want, err)
		}
		if res.CanonicalModel != want {
			t.Fatalf("CanonicalModel = %q, want %q", res.CanonicalModel, want)
		}
	}

	// Selecting default-prov fails because UNSET_OTHER_KEY is not set.
	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "default-prov/fast-model"}); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("ResolveLaunchModel(missing env key) err = %v, want ErrInvalidModel", err)
	}

	// Invalid refs fail with actionable ErrInvalidModel.
	for _, bad := range []string{"", "no-provider", "local-prov/", "/no-provider", "ghost/model", "local-prov/bad\nmodel"} {
		if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: bad}); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("ResolveLaunchModel(%q) err = %v, want ErrInvalidModel", bad, err)
		}
	}

	// Prove real POSIX sh execution preserves spaces & single quotes inside
	// LaunchCommandWithSandbox + LEGATO_CHIMERA_SECRET_FILE + self-kickoff --prompt.
	binDir := t.TempDir()
	fakeChimera := filepath.Join(binDir, "chimera")
	script := "#!/bin/sh\nfor arg in \"$@\"; do printf '%s\\0' \"$arg\"; done\n"
	if err := os.WriteFile(fakeChimera, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeSandbox := filepath.Join(binDir, "fake-sandbox")
	if err := os.WriteFile(fakeSandbox, []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	roleFile := filepath.Join(t.TempDir(), "role.md")
	if err := os.WriteFile(roleFile, []byte("First turn prompt"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, chosenModel := range []string{"local-prov/My Model With Spaces", "local-prov/O'Brien Model"} {
		secretFile := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(secretFile, []byte("s3cr3t"), 0o600); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{
			"LEGATO_ROLE_PROMPT_FILE":    roleFile,
			"LEGATO_CHIMERA_SECRET_FILE": secretFile,
			"LEGATO_SANDBOXED":           "1",
		}
		cmdLine := a.LaunchCommandWithSandbox(env, "", chosenModel, "", fakeSandbox)
		cmd := exec.Command("sh", "-c", cmdLine)
		cmd.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"), "LEGATO_ROLE_PROMPT_FILE="+roleFile)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("executing %q failed: %v\n%s", cmdLine, err, out)
		}
		argv := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
		modelIdx := slices.Index(argv, "--model")
		if modelIdx < 0 || modelIdx+1 >= len(argv) {
			t.Fatalf("argv missing --model: %q", argv)
		}
		if argv[modelIdx+1] != chosenModel {
			t.Fatalf("--model argv = %q, want %q (all argv: %q)", argv[modelIdx+1], chosenModel, argv)
		}
		if slices.Contains(argv, "default-prov/fast-model") {
			t.Fatalf("base launch_args --model leaked into argv: %q", argv)
		}
		if !slices.Contains(argv, "--prompt") || !slices.Contains(argv, "First turn prompt") {
			t.Fatalf("self-kickoff --prompt missing from argv: %q", argv)
		}
	}
}

func TestCodexModelCapabilitiesWorkspaceTrustAndProviderRouting(t *testing.T) {
	t.Parallel()
	codexHome := t.TempDir()
	workDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workDir, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	projectCfg := `
model_provider = "project_only"
model = "qwen-local"

[model_providers.project_only]
name = "Project Local"
base_url = "http://127.0.0.1:9999/v1"
`
	if err := os.WriteFile(filepath.Join(workDir, ".codex", "config.toml"), []byte(projectCfg), 0o644); err != nil {
		t.Fatal(err)
	}

	globalUntrusted := `
model = "gpt-5.4"

[model_providers.global_custom]
name = "Global Custom"
base_url = "http://127.0.0.1:8888/v1"
`
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(globalUntrusted), 0o644); err != nil {
		t.Fatal(err)
	}

	a := NewCodexAdapter("/usr/bin/legato")
	a.SetConfigReader(os.ReadFile, func(key string) string {
		if key == "CODEX_HOME" {
			return codexHome
		}
		return ""
	})
	a.SetModelLister(func(ctx context.Context, dir string, env map[string]string) ([]LaunchModelOption, error) {
		return []LaunchModelOption{
			{ID: "gpt-5.4", Label: "GPT-5.4", Provider: "openai", IsDefault: true, Source: "app_server"},
			{ID: "gpt-5.4-mini", Label: "GPT-5.4 Mini", Provider: "openai", Source: "app_server"},
		}, nil
	})
	a.SetLaunchArgs([]string{"--model", "stale-model", "--search"})

	// Untrusted workspace: project_only is reported as untrusted and refused.
	caps := a.ModelCapabilities(context.Background(), workDir)
	if !caps.SupportsSelection || !caps.SupportsEnumeration {
		t.Fatalf("caps = %+v", caps)
	}
	if !slices.Contains(caps.UntrustedProviders, "project_only") {
		t.Fatalf("UntrustedProviders = %v, want project_only", caps.UntrustedProviders)
	}
	if !strings.Contains(caps.Note, "project_only") || !strings.Contains(caps.Note, "trust") {
		t.Fatalf("Note = %q, want workspace trust explanation", caps.Note)
	}

	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "project_only/qwen-local", WorkingDir: workDir}); !errors.Is(err, ErrInvalidModel) || !strings.Contains(err.Error(), "trust") {
		t.Fatalf("ResolveLaunchModel(untrusted project provider) err = %v, want trust ErrInvalidModel", err)
	}
	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "qwen-local", WorkingDir: workDir}); !errors.Is(err, ErrInvalidModel) || !strings.Contains(err.Error(), "trust") {
		t.Fatalf("ResolveLaunchModel(untrusted project default model) err = %v, want trust ErrInvalidModel", err)
	}

	// Global custom provider and openai-prefixed models succeed.
	res, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "openai/gpt-5.4-mini", WorkingDir: workDir})
	if err != nil || res.CanonicalModel != "gpt-5.4-mini" || res.Provider != "" {
		t.Fatalf("openai prefix res = %+v, err = %v", res, err)
	}
	res, err = a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "global_custom/my-model", WorkingDir: workDir})
	if err != nil || res.CanonicalModel != "my-model" || res.Provider != "global_custom" {
		t.Fatalf("global_custom res = %+v, err = %v", res, err)
	}
	// Unknown model when enumeration succeeded is rejected.
	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "not-a-model", WorkingDir: workDir}); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("ResolveLaunchModel(not-a-model) err = %v, want ErrInvalidModel", err)
	}

	// Now trust the workspace in global config.toml.
	realWorkDir, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		realWorkDir = workDir
	}
	globalTrusted := globalUntrusted + "\n[projects." + tomlString(realWorkDir) + "]\ntrust_level = \"trusted\"\n"
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(globalTrusted), 0o644); err != nil {
		t.Fatal(err)
	}

	caps = a.ModelCapabilities(context.Background(), workDir)
	if len(caps.UntrustedProviders) != 0 || !slices.Contains(caps.Providers, "project_only") {
		t.Fatalf("trusted caps: Providers=%v Untrusted=%v", caps.Providers, caps.UntrustedProviders)
	}
	res, err = a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "project_only/qwen-local", WorkingDir: workDir})
	if err != nil || res.CanonicalModel != "qwen-local" || res.Provider != "project_only" {
		t.Fatalf("trusted project_only res = %+v, err = %v", res, err)
	}

	// LaunchCommand emits -c model_provider, -c model, and --model, stripping base --model.
	a.SetNativeBridge(true)
	cmd := a.LaunchCommand(map[string]string{"LEGATO_MODEL_PROVIDER": res.Provider}, "", res.CanonicalModel, "")
	if strings.Contains(cmd, "stale-model") {
		t.Errorf("LaunchCommand kept base --model: %q", cmd)
	}
	for _, want := range []string{`model_provider="project_only"`, `model="qwen-local"`, "--model qwen-local", "--search"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("LaunchCommand = %q, missing %q", cmd, want)
		}
	}
}

func TestAntigravityModelCapabilitiesAndValidation(t *testing.T) {
	t.Parallel()
	binDir := t.TempDir()
	fakeAgy := filepath.Join(binDir, "agy")
	script := "#!/bin/sh\nif [ \"$1\" = \"models\" ]; then\n  printf '\\rLoading models...\\r'\n  printf 'gemini-4-neon-high\\tGemini Neon (High)\\n'\n  printf 'gemini-4-carbon-low\\tGemini Carbon (Low)\\n'\n  exit 0\nfi\nexit 1\n"
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	a := NewAntigravityAdapter("/usr/bin/legato", fakeAgy)
	caps := a.ModelCapabilities(context.Background(), "")
	if !caps.SupportsSelection || !caps.SupportsEnumeration || caps.AllowsCustom {
		t.Fatalf("caps = %+v", caps)
	}
	if len(caps.Models) != 2 || caps.Models[0].ID != "gemini-4-neon-high" || caps.Models[0].Label != "Gemini Neon (High)" {
		t.Fatalf("models = %+v", caps.Models)
	}

	res, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "google/gemini-4-neon-high"})
	if err != nil || res.CanonicalModel != "gemini-4-neon-high" {
		t.Fatalf("google prefix res = %+v, err = %v", res, err)
	}
	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "openai/gpt-5"}); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("wrong provider err = %v, want ErrInvalidModel", err)
	}
	if _, err := a.ResolveLaunchModel(context.Background(), LaunchModelRequest{Model: "nonexistent"}); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("unknown model err = %v, want ErrInvalidModel", err)
	}

	// Failing CLI degrades gracefully to AllowsCustom=true with an explanatory note.
	broken := NewAntigravityAdapter("/usr/bin/legato", filepath.Join(binDir, "missing-agy"))
	brokenCaps := broken.ModelCapabilities(context.Background(), "")
	if !brokenCaps.SupportsSelection || brokenCaps.SupportsEnumeration || !brokenCaps.AllowsCustom || brokenCaps.Note == "" {
		t.Fatalf("broken caps = %+v", brokenCaps)
	}
}
