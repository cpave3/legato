package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// profileAccountFixture is an agent service whose usage profile says
// {agent: claude-code, account: work}, with a signed-in work account.
type profileAccountFixture struct {
	db      *store.Store
	mt      *mockTmux
	svc     AgentService
	work    config.ClaudeAccount
	profile NewWorkDefaults
}

func newProfileAccountFixture(t *testing.T) *profileAccountFixture {
	t.Helper()
	for _, key := range namedAccountAuthVars {
		t.Setenv(key, "")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	dir := filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeAccountLogin(t, dir, time.Now().Add(time.Hour).UnixMilli())
	f := &profileAccountFixture{db: db, mt: newMockTmux(), work: config.ClaudeAccount{Name: "work", Label: "Work", ConfigDir: dir},
		profile: NewWorkDefaults{Agent: "claude-code", Account: "work"}}
	claude := hooks.NewClaudeCodeAdapter("legato")
	codex := hooks.NewCodexAdapter("legato")
	f.svc = NewAgentService(db, f.mt, t.TempDir(), AgentServiceOptions{Adapter: claude, Adapters: map[string]AIToolAdapter{"codex": codex, "claude-code": claude},
		ClaudeAccounts: []config.ClaudeAccount{f.work}, DisablePeerAwareness: true,
		NewWorkDefaults: func(context.Context, string) (NewWorkDefaults, error) { return f.profile, nil }})
	return f
}

// account spawns a task with opt and returns the account its execution
// launched with ("" for the default login, "-" for no Claude identity).
func (f *profileAccountFixture) account(t *testing.T, taskID string, opt AgentSpawnOptions) string {
	t.Helper()
	createTask(t, f.db, taskID)
	opt.Unsandboxed = true
	if err := f.svc.SpawnAgent(context.Background(), taskID, 0, 0, opt); err != nil {
		t.Fatalf("SpawnAgent(%+v) = %v", opt, err)
	}
	identity, err := f.db.ExecutionAccount(context.Background(), f.mt.envVarsFor("legato-" + taskID)["LEGATO_EXECUTION_ID"])
	if err != nil {
		t.Fatal(err)
	}
	if identity == nil {
		return "-"
	}
	return identity.Account
}

// LEG-715: naming the profile's own tool, without an account, keeps the
// profile's account; only an explicit account (default included) changes it.
func TestSpawnKeepsTheProfileAccountWhenItsToolIsNamed(t *testing.T) {
	for i, tc := range []struct {
		name    string
		profile NewWorkDefaults
		opt     AgentSpawnOptions
		want    string
	}{
		{"no tool named", NewWorkDefaults{Agent: "claude-code", Account: "work"}, AgentSpawnOptions{}, "work"},
		{"the profile's tool named", NewWorkDefaults{Agent: "claude-code", Account: "work"}, AgentSpawnOptions{AgentKind: "claude-code"}, "work"},
		{"the profile's tool and a fresh session", NewWorkDefaults{Agent: "claude-code", Account: "work"}, AgentSpawnOptions{AgentKind: "claude-code", SessionPolicy: "new"}, "work"},
		{"explicit default", NewWorkDefaults{Agent: "claude-code", Account: "work"}, AgentSpawnOptions{AgentKind: "claude-code", Account: "default"}, ""},
		{"explicit default without a tool", NewWorkDefaults{Agent: "claude-code", Account: "work"}, AgentSpawnOptions{Account: "default"}, ""},
		{"explicit account", NewWorkDefaults{Agent: "claude-code", Account: "default"}, AgentSpawnOptions{AgentKind: "claude-code", Account: "work"}, "work"},
		{"a profile of another tool", NewWorkDefaults{Agent: "codex"}, AgentSpawnOptions{AgentKind: "claude-code"}, ""},
		{"a profile without an account", NewWorkDefaults{Agent: "claude-code"}, AgentSpawnOptions{AgentKind: "claude-code"}, ""},
		{"another tool named", NewWorkDefaults{Agent: "claude-code", Account: "work"}, AgentSpawnOptions{AgentKind: "codex"}, "-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProfileAccountFixture(t)
			f.profile = tc.profile
			if got := f.account(t, fmt.Sprintf("profile-%d", i), tc.opt); got != tc.want {
				t.Fatalf("account = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNewWorkDefaultsAccountFor(t *testing.T) {
	t.Parallel()
	d := NewWorkDefaults{Agent: "claude-code", Account: "work"}
	if got := d.AccountFor("claude-code"); got != "work" {
		t.Fatalf("same tool = %q", got)
	}
	if got := d.AccountFor("codex"); got != "" {
		t.Fatalf("other tool = %q", got)
	}
}
