package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/swarm"
	"github.com/cpave3/legato/internal/engine/transcript"
	"github.com/cpave3/legato/internal/storetest"
)

// blindOptions start a goldfish critic (LEG-762): blind, in a folder that
// holds only the artifact, on a prompt of its caller's own.
func blindOptions(dir string) AgentSpawnOptions {
	return AgentSpawnOptions{Start: StartWorkflow, Slot: "goldfish", WorkingDir: dir, Blind: true, Unsandboxed: true,
		LaunchPrompt: "[legato refine] Read artifact.md and list what is unclear."}
}

func TestABlindSpawnIsRefusedWithoutTheSandbox(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	svc := NewAgentService(s, newMockTmux(), t.TempDir(), AgentServiceOptions{Adapter: &fakeAdapter{name: "claude-code"}})
	createTask(t, s, "task-1")
	err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, blindOptions(t.TempDir()))
	if !errors.Is(err, ErrBlindNeedsSandbox) {
		t.Fatalf("err = %v, want ErrBlindNeedsSandbox", err)
	}
}

// A blind Chimera critic starts, blind but with its own state shared: a
// gap the operator accepted.
func TestABlindChimeraSpawnStartsBlind(t *testing.T) {
	svc, s, _ := sandboxedService(t, &fakeBackend{})
	createTask(t, s, "task-1")
	opts := blindOptions(t.TempDir())
	opts.AgentKind = "chimera"
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, opts); err != nil {
		t.Fatal(err)
	}
	session, err := svc.GetAgentSession(WithAgentSlot(context.Background(), "goldfish"), "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if blind, err := s.ExecutionBlind(context.Background(), session.ExecutionID); err != nil || !blind {
		t.Fatalf("execution blind = %v, %v", blind, err)
	}
}

func TestABlindSpawnTakesNothingThatCarriesContext(t *testing.T) {
	svc, s, _ := sandboxedService(t, &fakeBackend{})
	createTask(t, s, "task-1")
	for name, change := range map[string]func(*AgentSpawnOptions){
		"an engram":     func(o *AgentSpawnOptions) { o.Engram = "elephant" },
		"a resource":    func(o *AgentSpawnOptions) { o.Resources = []Resource{{Name: "notes"}} },
		"a clone":       func(o *AgentSpawnOptions) { o.Repo = "acme/app" },
		"a resume":      func(o *AgentSpawnOptions) { o.SessionPolicy = "resume" },
		"no own prompt": func(o *AgentSpawnOptions) { o.LaunchPrompt = "" },
	} {
		opts := blindOptions(t.TempDir())
		change(&opts)
		if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, opts); err == nil {
			t.Errorf("a blind spawn with %s was started", name)
		}
	}
}

func TestABlindSpawnIsSandboxedReadOnlyBlindAndToldOnlyItsOwnPrompt(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, mt := sandboxedService(t, backend)
	svc.(interface{ SetSessionEnv(SessionEnvProvider) }).SetSessionEnv(fixedSessionEnv{"LEGATO_GITHUB_API_URL": "http://proxy"})
	home := os.Getenv("HOME")
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"me"},"projects":{"/secret/brief":{"history":["the brief"]}},"githubRepoPaths":{"acme/app":["/x"]},"mcpServers":{"notes":{"type":"http","url":"https://notes.example"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	createTask(t, s, "task-1")
	dir := t.TempDir()
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, blindOptions(dir)); err != nil {
		t.Fatal(err)
	}
	ctx := WithAgentSlot(context.Background(), "goldfish")
	session, err := svc.GetAgentSession(ctx, "task-1")
	if err != nil || !session.Sandboxed {
		t.Fatalf("session = %+v, %v", session, err)
	}
	if blind, err := s.ExecutionBlind(context.Background(), session.ExecutionID); err != nil || !blind {
		t.Fatalf("execution blind = %v, %v", blind, err)
	}
	if readOnly, err := s.ExecutionReadOnly(context.Background(), session.ExecutionID); err != nil || !readOnly {
		t.Fatalf("execution read-only = %v, %v", readOnly, err)
	}
	// Its launch prompt is its caller's alone: no peers, guidance or tools.
	agentDir, err := swarm.AgentDir(AgentSlotKey("task-1", "goldfish"))
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := os.ReadFile(filepath.Join(agentDir, "role-prompt.md"))
	if err != nil || string(prompt) != blindOptions(dir).LaunchPrompt {
		t.Fatalf("launch prompt = %q, %v", prompt, err)
	}
	if len(backend.plans) != 1 {
		t.Fatalf("plans = %d", len(backend.plans))
	}
	m := mounted(backend.plans[0])
	// Its own transcript folder is made on the host, and the only one it sees.
	project := filepath.Join(home, ".claude", "projects", transcript.ClaudeProjectFolder(dir))
	if info, err := os.Stat(project); err != nil || !info.IsDir() {
		t.Fatalf("project folder %s: %v", project, err)
	}
	if m[project].Kind != sandbox.ReadWrite {
		t.Fatalf("project folder mount = %+v", m[project])
	}
	if _, ok := m[filepath.Join(home, ".claude")]; ok {
		t.Fatal("a blind session sees the whole of ~/.claude")
	}
	// ~/.claude.json is a copy without its record of projects.
	copyMount, ok := m[filepath.Join(home, ".claude.json")]
	if !ok || copyMount.Path == filepath.Join(home, ".claude.json") {
		t.Fatalf("~/.claude.json mount = %+v", copyMount)
	}
	raw, err := os.ReadFile(copyMount.Path)
	if err != nil {
		t.Fatal(err)
	}
	var copied map[string]any
	if err := json.Unmarshal(raw, &copied); err != nil {
		t.Fatal(err)
	}
	if _, ok := copied["projects"]; ok || copied["oauthAccount"] == nil || copied["githubRepoPaths"] != nil || copied["mcpServers"] != nil {
		t.Fatalf("the copy = %s", raw)
	}
	// No credential channels: nothing a goldfish does needs them.
	if env := mt.envVarsFor(AgentTmuxSession("task-1", "goldfish")); env["LEGATO_GITHUB_API_URL"] != "" || env["LEGATO_BROKER_TOKEN"] == "" {
		t.Fatalf("session env = %v: want the broker and no credential channel", env)
	}
}

func TestABlindSessionIsNoOnesPeer(t *testing.T) {
	svc, s, _ := sandboxedService(t, &fakeBackend{})
	createTask(t, s, "task-1")
	createTask(t, s, "task-2")
	repo := initTestRepo(t)
	if err := svc.SpawnAgent(context.Background(), "task-2", 0, 0, AgentSpawnOptions{WorkingDir: repo}); err != nil {
		t.Fatal(err)
	}
	// Even working in the same folder, it is not listed, and lists no one.
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, blindOptions(repo)); err != nil {
		t.Fatal(err)
	}
	peers, err := svc.ListPeers(context.Background(), "task-2", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, peer := range peers {
		if peer.Slot == "goldfish" {
			t.Fatalf("the blind session is listed as a peer: %+v", peer)
		}
	}
	session, err := svc.GetAgentSession(WithAgentSlot(context.Background(), "goldfish"), "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if peers, err := svc.ListPeers(context.Background(), "task-1", session.ExecutionID, ""); err == nil && len(peers) > 0 {
		t.Fatalf("the blind session sees peers: %+v", peers)
	}
}

// A blind Codex session reads its configuration without the operator's MCP
// servers, which would reach context its MCP tool list leaves out.
func TestABlindCodexSessionsConfigHasNoMCPServers(t *testing.T) {
	t.Parallel()
	home, scratch := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	config := "model = \"gpt-5\"\n\n[mcp_servers.notes]\ncommand = \"notes-mcp\"\n\n[profiles.fast]\nmodel = \"gpt-5-mini\"\n"
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	in := SandboxPlanInput{Home: home, AgentKind: "codex", WorkDir: t.TempDir(), ExecutionID: "ex-1", ScratchDir: scratch}
	blind, err := prepareBlind(in, SandboxBlind{})
	if err != nil {
		t.Fatal(err)
	}
	if blind.CodexConfigAt != filepath.Join(home, ".codex", "config.toml") {
		t.Fatalf("config at %q", blind.CodexConfigAt)
	}
	raw, err := os.ReadFile(blind.CodexConfigCopy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "mcp_servers") || strings.Contains(string(raw), "notes-mcp") || !strings.Contains(string(raw), "gpt-5-mini") {
		t.Fatalf("the copy = %s", raw)
	}
}
