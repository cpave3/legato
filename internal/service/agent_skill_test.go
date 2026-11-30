package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/store"
)

// Running a managed skill on an agent as its operator would (LEG-752).

func skillAdapters() map[string]AIToolAdapter {
	return map[string]AIToolAdapter{
		"claude-code": hooks.NewClaudeCodeAdapter("legato"), "codex": hooks.NewCodexAdapter("legato"), "chimera": hooks.NewChimeraAdapter("legato"),
	}
}

// newSkilledClaudeAgent is a bridged Claude Code agent started with the
// skill handoff.
func newSkilledClaudeAgent(t *testing.T, taskID string) *bridgedClaudeAgent {
	t.Helper()
	agent := newBridgedClaudeAgent(t, taskID)
	agent.svc.(*agentService).adapters = skillAdapters()
	agent.mod(`{"type":"hello","sessionId":"claude-1","cwd":` + jsonString(t.TempDir()) + `,"model":"claude-opus-5-5","commands":[{"name":"compact"},{"name":"legato-skills:handoff"}]}`)
	return agent
}

func (a *bridgedClaudeAgent) noCommand() {
	a.t.Helper()
	select {
	case command := <-a.commands:
		a.t.Fatalf("sent %v, want nothing", command)
	default:
	}
}

func skillRunner(t *testing.T, svc AgentService) AgentSkillRunner {
	t.Helper()
	runner, ok := svc.(AgentSkillRunner)
	if !ok {
		t.Fatal("the agent service cannot run skills")
	}
	return runner
}

func TestASkillReachesAClaudeAgentAsItsBareSlashCommand(t *testing.T) {
	t.Parallel()
	agent := newSkilledClaudeAgent(t, "TASK-42")

	if err := skillRunner(t, agent.svc).RunSkill(context.Background(), "TASK-42", "handoff", "slice 2\nof 5"); err != nil {
		t.Fatal(err)
	}

	if command := agent.nextCommand(); command["type"] != "submit" || command["text"] != "/legato-skills:handoff slice 2\nof 5" {
		t.Fatalf("command = %v", command)
	}
}

// A message sent during a turn joins it as text, which runs no command.
func TestASkillIsNotSentIntoARunningTurn(t *testing.T) {
	t.Parallel()
	agent := newSkilledClaudeAgent(t, "TASK-42")
	agent.mod(`{"type":"turn_start","turnId":"turn-1"}`)

	err := skillRunner(t, agent.svc).RunSkill(context.Background(), "TASK-42", "handoff", "")

	if !errors.Is(err, ErrAgentWorking) {
		t.Fatalf("err = %v, want ErrAgentWorking", err)
	}
	agent.noCommand()
}

// An agent started before the skill was added or turned on has no such
// command: Claude Code would drop the message without a word.
func TestASkillTheSessionDoesNotHaveIsRefusedByName(t *testing.T) {
	t.Parallel()
	agent := newSkilledClaudeAgent(t, "TASK-42")

	err := skillRunner(t, agent.svc).RunSkill(context.Background(), "TASK-42", "tdd", "")

	if err == nil || errors.Is(err, ErrAgentWorking) || !strings.Contains(err.Error(), `"tdd"`) {
		t.Fatalf("err = %v, want one naming the skill", err)
	}
	agent.noCommand()
}

// skilledChimera is a Chimera session that has the skill handoff.
type skilledChimera struct {
	mu       sync.Mutex
	status   string
	messages []string
}

func (c *skilledChimera) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/sessions/session-1":
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "session-1", "cwd": "/tmp", "status": c.status})
	case "GET /v1/sessions/session-1/skills":
		_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "handoff"}})
	case "POST /v1/sessions/session-1/messages":
		var body struct{ Content string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.messages = append(c.messages, body.Content)
		w.WriteHeader(http.StatusAccepted)
	default:
		http.NotFound(w, r)
	}
}

func newSkilledAgent(t *testing.T, kind string, session http.Handler) AgentService {
	t.Helper()
	svc, s, _ := newDiscoveryTestService(t)
	svc.(*agentService).adapters = skillAdapters()
	createTask(t, s, "TASK-7")
	ctx := context.Background()
	if err := s.InsertAgentSession(ctx, store.AgentSession{TaskID: "TASK-7", TmuxSession: "legato-TASK-7", AgentKind: kind, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(session)
	t.Cleanup(server.Close)
	if err := s.UpdateChimeraDiscovery(ctx, "TASK-7", "session-1", server.URL); err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestASkillReachesAChimeraSessionByItsPlainNameOnceItIsIdle(t *testing.T) {
	t.Parallel()
	session := &skilledChimera{status: "running"}
	runner := skillRunner(t, newSkilledAgent(t, "chimera", session))

	if err := runner.RunSkill(context.Background(), "TASK-7", "handoff", "slice 2"); !errors.Is(err, ErrAgentWorking) {
		t.Fatalf("err = %v, want ErrAgentWorking", err)
	}
	session.mu.Lock()
	session.status = "idle"
	session.mu.Unlock()
	if err := runner.RunSkill(context.Background(), "TASK-7", "handoff", "slice 2"); err != nil {
		t.Fatal(err)
	}

	if len(session.messages) != 1 || session.messages[0] != "/handoff slice 2" {
		t.Fatalf("messages = %q", session.messages)
	}
}

// A session that has started and has no skills at all lacks this one too:
// only one that has yet to say where it works is still starting.
func TestAnEmptySkillListIsAStartOnlyUntilTheSessionHasSaidWhereItWorks(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		cwd     string
		working bool
	}{"started": {"/tmp", false}, "starting": {"", true}} {
		t.Run(name, func(t *testing.T) {
			server := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/skills") {
					_, _ = w.Write([]byte(`[]`))
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "session-1", "cwd": c.cwd, "status": "idle"})
			})

			err := skillRunner(t, newSkilledAgent(t, "chimera", server)).RunSkill(context.Background(), "TASK-7", "handoff", "")

			if errors.Is(err, ErrAgentWorking) != c.working {
				t.Fatalf("err = %v, want ErrAgentWorking: %v", err, c.working)
			}
			if !c.working && (err == nil || !strings.Contains(err.Error(), `"handoff"`)) {
				t.Fatalf("err = %v, want one naming the skill", err)
			}
		})
	}
}

func TestASkillOnACodexAgentIsUnsupported(t *testing.T) {
	t.Parallel()
	session := &skilledChimera{status: "idle"}

	err := skillRunner(t, newSkilledAgent(t, "codex", session)).RunSkill(context.Background(), "TASK-7", "handoff", "")

	if !errors.Is(err, ErrSkillsUnsupported) || !strings.Contains(err.Error(), "codex") {
		t.Fatalf("err = %v, want ErrSkillsUnsupported naming codex", err)
	}
	if len(session.messages) != 0 {
		t.Fatalf("messages = %q, want none", session.messages)
	}
}
