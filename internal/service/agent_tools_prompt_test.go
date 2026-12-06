package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/storetest"
)

// toolsPromptAdapter stands in for an agent tool whose sessions get Legato's
// tools but whose model is not told about them by the tool itself.
type toolsPromptAdapter struct {
	*fakeAdapter
	tools string
}

func (a toolsPromptAdapter) ToolsPrompt() string { return a.tools }

func spawnAndReadPrompt(t *testing.T, adapter AIToolAdapter, taskID string, opts ...AgentSpawnOptions) (string, bool) {
	t.Helper()
	return spawnWithAndReadPrompt(t, AgentServiceOptions{Adapter: adapter}, taskID, opts...)
}

func spawnWithAndReadPrompt(t *testing.T, service AgentServiceOptions, taskID string, opts ...AgentSpawnOptions) (string, bool) {
	t.Helper()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	mt := newMockTmux()
	svc := NewAgentService(s, mt, t.TempDir(), service)
	createTask(t, s, taskID)
	if err := svc.SpawnAgent(context.Background(), taskID, 0, 0, opts...); err != nil {
		t.Fatal(err)
	}
	path := mt.envVarsFor("legato-" + taskID)["LEGATO_ROLE_PROMPT_FILE"]
	if path == "" {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data), true
}

// A plain session of such a tool had no launch prompt at all. It gets one,
// so its agent knows the tools are there without being told by the person.
func TestSpawnAgent_ToolsPromptReachesAPlainSession(t *testing.T) {
	adapter := toolsPromptAdapter{fakeAdapter: &fakeAdapter{name: "codex-like"}, tools: "## Legato tools\n\nUse show_card without being asked."}

	prompt, ok := spawnAndReadPrompt(t, adapter, "task-1")

	if !ok {
		t.Fatal("no launch prompt was written, so the agent never learns of its tools")
	}
	if prompt != "## Legato tools\n\nUse show_card without being asked."+withStage {
		t.Fatalf("launch prompt = %q", prompt)
	}
}

func TestSpawnAgent_ToolsPromptFollowsTheRolePromptOfASwarmParticipant(t *testing.T) {
	adapter := toolsPromptAdapter{
		fakeAdapter: &fakeAdapter{name: "codex-like", rolePrompts: map[string]string{"conductor": "you are the conductor"}},
		tools:       "## Legato tools\n\nUse show_card without being asked.",
	}

	prompt, ok := spawnAndReadPrompt(t, adapter, "parent-1", AgentSpawnOptions{Role: "conductor", ParentTaskID: "parent-1", Brief: "kick off"})

	if !ok {
		t.Fatal("no launch prompt was written")
	}
	role, tools := strings.Index(prompt, "you are the conductor"), strings.Index(prompt, "## Legato tools")
	if role != 0 || tools <= role {
		t.Fatalf("launch prompt = %q, want the role prompt first and the tools guidance after it", prompt)
	}
}

func TestSpawnAgent_NoToolsPromptLeavesTheLaunchPromptAlone(t *testing.T) {
	// An adapter that has the capability but nothing to say (its sessions get
	// no tools) must not turn a prompt-less launch into one with a prompt.
	if prompt, ok := spawnAndReadPrompt(t, toolsPromptAdapter{fakeAdapter: &fakeAdapter{name: "codex-like"}}, "task-1"); ok {
		t.Fatalf("a launch prompt was written with nothing to say: %q", prompt)
	}
	// An adapter without the capability is launched as before.
	if prompt, ok := spawnAndReadPrompt(t, &fakeAdapter{name: "plain"}, "task-2"); ok {
		t.Fatalf("a launch prompt was written for an adapter with none: %q", prompt)
	}
}

// branchToolsPromptAdapter says what its sessions are told for the branches
// of a handed-off task.
type branchToolsPromptAdapter struct{ toolsPromptAdapter }

func (a branchToolsPromptAdapter) ToolsPromptFor(base, given string, granted bool) string {
	if given != "" {
		return a.tools + "\n\nWork on " + given + ", then " + base + "-<a few words>."
	}
	if granted {
		return a.tools + "\n\nWork on " + base + "; pushing it is already allowed."
	}
	return a.tools + "\n\nWork on " + base + "."
}

// A handed-off task's session is told about its own branches; any other
// session of the same tool gets the ordinary text.
func TestSpawnAgent_AHandedOffSessionIsToldItsBranches(t *testing.T) {
	adapter := branchToolsPromptAdapter{toolsPromptAdapter{fakeAdapter: &fakeAdapter{name: "codex-like"}, tools: "## Legato tools"}}

	prompt, _ := spawnAndReadPrompt(t, adapter, "task-1", AgentSpawnOptions{Branches: SessionBranches{Base: "legato/k7q2", Granted: true}})
	if prompt != "## Legato tools\n\nWork on legato/k7q2; pushing it is already allowed."+withStage {
		t.Fatalf("handed-off launch prompt = %q", prompt)
	}
	pushed, _ := spawnAndReadPrompt(t, adapter, "task-3", AgentSpawnOptions{Branches: SessionBranches{Base: "legato/k7q2", Given: "fix/login-timeout", Granted: true}})
	if pushed != "## Legato tools\n\nWork on fix/login-timeout, then legato/k7q2-<a few words>."+withStage {
		t.Fatalf("launch prompt from a pushed branch = %q", pushed)
	}
	ordinary, _ := spawnAndReadPrompt(t, adapter, "task-2")
	if ordinary != "## Legato tools"+withStage {
		t.Fatalf("ordinary launch prompt = %q", ordinary)
	}
}
