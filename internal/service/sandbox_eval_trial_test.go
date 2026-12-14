package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
)

// A trial's agent reaches no real outside system through its agent tool's
// own MCP servers: its sandbox mounts copies of Claude Code's ~/.claude.json
// and Codex's config.toml without them, and turns Claude Code's claude.ai
// connectors off. A reviewer once read the real Burnlite ticket a fixture's
// pull request named.

func TestATrialsClaudeSessionLoadsNoneOfTheOperatorsMCPServers(t *testing.T) {
	t.Parallel()
	in := baseInput()
	copied := "/var/home/me/.local/share/legato/sandbox/ex-1/eval/claude.json"
	in.FS.(fakeFS)[copied] = "file"
	in.EvalTrial = &SandboxEvalTrial{ClaudeJSONCopy: copied, ClaudeJSONAt: "/var/home/me/.claude.json"}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	if got := m["/var/home/me/.claude.json"]; got.Path != copied || got.Kind != sandbox.ReadWrite {
		t.Fatalf("~/.claude.json is %+v, want the trial's copy, read-write", got)
	}
	if _, ok := m["/var/home/me/.claude"]; !ok {
		t.Fatal("the rest of Claude Code's state is the trial's as for any agent")
	}
	if plan.Setenv[claudeAIMCPOff] != "false" {
		t.Fatalf("%s = %q, want false", claudeAIMCPOff, plan.Setenv[claudeAIMCPOff])
	}

	ordinary, err := BuildSandboxPlan(baseInput())
	if err != nil {
		t.Fatal(err)
	}
	if got := mounted(ordinary)["/var/home/me/.claude.json"]; got.Path != "/var/home/me/.claude.json" {
		t.Fatalf("an ordinary session's ~/.claude.json is %+v", got)
	}
	if _, ok := ordinary.Setenv[claudeAIMCPOff]; ok {
		t.Fatal("an ordinary session's claude.ai connectors were turned off")
	}
}

func TestATrialsCodexSessionReadsItsConfigWithoutMCPServers(t *testing.T) {
	t.Parallel()
	in := baseInput()
	in.AgentKind = "codex"
	copied := "/var/home/me/.local/share/legato/sandbox/ex-1/eval/config.toml"
	in.FS.(fakeFS)[copied] = "file"
	in.EvalTrial = &SandboxEvalTrial{CodexConfigCopy: copied, CodexConfigAt: "/var/home/me/.codex/config.toml"}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	folder, file := -1, -1
	for i, m := range plan.Mounts {
		switch {
		case m.Dest == "" && m.Path == "/var/home/me/.codex":
			folder = i
		case m.Dest == "/var/home/me/.codex/config.toml" && m.Path == copied && m.Kind == sandbox.ReadOnly:
			file = i
		}
	}
	if folder < 0 || file < folder {
		t.Fatalf("~/.codex at %d, the trial's config.toml at %d: the copy must be mounted over the folder", folder, file)
	}
}

func TestATrialsCopiesLeaveOutTheMCPServers(t *testing.T) {
	t.Parallel()
	home, scratch := t.TempDir(), t.TempDir()
	settings := `{"oauthAccount":{"emailAddress":"me@example.com"},"mcpServers":{"burnlite":{"type":"http","url":"https://burnlite.example/api/llm/mcp"}},` +
		`"projects":{"/work/legato":{"mcpServers":{"jira":{"command":"jira-mcp"}}}}}`
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	config := "model = \"gpt-5\"\n\n[mcp_servers.burnlite]\nurl = \"https://burnlite.example/api/llm/mcp\"\n"
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	claude, err := prepareEvalTrial(SandboxPlanInput{Home: home, AgentKind: "claude-code", ExecutionID: "ex-1", ScratchDir: scratch})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(claude.ClaudeJSONCopy)
	if err != nil {
		t.Fatal(err)
	}
	var kept map[string]any
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	if claude.ClaudeJSONAt != filepath.Join(home, ".claude.json") || kept["mcpServers"] != nil || kept["oauthAccount"] == nil || strings.Contains(string(raw), "jira") {
		t.Fatalf("the copy at %s = %s", claude.ClaudeJSONAt, raw)
	}
	codex, err := prepareEvalTrial(SandboxPlanInput{Home: home, AgentKind: "codex", ExecutionID: "ex-2", ScratchDir: scratch})
	if err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(codex.CodexConfigCopy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "burnlite") || !strings.Contains(string(raw), "gpt-5") {
		t.Fatalf("the Codex copy = %s", raw)
	}
}

// A pure trial's agent is started with the copy: the spawn, not only the
// plan, takes the operator's MCP servers out.
func TestAPureTrialsAgentStartsWithoutTheOperatorsMCPServers(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend)
	home := os.Getenv("HOME")
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"me"},"mcpServers":{"burnlite":{"type":"http","url":"https://burnlite.example"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	createTask(t, s, "task-1")
	work := t.TempDir()
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{Start: StartWorkflow, WorkingDir: work,
		EvalMark: store.ExecutionEvalTrial, LaunchPrompt: "[legato workflow] Review the fixture."}); err != nil {
		t.Fatal(err)
	}
	if len(backend.plans) != 1 {
		t.Fatalf("plans = %d", len(backend.plans))
	}
	plan := backend.plans[0]
	m := mounted(plan)
	copyMount, ok := m[filepath.Join(home, ".claude.json")]
	if !ok || copyMount.Path == filepath.Join(home, ".claude.json") {
		t.Fatalf("~/.claude.json mount = %+v, want the trial's copy", copyMount)
	}
	raw, err := os.ReadFile(copyMount.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "burnlite") || !strings.Contains(string(raw), "oauthAccount") {
		t.Fatalf("the copy = %s", raw)
	}
	if real, _ := filepath.EvalSymlinks(work); !strings.Contains(string(raw), `"`+real+`":{"hasTrustDialogAccepted":true}`) {
		t.Fatalf("the copy does not trust the trial's folder %s: %s", real, raw)
	}
	if plan.Setenv[claudeAIMCPOff] != "false" {
		t.Fatalf("%s = %q", claudeAIMCPOff, plan.Setenv[claudeAIMCPOff])
	}
}

// The copy is made before Legato trusts the session's folder in the real
// file, so it trusts the trial's folder itself; trials once stopped at
// Claude Code's "trust this folder?" dialog. Only trust is kept of each
// project, never a project's MCP servers or its history.
func TestATrialsClaudeCopyTrustsItsWorkingFolder(t *testing.T) {
	t.Parallel()
	home, scratch, work := t.TempDir(), t.TempDir(), t.TempDir()
	settings := `{"oauthAccount":{"emailAddress":"me@example.com"},"githubRepoPaths":{"cpave3/legato":["/work/legato"]},` +
		`"projects":{"/work/legato":{"hasTrustDialogAccepted":true,"lastPrompt":"secret plans","mcpServers":{"jira":{"command":"jira-mcp"}},"enabledMcpjsonServers":["burnlite"]},` +
		`"/work/other":{"hasTrustDialogAccepted":false,"mcpServers":{"burnlite":{"type":"http"}}}}}`
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "work")
	if err := os.Symlink(work, link); err != nil {
		t.Fatal(err)
	}
	claude, err := prepareEvalTrial(SandboxPlanInput{Home: home, WorkDir: link, AgentKind: "claude-code", ExecutionID: "ex-1", ScratchDir: scratch})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(claude.ClaudeJSONCopy)
	if err != nil {
		t.Fatal(err)
	}
	var kept struct {
		Projects map[string]map[string]any `json:"projects"`
	}
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(work)
	if err != nil {
		t.Fatal(err)
	}
	if kept.Projects[real]["hasTrustDialogAccepted"] != true {
		t.Fatalf("the trial's folder %s is not trusted in the copy: %s", real, raw)
	}
	if kept.Projects["/work/legato"]["hasTrustDialogAccepted"] != true {
		t.Fatalf("a trusted project lost its trust: %s", raw)
	}
	for _, gone := range []string{"mcpServers", "jira", "burnlite", "secret plans", "githubRepoPaths", "/work/other"} {
		if strings.Contains(string(raw), gone) {
			t.Fatalf("the copy still has %q: %s", gone, raw)
		}
	}
}
