package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cpave3/legato/internal/engine/swarm"
	"github.com/cpave3/legato/internal/storetest"
)

const knowledgeText = "## Knowledge\n\nSearch it with knowledge_search."

// knowledgePromptAdapter is an agent tool whose sessions have Legato's tools
// but whose model is not given the server's instructions (Codex, a legacy
// Chimera): it says whether the knowledge guidance goes in its launch prompt.
type knowledgePromptAdapter struct {
	branchToolsPromptAdapter
	inPrompt bool
}

func (a knowledgePromptAdapter) KnowledgeInLaunchPrompt() bool { return a.inPrompt }

func knowledgeAdapter(inPrompt bool) knowledgePromptAdapter {
	return knowledgePromptAdapter{
		branchToolsPromptAdapter: branchToolsPromptAdapter{toolsPromptAdapter{fakeAdapter: &fakeAdapter{name: "codex-like"}, tools: "## Legato tools"}},
		inPrompt:                 inPrompt,
	}
}

// These tests are sequential: each agent's prompt files are under the
// test binary's one home, ~/.legato/agents/<task>/.

// configuredKnowledge is the guidance a configured knowledge base gives.
func configuredKnowledge(context.Context) string { return knowledgeText }

func TestSpawnAgent_KnowledgeGuidanceFollowsTheToolsGuidanceOnce(t *testing.T) {
	service := AgentServiceOptions{Adapter: knowledgeAdapter(true), KnowledgeGuidance: configuredKnowledge}

	for name, opts := range map[string]AgentSpawnOptions{
		"plain":      {},
		"handed off": {Branches: SessionBranches{Base: "legato/k7q2", Granted: true}},
		"own prompt": {LaunchPrompt: "You are the Reeve."},
	} {
		prompt, _ := spawnWithAndReadPrompt(t, service, "task-1", opts)
		if n := strings.Count(prompt, knowledgeText); n != 1 {
			t.Errorf("%s: the launch prompt holds the knowledge guidance %d times: %q", name, n, prompt)
			continue
		}
		if tools, knowledge := strings.Index(prompt, "## Legato tools"), strings.Index(prompt, knowledgeText); knowledge < tools {
			t.Errorf("%s: the knowledge guidance comes before the tools guidance: %q", name, prompt)
		}
	}
}

func TestSpawnAgent_KnowledgeGuidanceOnlyForAToolThatTakesItInItsLaunchPrompt(t *testing.T) {
	for name, adapter := range map[string]AIToolAdapter{
		"says no":           knowledgeAdapter(false),
		"has no capability": branchToolsPromptAdapter{toolsPromptAdapter{fakeAdapter: &fakeAdapter{name: "claude-code"}, tools: "## Legato tools"}},
	} {
		prompt, _ := spawnWithAndReadPrompt(t, AgentServiceOptions{Adapter: adapter, KnowledgeGuidance: configuredKnowledge}, "task-1")
		if strings.Contains(prompt, "Knowledge") {
			t.Errorf("%s: the launch prompt mentions the knowledge base: %q", name, prompt)
		}
	}
}

// The guidance is read at each spawn, so saving the knowledge base reaches
// the next agent without a restart, and removing it does too.
func TestSpawnAgent_KnowledgeGuidanceIsReadAtEachSpawn(t *testing.T) {
	var configured atomic.Bool
	service := AgentServiceOptions{Adapter: knowledgeAdapter(true), KnowledgeGuidance: func(context.Context) string {
		if configured.Load() {
			return knowledgeText
		}
		return ""
	}}

	if prompt, _ := spawnWithAndReadPrompt(t, service, "task-1"); strings.Contains(prompt, "Knowledge") {
		t.Fatalf("with no knowledge base: %q", prompt)
	}
	configured.Store(true)
	if prompt, _ := spawnWithAndReadPrompt(t, service, "task-2"); strings.Count(prompt, knowledgeText) != 1 {
		t.Fatalf("after the knowledge base was saved: %q", prompt)
	}
}

// A blind agent (LEG-762) is told its caller's prompt and nothing else, the
// knowledge guidance included, even by a tool that takes it.
func TestSpawnAgent_ABlindSpawnIsNotToldOfTheKnowledgeBase(t *testing.T) {
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	home := t.TempDir()
	t.Setenv("HOME", home)
	adapter := knowledgeAdapter(true)
	adapter.name = "codex"
	svc := NewAgentService(s, newMockTmux(), t.TempDir(), AgentServiceOptions{
		Adapter: adapter, KnowledgeGuidance: configuredKnowledge,
		Sandbox: &SandboxSettings{Backend: &fakeBackend{}, Base: SandboxPlanInput{Home: home, RuntimeDir: filepath.Join(t.TempDir(), "legato"), DefaultMounts: true}},
	})
	svc.(interface{ SetBrokerEnv(SessionEnvProvider) }).SetBrokerEnv(testBrokerEnv(t))
	createTask(t, s, "task-1")
	opts := blindOptions(t.TempDir())
	opts.AgentKind = "codex"
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, opts); err != nil {
		t.Fatal(err)
	}
	agentDir, err := swarm.AgentDir(AgentSlotKey("task-1", "goldfish"))
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := os.ReadFile(filepath.Join(agentDir, "role-prompt.md"))
	if err != nil || string(prompt) != opts.LaunchPrompt {
		t.Fatalf("blind launch prompt = %q, %v", prompt, err)
	}
}
