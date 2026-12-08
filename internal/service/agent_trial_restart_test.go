package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// A trial's agent is started with its eval mark and the trial's checks
// (unattended, read-only, throwaway). A restart, a sandbox switch, a
// restore or a fresh start would start it again without them, so each is
// refused: a trial ends when its agent is lost (spec LEG-905 § Pure evals,
// Ending; review of LEG-921/927).
func TestATrialsAgentIsNeverRestartedOrSwitched(t *testing.T) {
	for _, how := range []string{"execution marked", "task marked"} {
		for _, switchSandbox := range []bool{false, true} {
			name := how
			if switchSandbox {
				name += ", sandbox switch"
			}
			t.Run(name, func(t *testing.T) {
				f := newRestartFixture(t)
				ctx := context.Background()
				createTask(t, f.store, "task-r")
				cwd := t.TempDir()
				if err := f.svc.SpawnAgent(ctx, "task-r", 0, 0, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: cwd}); err != nil {
					t.Fatal(err)
				}
				f.reportConversation(t, "task-r", cwd)
				before, _ := f.store.GetAgentSessionByTaskID(ctx, "task-r")
				if how == "execution marked" {
					if err := f.store.SetExecutionEvalMark(ctx, before.ExecutionID, store.ExecutionEvalShadow); err != nil {
						t.Fatal(err)
					}
				} else if err := MarkEval(ctx, f.store, "task-r", EvalMark{Eval: "smoke", Trial: "tr-1"}); err != nil {
					t.Fatal(err)
				}

				var err error
				if switchSandbox {
					_, err = f.svc.(SandboxSwitcher).RestartAgentSwitchingSandbox(ctx, "task-r", nil)
				} else {
					err = f.svc.(AgentRestarter).RestartAgent(ctx, "task-r", nil)
				}

				if !errors.Is(err, ErrAgentNotRestartable) || !strings.Contains(err.Error(), "eval trial") {
					t.Fatalf("err = %v, want ErrAgentNotRestartable naming the eval trial", err)
				}
				after, err := f.store.GetAgentSessionByTaskID(ctx, "task-r")
				if err != nil || after.ExecutionID != before.ExecutionID || !f.tmux.sessionAlive("legato-task-r") {
					t.Fatalf("agent after a refused restart = %#v, %v; want it still running", after, err)
				}
			})
		}
	}
}

func TestATrialsConversationIsNeverRestoredOrStartedFresh(t *testing.T) {
	for _, target := range []string{RestoreIntoTask, RestoreIntoNewTask} {
		for _, fresh := range []bool{false, true} {
			name := target
			if fresh {
				name += ", fresh"
			}
			t.Run(name, func(t *testing.T) {
				f := newRestartFixture(t)
				ctx := context.Background()
				createTask(t, f.store, "task-1")
				cwd := t.TempDir()
				if err := f.svc.SpawnAgent(ctx, "task-1", 0, 0, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: cwd}); err != nil {
					t.Fatal(err)
				}
				f.reportAs(t, "task-1", cwd, "conv-1")
				session, _ := f.store.GetAgentSessionByTaskID(ctx, "task-1")
				if err := f.store.SetExecutionEvalMark(ctx, session.ExecutionID, store.ExecutionEvalTrial); err != nil {
					t.Fatal(err)
				}
				if err := f.svc.KillAgent(ctx, "task-1"); err != nil {
					t.Fatal(err)
				}
				f.clearSent()
				history := f.history()
				id := f.conversationID(t, "task-1", "conv-1")

				var err error
				if fresh {
					_, err = history.StartFresh(ctx, id, target, cwd)
				} else {
					err = restoreErr(history, ctx, id, target)
				}

				if refused := refusal(t, err); !strings.Contains(refused.Reason, "eval trial") {
					t.Fatalf("refusal = %+v, want the eval trial named", refused)
				}
				agents, _ := f.svc.ListAgents(ctx)
				for _, a := range agents {
					if a.Status == "running" {
						t.Fatalf("an agent was started: %+v", a)
					}
				}
			})
		}
	}
}
