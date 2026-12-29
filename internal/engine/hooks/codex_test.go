package hooks_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/hooks"
)

// codexEvents lists the (event-name, script-name, expected --activity) tuples
// for every hook the adapter installs. Kept here so tests verify the behavior
// the adapter exposes, not the constants it uses internally.
var codexEvents = []struct {
	event    string
	script   string
	activity string // "" means clear
}{
	{"UserPromptSubmit", "legato-prompt-submit.sh", "working"},
	{"PostToolUse", "legato-post-tool-use.sh", "working"},
	{"PermissionRequest", "legato-permission-request.sh", "waiting"},
	{"Stop", "legato-stop.sh", ""},
}

func envWithoutLegatoSession() []string {
	var env []string
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "LEGATO_TASK_ID=") && !strings.HasPrefix(entry, "LEGATO_EXECUTION_ID=") {
			env = append(env, entry)
		}
	}
	return env
}

func TestCodexAdapter_Name(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	if adapter.Name() != "codex" {
		t.Errorf("Name() = %q, want %q", adapter.Name(), "codex")
	}
}

func TestCodexAdapter_EnvVars(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	vars := adapter.EnvVars("TASK-123", "/tmp/sock")
	if vars["LEGATO_TASK_ID"] != "TASK-123" {
		t.Errorf("LEGATO_TASK_ID = %q, want TASK-123", vars["LEGATO_TASK_ID"])
	}
	if _, ok := vars["LEGATO_SOCKET"]; ok {
		t.Error("LEGATO_SOCKET should not be set (CLI uses broadcast)")
	}
}

func TestCodexAdapter_InstallHooks_CreatesDirectoryAndFiles(t *testing.T) {
	projectDir := t.TempDir()
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	if err := adapter.InstallHooks(projectDir); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}

	hooksDir := filepath.Join(projectDir, ".codex", "hooks")
	for _, s := range codexEvents {
		path := filepath.Join(hooksDir, s.script)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("expected %s to exist", path)
		}
	}
}

func TestCodexAdapter_InstallHooks_PostToolUseConsumesStdin(t *testing.T) {
	projectDir := t.TempDir()
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	if err := adapter.InstallHooks(projectDir); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}

	payload := bytes.NewReader(bytes.Repeat([]byte("x"), 1<<20))
	script := filepath.Join(projectDir, ".codex", "hooks", "legato-post-tool-use.sh")
	cmd := exec.Command(script)
	cmd.Env = envWithoutLegatoSession()
	cmd.Stdin = payload
	if err := cmd.Run(); err != nil {
		t.Fatalf("running PostToolUse hook: %v", err)
	}
	if payload.Len() != 0 {
		t.Fatalf("PostToolUse hook left %d of %d stdin bytes unread", payload.Len(), 1<<20)
	}
}

func TestCodexAdapter_InstallHooks_PostToolUseRequiresExecutionAfterConsumingStdin(t *testing.T) {
	projectDir := t.TempDir()
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	if err := adapter.InstallHooks(projectDir); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}

	payload := bytes.NewReader(bytes.Repeat([]byte("x"), 1<<20))
	script := filepath.Join(projectDir, ".codex", "hooks", "legato-post-tool-use.sh")
	cmd := exec.Command(script)
	cmd.Env = append(envWithoutLegatoSession(), "LEGATO_TASK_ID=task-123")
	cmd.Stdin = payload
	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("PostToolUse hook error = %v, want exit status 1", err)
	}
	if payload.Len() != 0 {
		t.Fatalf("PostToolUse hook left %d of %d stdin bytes unread", payload.Len(), 1<<20)
	}
}

func TestCodexAdapter_InstallHooks_PostToolUseReportsWorking(t *testing.T) {
	projectDir := t.TempDir()
	capturePath := filepath.Join(projectDir, "args")
	legatoBin := filepath.Join(projectDir, "legato")
	fakeLegato := "#!/bin/sh\nprintf '%s\\n' \"$@\" >\"$CAPTURE_PATH\"\n"
	if err := os.WriteFile(legatoBin, []byte(fakeLegato), 0o755); err != nil {
		t.Fatal(err)
	}

	adapter := hooks.NewCodexAdapter(legatoBin)
	if err := adapter.InstallHooks(projectDir); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}

	script := filepath.Join(projectDir, ".codex", "hooks", "legato-post-tool-use.sh")
	cmd := exec.Command(script)
	cmd.Dir = projectDir
	cmd.Env = append(envWithoutLegatoSession(),
		"LEGATO_TASK_ID=task-123",
		"LEGATO_EXECUTION_ID=execution-456",
		"CAPTURE_PATH="+capturePath,
	)
	cmd.Stdin = strings.NewReader(`{"tool":"shell"}`)
	if err := cmd.Run(); err != nil {
		t.Fatalf("running PostToolUse hook: %v", err)
	}

	args, err := os.ReadFile(capturePath)
	if err != nil {
		t.Fatalf("reading captured arguments: %v", err)
	}
	want := "agent\nstate\ntask-123\n--execution-id\nexecution-456\n--activity\nworking\n--working-dir\n" + projectDir + "\n"
	if string(args) != want {
		t.Errorf("legato arguments = %q, want %q", args, want)
	}
}

func TestCodexAdapter_InstallHooks_CreatesHooksJSON(t *testing.T) {
	projectDir := t.TempDir()
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	if err := adapter.InstallHooks(projectDir); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}

	settingsPath := filepath.Join(projectDir, ".codex", "hooks.json")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("reading hooks.json: %v", err)
	}

	var cfg struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher,omitempty"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks,omitempty"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parsing hooks.json: %v", err)
	}

	for _, s := range codexEvents {
		groups, ok := cfg.Hooks[s.event]
		if !ok {
			t.Errorf("expected event %q in hooks.json", s.event)
			continue
		}
		found := false
		for _, g := range groups {
			for _, h := range g.Hooks {
				if strings.Contains(h.Command, s.script) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			t.Errorf("expected %q script for event %q", s.script, s.event)
		}
	}
}

func TestCodexAdapter_InstallHooks_MergesWithExisting(t *testing.T) {
	projectDir := t.TempDir()
	codexDir := filepath.Join(projectDir, ".codex")
	os.MkdirAll(codexDir, 0o755)

	existing := `{
  "hooks": {
    "PreToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/python3 /home/user/.codex/hooks/pre_tool_use.py"
          }
        ]
      }
    ]
  }
}`
	os.WriteFile(filepath.Join(codexDir, "hooks.json"), []byte(existing), 0o644)

	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	if err := adapter.InstallHooks(projectDir); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}

	data, _ := os.ReadFile(filepath.Join(codexDir, "hooks.json"))
	var cfg struct {
		Hooks map[string]interface{} `json:"hooks"`
	}
	json.Unmarshal(data, &cfg)

	// PreToolUse should still exist.
	if _, ok := cfg.Hooks["PreToolUse"]; !ok {
		t.Error("PreToolUse hook should be preserved")
	}
	// Stop should now exist too.
	if _, ok := cfg.Hooks["Stop"]; !ok {
		t.Error("Stop hook should be added")
	}
}

func TestCodexAdapter_InstallHooks_ReinstallOverwritesWithoutDuplicating(t *testing.T) {
	projectDir := t.TempDir()
	codexDir := filepath.Join(projectDir, ".codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	userHooks := `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"user-hook.sh"}]}]}}`
	if err := os.WriteFile(filepath.Join(codexDir, "hooks.json"), []byte(userHooks), 0o644); err != nil {
		t.Fatal(err)
	}

	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	if err := adapter.InstallHooks(projectDir); err != nil {
		t.Fatalf("InstallHooks first: %v", err)
	}

	scriptPath := filepath.Join(projectDir, ".codex", "hooks", "legato-post-tool-use.sh")
	if err := os.WriteFile(scriptPath, []byte("stale managed script\n"), 0o755); err != nil {
		t.Fatalf("seeding stale script: %v", err)
	}
	if err := adapter.InstallHooks(projectDir); err != nil {
		t.Fatalf("InstallHooks second: %v", err)
	}

	script, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("reading reinstalled script: %v", err)
	}
	if strings.Contains(string(script), "stale managed script") || !strings.Contains(string(script), "cat >/dev/null") {
		t.Error("reinstall should replace stale managed script with the current generated script")
	}

	data, _ := os.ReadFile(filepath.Join(projectDir, ".codex", "hooks.json"))
	var cfg struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks,omitempty"`
		} `json:"hooks"`
	}
	json.Unmarshal(data, &cfg)

	if _, ok := cfg.Hooks["PreToolUse"]; !ok {
		t.Error("reinstall should preserve unrelated hook entries")
	}
	// Should have exactly one entry per event, not duplicated.
	for _, s := range codexEvents {
		groups := cfg.Hooks[s.event]
		count := 0
		for _, g := range groups {
			count += len(g.Hooks)
		}
		if count != 1 {
			t.Errorf("event %q should have 1 hook entry, got %d", s.event, count)
		}
	}
}

func TestCodexAdapter_InstallHooks_MalformedJSONRejected(t *testing.T) {
	projectDir := t.TempDir()
	codexDir := filepath.Join(projectDir, ".codex")
	os.MkdirAll(codexDir, 0o755)
	os.WriteFile(filepath.Join(codexDir, "hooks.json"), []byte("not-json"), 0o644)

	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	err := adapter.InstallHooks(projectDir)
	if err == nil {
		t.Fatal("expected error for malformed hooks.json")
	}
	if !strings.Contains(err.Error(), "parsing existing hooks.json") {
		t.Errorf("expected 'parsing existing hooks.json' error, got: %v", err)
	}
}

func TestCodexAdapter_UninstallHooks_RemovesScriptsAndJSON(t *testing.T) {
	projectDir := t.TempDir()
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	adapter.InstallHooks(projectDir)

	if err := adapter.UninstallHooks(projectDir); err != nil {
		t.Fatalf("UninstallHooks: %v", err)
	}

	hooksDir := filepath.Join(projectDir, ".codex", "hooks")
	for _, s := range codexEvents {
		path := filepath.Join(hooksDir, s.script)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed", path)
		}
	}

	settingsPath := filepath.Join(projectDir, ".codex", "hooks.json")
	if _, err := os.Stat(settingsPath); !os.IsNotExist(err) {
		t.Error("expected hooks.json to be removed when empty")
	}
}

func TestCodexAdapter_UninstallHooks_PreservesOtherHooks(t *testing.T) {
	projectDir := t.TempDir()
	codexDir := filepath.Join(projectDir, ".codex")
	os.MkdirAll(codexDir, 0o755)

	existing := `{
  "hooks": {
    "PreToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/bin/python3 /home/user/.codex/hooks/pre_tool_use.py"
          }
        ]
      }
    ]
  }
}`
	os.WriteFile(filepath.Join(codexDir, "hooks.json"), []byte(existing), 0o644)

	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	adapter.InstallHooks(projectDir)
	adapter.UninstallHooks(projectDir)

	data, _ := os.ReadFile(filepath.Join(codexDir, "hooks.json"))
	var cfg struct {
		Hooks map[string]interface{} `json:"hooks"`
	}
	json.Unmarshal(data, &cfg)

	if _, ok := cfg.Hooks["PreToolUse"]; !ok {
		t.Error("PreToolUse hook should be preserved after uninstall")
	}
	for _, s := range codexEvents {
		if _, ok := cfg.Hooks[s.event]; ok {
			t.Errorf("event %q should be removed after uninstall", s.event)
		}
	}
}

func TestCodexAdapter_UninstallHooks_CorruptJSONReturnsError(t *testing.T) {
	projectDir := t.TempDir()
	codexDir := filepath.Join(projectDir, ".codex")
	os.MkdirAll(codexDir, 0o755)
	os.WriteFile(filepath.Join(codexDir, "hooks.json"), []byte("not-json"), 0o644)

	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	err := adapter.UninstallHooks(projectDir)
	if err == nil {
		t.Fatal("expected error for corrupt hooks.json during uninstall")
	}
	if !strings.Contains(err.Error(), "parsing hooks.json") {
		t.Errorf("expected 'parsing hooks.json' error, got: %v", err)
	}
}

func TestCodexAdapter_UninstallHooks_NoOpWhenMissing(t *testing.T) {
	projectDir := t.TempDir()
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	if err := adapter.UninstallHooks(projectDir); err != nil {
		t.Fatalf("UninstallHooks should be no-op when .codex missing: %v", err)
	}
}

func TestCodexAdapter_LaunchCommand_NoArgs(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	got := adapter.LaunchCommand(nil, "", "", "")
	if got != "codex" {
		t.Errorf("LaunchCommand() = %q, want %q", got, "codex")
	}
}

func TestCodexAdapter_LaunchCommand_WithArgs(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	adapter.SetLaunchArgs([]string{"--model", "gpt-4o"})
	got := adapter.LaunchCommand(nil, "", "", "")
	want := "codex --model gpt-4o"
	if got != want {
		t.Errorf("LaunchCommand() = %q, want %q", got, want)
	}
}

func TestCodexAdapter_LaunchCommand_WithRolePromptFile(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	got := adapter.LaunchCommand(map[string]string{"LEGATO_ROLE_PROMPT_FILE": "/tmp/role.md"}, "", "", "")
	want := `codex -c developer_instructions="$(cat $LEGATO_ROLE_PROMPT_FILE)"`
	if got != want {
		t.Errorf("LaunchCommand() = %q, want %q", got, want)
	}
}

func TestCodexAdapter_LaunchCommand_WithRolePromptFileAndArgs(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	adapter.SetLaunchArgs([]string{"--model", "gpt-4o"})
	got := adapter.LaunchCommand(map[string]string{"LEGATO_ROLE_PROMPT_FILE": "/tmp/role.md"}, "", "", "")
	want := `codex -c developer_instructions="$(cat $LEGATO_ROLE_PROMPT_FILE)" --model gpt-4o`
	if got != want {
		t.Errorf("LaunchCommand() = %q, want %q", got, want)
	}
}

func TestCodexAdapter_LaunchCommand_WithTier(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	adapter.SetLaunchArgs([]string{"--model", "gpt-4o"})
	adapter.SetTiers(map[string][]string{
		"large": {"--model", "o3-mini"},
	})
	got := adapter.LaunchCommand(nil, "", "", "large")
	want := "codex --model gpt-4o --model o3-mini"
	if got != want {
		t.Errorf("LaunchCommand() = %q, want %q", got, want)
	}
}

func TestCodexAdapter_LaunchCommand_WithRolePromptFileAndTier(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	adapter.SetLaunchArgs([]string{"--model", "gpt-4o"})
	adapter.SetTiers(map[string][]string{
		"large": {"--model", "o3-mini"},
	})
	got := adapter.LaunchCommand(map[string]string{"LEGATO_ROLE_PROMPT_FILE": "/tmp/role.md"}, "", "", "large")
	want := `codex -c developer_instructions="$(cat $LEGATO_ROLE_PROMPT_FILE)" --model gpt-4o --model o3-mini`
	if got != want {
		t.Errorf("LaunchCommand() = %q, want %q", got, want)
	}
}

func TestCodexAdapter_LaunchCommand_UnknownTier(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	got := adapter.LaunchCommand(nil, "", "", "ghost")
	if got != "codex" {
		t.Errorf("LaunchCommand() with unknown tier = %q, want %q", got, "codex")
	}
}

func TestCodexAdapter_RoleSystemPrompt_Override(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	adapter.SetRoleOverrides(hooks.RolePromptOverrides{"conductor": "custom prompt"})
	got := adapter.RoleSystemPrompt("conductor")
	if got != "custom prompt" {
		t.Errorf("RoleSystemPrompt() = %q, want %q", got, "custom prompt")
	}
}

func TestCodexAdapter_RoleSystemPrompt_BuiltinConductor(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	got := adapter.RoleSystemPrompt("conductor")
	if got == "" {
		t.Error("RoleSystemPrompt('conductor') should return non-empty builtin prompt")
	}
}

func TestCodexAdapter_RoleSystemPrompt_BuiltinWorker(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	got := adapter.RoleSystemPrompt("backend")
	if got == "" {
		t.Error("RoleSystemPrompt('backend') should return non-empty worker prompt")
	}
}

func TestCodexAdapter_InterruptKeys(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	keys := adapter.InterruptKeys()
	if len(keys) != 1 || keys[0] != "Escape" {
		t.Errorf("InterruptKeys() = %v, want [Escape]", keys)
	}
}

func TestCodexAdapter_VoiceTrailingEnters(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	va, ok := any(adapter).(interface{ VoiceTrailingEnters() int })
	if !ok {
		t.Fatal("CodexAdapter should implement VoiceTrailingEnters")
	}
	if got := va.VoiceTrailingEnters(); got != 2 {
		t.Errorf("VoiceTrailingEnters() = %d, want 2 (codex needs double Enter)", got)
	}
}

func TestClaudeCodeAdapter_NoVoiceTrailingEnters(t *testing.T) {
	adapter := hooks.NewClaudeCodeAdapter("/usr/bin/legato")
	// Claude Code should NOT implement VoiceDeliveryAdapter — it uses the
	// default of 1 Enter, so no override is needed.
	if _, ok := any(adapter).(interface{ VoiceTrailingEnters() int }); ok {
		t.Error("ClaudeCodeAdapter should not implement VoiceTrailingEnters (uses default 1)")
	}
}

func TestCodexAdapter_InstallHooks_ScriptActivities(t *testing.T) {
	projectDir := t.TempDir()
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	adapter.InstallHooks(projectDir)

	for _, ev := range codexEvents {
		path := filepath.Join(projectDir, ".codex", "hooks", ev.script)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", ev.script, err)
		}
		content := string(data)
		if !strings.Contains(content, "LEGATO_TASK_ID") {
			t.Errorf("%s should gate on LEGATO_TASK_ID", ev.script)
		}
		want := fmt.Sprintf(`--activity "%s"`, ev.activity)
		if ev.activity == "" {
			want = `--activity ""`
		}
		if !strings.Contains(content, want) {
			t.Errorf("%s should contain %q", ev.script, want)
		}
	}
}

func TestCodexAdapter_LaunchesThroughLegatoWhenTheNativeBridgeIsOn(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/opt/my tools/legato")
	adapter.SetLaunchArgs([]string{"--search"})
	adapter.SetTiers(map[string][]string{"large": {"--model", "gpt-6-sol"}})
	adapter.SetNativeBridge(true)

	got := adapter.LaunchCommand(map[string]string{"LEGATO_ROLE_PROMPT_FILE": "/tmp/role.md"}, "", "", "large")

	// The same Codex arguments as before, handed to the launcher that brings
	// up the session's bridge and then becomes Codex.
	want := `'/opt/my tools/legato' agent codex -- -c developer_instructions="$(cat $LEGATO_ROLE_PROMPT_FILE)" --search --model gpt-6-sol`
	if got != want {
		t.Fatalf("LaunchCommand() =\n  %s\nwant\n  %s", got, want)
	}
	// Messages sent at launch wait for the bridge instead of being typed.
	if !adapter.BindsNativeEndpoint() {
		t.Fatal("a bridged Codex session should bind a native endpoint")
	}
}

func TestCodexAdapter_StartsCodexDirectlyWithoutTheNativeBridge(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/opt/legato")

	if got := adapter.LaunchCommand(nil, "", "", ""); got != "codex" {
		t.Fatalf("LaunchCommand() = %q, want codex", got)
	}
	if adapter.BindsNativeEndpoint() {
		t.Fatal("a Codex session without the bridge binds nothing")
	}
}

// Inside Seatbelt, Codex's own Seatbelt cannot start, so every command it
// ran would fail: Legato's sandbox holds it instead. The person's own args
// come after, so theirs win.
func TestCodexAdapter_LaunchCommand_TurnsItsSandboxOffInsideSeatbelt(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")
	adapter.SetLaunchArgs([]string{"--model", "gpt-4o"})
	got := adapter.LaunchCommand(map[string]string{"LEGATO_SANDBOXED": "1", "LEGATO_SANDBOX_BACKEND": "seatbelt"}, "", "", "")
	want := `codex -c 'sandbox_mode="danger-full-access"' --model gpt-4o`
	if got != want {
		t.Errorf("LaunchCommand() = %q, want %q", got, want)
	}
	if got := adapter.LaunchCommand(map[string]string{"LEGATO_SANDBOXED": "1", "LEGATO_SANDBOX_BACKEND": "bwrap"}, "", "", ""); got != "codex --model gpt-4o" {
		t.Errorf("inside bwrap Codex keeps its own sandbox: %q", got)
	}
}

func TestCodexAdapter_EnvVarsCarriesTheFlattenedProviders(t *testing.T) {
	adapter := hooks.NewCodexAdapter("/usr/bin/legato")

	// The map reaches every Codex session's environment as JSON; the
	// session's launcher reads it and starts the adapter it names.
	adapter.SetFlattenNamespaceTools(map[string]string{"lmstudio": "http://127.0.0.1:1234/v1"})
	vars := adapter.EnvVars("TASK-123", "/tmp/sock")
	raw, ok := vars["LEGATO_CODEX_PROVIDERS"]
	if !ok {
		t.Fatal("LEGATO_CODEX_PROVIDERS is not set for a session with flattened providers")
	}
	var providers map[string]string
	if err := json.Unmarshal([]byte(raw), &providers); err != nil {
		t.Fatalf("LEGATO_CODEX_PROVIDERS is not JSON: %v (%s)", err, raw)
	}
	if providers["lmstudio"] != "http://127.0.0.1:1234/v1" {
		t.Fatalf("providers = %#v", providers)
	}

	// A session without the setting carries no variable, and its launch
	// command is the one it always had: the adapter is the launcher's
	// business, not the typed launch line's.
	plain := adapter.LaunchCommand(nil, "", "", "")
	adapter.SetFlattenNamespaceTools(nil)
	vars = adapter.EnvVars("TASK-123", "/tmp/sock")
	if _, ok := vars["LEGATO_CODEX_PROVIDERS"]; ok {
		t.Fatal("LEGATO_CODEX_PROVIDERS is set with no providers configured")
	}
	if got := adapter.LaunchCommand(nil, "", "", ""); got != plain {
		t.Fatalf("the launch command changed with the setting:\n got %q\nwant %q", got, plain)
	}
}
