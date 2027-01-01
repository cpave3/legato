package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

func savedNativeConversation(t *testing.T, s *store.Store, taskID, kind, cwd, storageDir string) {
	t.Helper()
	if kind == "claude-code" {
		t.Setenv("CLAUDE_CONFIG_DIR", storageDir)
	}
	ctx := context.Background()
	id, err := s.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: taskID, AgentKind: kind, ExecutionID: "ex-old", TmuxSession: "old", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateExecution(ctx, store.Execution{ID: "ex-old", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: taskID, ExecutionTaskID: taskID, AgentKind: kind, AgentSessionID: &id, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordTaskNativeSession(ctx, taskID, id, "ex-old", kind, "saved-conversation", cwd, storageDir); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateAgentSessionStatus(ctx, taskID, "dead"); err != nil {
		t.Fatal(err)
	}
}

func TestSpawnAgentResumesNativeConversationWithoutFreshKickoff(t *testing.T) {
	for _, kind := range []string{"claude-code", "codex", "antigravity", "pi", "quaver"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			s, err := storetest.Open(t, filepath.Join(t.TempDir(), "resume.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Close() })
			createTask(t, s, "task-resume")
			cwd, storageDir := t.TempDir(), t.TempDir()
			savedNativeConversation(t, s, "task-resume", kind, cwd, storageDir)
			mt := newMockTmux()
			var adapter AIToolAdapter = hooks.NewClaudeCodeAdapter("legato")
			want := "claude --resume saved-conversation"
			storageKey := "CLAUDE_CONFIG_DIR"
			if kind == "codex" {
				codex := hooks.NewCodexAdapter("legato")
				codex.SetNativeBridge(true)
				adapter, want, storageKey = codex, "legato agent codex -- resume saved-conversation", "CODEX_HOME"
			}
			if kind == "pi" || kind == "quaver" {
				pi := hooks.NewPiAdapter("legato", "pi")
				pi.SetModDir("/mods/legato")
				adapter, want, storageKey = pi, "legato agent pi --extension /mods/legato/index.ts -- pi --mode rpc", "PI_CODING_AGENT_DIR"
				if kind == "quaver" {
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
					adapter = pi.Quaver(ext)
					want = "legato agent pi --extension " + common + "/index.ts -- pi --mode rpc -e " + ext + "/index.ts"
				}
			}
			if kind == "antigravity" {
				// The bridge reads the conversation to load from the
				// environment; agy's folder is not moved by any variable.
				adapter, want, storageKey = hooks.NewAntigravityAdapter("legato", "agy"), "legato agent acp --tool antigravity -- agy acp", ""
			}
			svc := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: hooks.NewChimeraAdapter("legato"), Adapters: map[string]AIToolAdapter{kind: adapter}, NewWorkDefaults: func(context.Context, string) (NewWorkDefaults, error) {
				t.Fatal("resume consulted new-work defaults")
				return NewWorkDefaults{}, nil
			}, DisablePeerAwareness: true, BriefKickoffDelay: time.Millisecond})
			svc.(*agentService).nativeBindTimeout = time.Millisecond
			if err := svc.SpawnAgent(context.Background(), "task-resume", 0, 0, AgentSpawnOptions{SessionPolicy: "resume", Brief: "fresh kickoff must not be sent"}); err != nil {
				t.Fatal(err)
			}
			lines := mt.sentLinesFor("legato-task-resume")
			if kind == "claude-code" {
				want = "env CLAUDE_CONFIG_DIR=" + shellWord(storageDir) + " " + want
			}
			if len(lines) != 1 || !strings.HasPrefix(lines[0], want) {
				t.Fatalf("launch lines = %q, want %s", lines, want)
			}
			if strings.Contains(lines[0], "developer_instructions") || strings.Contains(lines[0], "append-system-prompt") {
				t.Fatalf("fresh prompt was injected: %s", lines[0])
			}
			env := mt.envVarsFor("legato-task-resume")
			if (storageKey != "" && env[storageKey] != storageDir) || env["LEGATO_RESUME_SESSION_ID"] != "saved-conversation" || env["LEGATO_SESSION_POLICY"] != "resume" {
				t.Fatalf("resume environment = %v", env)
			}
			execution, err := s.GetExecution(context.Background(), env["LEGATO_EXECUTION_ID"])
			if err != nil || execution.WorkingDir != cwd {
				t.Fatalf("execution = %#v, %v", execution, err)
			}
			time.Sleep(30 * time.Millisecond)
			if lines := mt.sentLinesFor("legato-task-resume"); len(lines) != 1 {
				t.Fatalf("resume replayed kickoff: %q", lines)
			}
		})
	}
}

func TestSpawnAgentRejectsIncompatibleNativeResumeBeforeLaunch(t *testing.T) {
	for _, failure := range []string{"missing-record", "wrong-id", "different-directory", "deleted-directory", "wrong-adapter", "wrong-adapter-new"} {
		t.Run(failure, func(t *testing.T) {
			s, err := storetest.Open(t, filepath.Join(t.TempDir(), "resume.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Close() })
			createTask(t, s, "task-resume")
			cwd := t.TempDir()
			if failure != "missing-record" {
				savedNativeConversation(t, s, "task-resume", "codex", cwd, "")
			}
			opt := AgentSpawnOptions{AgentKind: "codex", SessionPolicy: "resume"}
			adapter := AIToolAdapter(hooks.NewCodexAdapter("legato"))
			switch failure {
			case "wrong-id":
				opt.ResumeSessionID = "another-conversation"
			case "different-directory":
				opt.WorkingDir = t.TempDir()
			case "deleted-directory":
				if err := os.Remove(cwd); err != nil {
					t.Fatal(err)
				}
			case "wrong-adapter":
				adapter = hooks.NewClaudeCodeAdapter("legato")
			case "wrong-adapter-new":
				adapter = hooks.NewClaudeCodeAdapter("legato")
				opt.SessionPolicy = "new"
			}
			mt := newMockTmux()
			svc := NewAgentService(s, mt, cwd, AgentServiceOptions{Adapter: adapter, DisablePeerAwareness: true})
			if err := svc.SpawnAgent(context.Background(), "task-resume", 0, 0, opt); !errors.Is(err, ErrTaskResumeConflict) {
				t.Fatalf("resume error = %v", err)
			}
			if mt.sessionAlive("legato-task-resume") {
				t.Fatal("invalid resume launched a terminal")
			}
		})
	}
}

func TestNativeHistoryDoesNotChangeWorkflowLaunchDefault(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "resume.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	createTask(t, s, "task-resume")
	cwd := t.TempDir()
	savedNativeConversation(t, s, "task-resume", "codex", cwd, "")
	mt := newMockTmux()
	svc := NewAgentService(s, mt, cwd, AgentServiceOptions{Adapter: hooks.NewCodexAdapter("legato"), DisablePeerAwareness: true})
	if err := svc.SpawnAgent(context.Background(), "task-resume", 0, 0, AgentSpawnOptions{ExecutionKind: store.ExecutionWorkflowAgent}); err != nil {
		t.Fatal(err)
	}
	if cmd := mt.sentLinesFor("legato-task-resume"); len(cmd) != 1 || strings.Contains(cmd[0], " resume ") {
		t.Fatalf("workflow launch = %q", cmd)
	}
}

func TestSpawnAgentRejectsConfiguredNativeSessionOverride(t *testing.T) {
	for _, kind := range []string{"claude-code", "codex"} {
		for _, tier := range []string{"", "selected"} {
			t.Run(kind+"/"+tier, func(t *testing.T) {
				s, err := storetest.Open(t, filepath.Join(t.TempDir(), "resume.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { s.Close() })
				createTask(t, s, "task-resume")
				cwd := t.TempDir()
				savedNativeConversation(t, s, "task-resume", kind, cwd, t.TempDir())
				var adapter AIToolAdapter
				flag := "--worktree"
				if kind == "claude-code" {
					a := hooks.NewClaudeCodeAdapter("legato")
					if tier == "" {
						a.SetLaunchArgs([]string{flag})
					} else {
						a.SetTiers(map[string][]string{tier: {flag}})
					}
					adapter = a
				} else {
					flag = "--cd=/different/workspace"
					a := hooks.NewCodexAdapter("legato")
					if tier == "" {
						a.SetLaunchArgs([]string{flag})
					} else {
						a.SetTiers(map[string][]string{tier: {flag}})
					}
					adapter = a
				}
				mt := newMockTmux()
				svc := NewAgentService(s, mt, cwd, AgentServiceOptions{Adapter: adapter, DisablePeerAwareness: true})
				err = svc.SpawnAgent(context.Background(), "task-resume", 0, 0, AgentSpawnOptions{SessionPolicy: "resume", Tier: tier})
				if !errors.Is(err, ErrTaskResumeConflict) || !strings.Contains(err.Error(), flag) {
					t.Fatalf("configured override error = %v", err)
				}
				if mt.sessionAlive("legato-task-resume") {
					t.Fatal("invalid resume launched a terminal")
				}
			})
		}
	}
}

func TestSpawnAgentResumeUsesNewestConversationInItsOwnSlot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "slots.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTask(t, db, "task-slots")
	cwd := t.TempDir()
	for i, record := range []struct{ kind, slot string }{{"claude-code", "main"}, {"codex", "main"}, {"chimera", "reviewer"}} {
		ex := fmt.Sprintf("ex-%d", i)
		id, err := db.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "task-slots", Slot: record.slot, AgentKind: record.kind, ExecutionID: ex, TmuxSession: ex, Status: "running"})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.CreateExecution(ctx, store.Execution{ID: ex, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task-slots", ExecutionTaskID: "task-slots", AgentKind: record.kind, AgentSessionID: &id, StartedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.RecordTaskNativeSession(ctx, "task-slots", id, ex, record.kind, "saved-"+record.kind, cwd, ""); err != nil {
			t.Fatal(err)
		}
		if err := db.FinishAgentSession(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	mt := newMockTmux()
	claude := hooks.NewClaudeCodeAdapter("legato")
	svc := NewAgentService(db, mt, cwd, AgentServiceOptions{Adapter: claude, Adapters: map[string]AIToolAdapter{"claude-code": claude, "codex": hooks.NewCodexAdapter("legato"), "chimera": hooks.NewChimeraAdapter("legato")}, NewWorkDefaults: func(context.Context, string) (NewWorkDefaults, error) {
		return NewWorkDefaults{}, errors.New("resume must not read profile")
	}, DisablePeerAwareness: true})
	for _, tc := range []struct{ slot, kind string }{{"main", "codex"}, {"reviewer", "chimera"}} {
		saved, err := svc.(SlotAgents).GetTaskResumeSessionInSlot(ctx, "task-slots", tc.slot, "")
		if err != nil || saved == nil || saved.AgentKind != tc.kind {
			t.Fatalf("saved %s = %+v, %v", tc.slot, saved, err)
		}
		if err := svc.SpawnAgent(ctx, "task-slots", 0, 0, AgentSpawnOptions{Slot: tc.slot, SessionPolicy: "resume"}); err != nil {
			t.Fatal(err)
		}
		session, err := db.GetAgentSessionInSlot(ctx, "task-slots", tc.slot)
		if err != nil || session.AgentKind != tc.kind {
			t.Fatalf("slot %s = %+v, %v", tc.slot, session, err)
		}
		lines := mt.sentLinesFor(session.TmuxSession)
		if len(lines) != 1 || !strings.Contains(lines[0], "saved-"+tc.kind) {
			t.Fatalf("slot %s launch = %q", tc.slot, lines)
		}
	}
}
