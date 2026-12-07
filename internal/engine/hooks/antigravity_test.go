package hooks

import (
	"strings"
	"testing"
)

func TestAntigravityLaunchCommandRunsAgyUnderTheACPBridge(t *testing.T) {
	t.Parallel()
	a := NewAntigravityAdapter("/bin/legato", "/home/me/.local/bin/agy")
	a.SetLaunchArgs([]string{"--disable-telemetry"})
	a.SetTiers(map[string][]string{"big": {"--model", "gemini-pro", "--mode", "plan", "--add-dir", "/data dir"}})
	a.SetMCPTools(true)
	env := map[string]string{"LEGATO_ROLE_PROMPT_FILE": "/p/role.md"}
	got := a.LaunchCommand(env, "brief", "gemini-flash", "big")
	want := `/bin/legato agent acp --tool antigravity --system-prompt-file "$LEGATO_ROLE_PROMPT_FILE" --mcp --model gemini-pro --mode plan -- /home/me/.local/bin/agy acp --disable-telemetry --add-dir '/data dir'`
	if got != want {
		t.Errorf("launch =\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(got, "--sandbox") {
		t.Error("agy's own sandbox cannot nest in Legato's")
	}
}

func TestAntigravityResumeLeavesTheRolePromptOut(t *testing.T) {
	t.Parallel()
	a := NewAntigravityAdapter("/bin/legato", "")
	got := a.LaunchCommand(map[string]string{"LEGATO_ROLE_PROMPT_FILE": "/p", "LEGATO_SESSION_POLICY": "resume"}, "", "", "")
	if got != "/bin/legato agent acp --tool antigravity -- agy acp" {
		t.Errorf("launch = %s", got)
	}
}

func TestAntigravityAdapterCapabilities(t *testing.T) {
	t.Parallel()
	a := NewAntigravityAdapter("/bin/legato", "agy")
	if a.Name() != "antigravity" || !a.BindsNativeEndpoint() || !a.NeedsReviewsPrompt() {
		t.Error("capabilities")
	}
	if a.ToolsPrompt() != "" || a.KnowledgeInLaunchPrompt() {
		t.Error("no tools, no tools prompt")
	}
	a.SetMCPTools(true)
	a.SetToolsPrompt("TOOLS")
	if a.ToolsPrompt() != "TOOLS" || !a.KnowledgeInLaunchPrompt() {
		t.Error("tools prompt")
	}
	if got := a.PromptsOffArgs(); len(got) != 1 || got[0] != "--dangerously-skip-permissions" {
		t.Errorf("prompts off = %v", got)
	}
	if err := a.InstallHooks(t.TempDir()); err != nil {
		t.Error(err)
	}
}
