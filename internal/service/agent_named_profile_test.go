package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/storetest"
)

// A spawn that names a usage profile (an eval's profile variant, LEG-918)
// takes that profile's tool and tier, not the active profile's, and its
// usage is recorded under it.
func TestASpawnNamingAUsageProfileTakesThatProfileNotTheActiveOne(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	ctx := context.Background()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTask(t, db, "task-variant")
	createTask(t, db, "task-unknown")
	codex := hooks.NewCodexAdapter("legato")
	codex.SetTiers(map[string][]string{"deep": {"--model", "deep-model"}})
	claude := hooks.NewClaudeCodeAdapter("legato")
	mt := newMockTmux()
	svc := NewAgentService(db, mt, t.TempDir(), AgentServiceOptions{Adapter: claude, Adapters: map[string]AIToolAdapter{"codex": codex, "claude-code": claude}, DisablePeerAwareness: true,
		NewWorkDefaults: func(context.Context, string) (NewWorkDefaults, error) {
			return NewWorkDefaults{Agent: "claude-code", Profile: "Primary"}, nil
		},
		UsageProfile: func(_ context.Context, name string) (NewWorkDefaults, error) {
			if name != "Fallback" {
				return NewWorkDefaults{}, errors.New("no such profile")
			}
			return NewWorkDefaults{Agent: "codex", Tier: "deep", Profile: "Fallback"}, nil
		},
	})
	if err := svc.SpawnAgent(ctx, "task-variant", 0, 0, AgentSpawnOptions{UsageProfile: "Fallback"}); err != nil {
		t.Fatal(err)
	}
	lines := mt.sentLinesFor("legato-task-variant")
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "codex ") || !strings.Contains(lines[0], "deep-model") {
		t.Fatalf("launch = %q", lines)
	}
	session, err := db.GetAgentSessionByTaskID(ctx, "task-variant")
	if err != nil {
		t.Fatal(err)
	}
	ex, err := db.GetExecution(ctx, session.ExecutionID)
	if err != nil || ex.AgentKind != "codex" || ex.LaunchTier == nil || *ex.LaunchTier != "deep" {
		t.Fatalf("execution = %+v, %v", ex, err)
	}
	spans, err := db.UsageSpans(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, span := range spans {
		if span.ExecutionID == session.ExecutionID {
			found = true
			if span.Profile != "Fallback" {
				t.Fatalf("span profile = %q", span.Profile)
			}
		}
	}
	if !found {
		t.Fatal("no usage span")
	}

	if err := svc.SpawnAgent(ctx, "task-unknown", 0, 0, AgentSpawnOptions{UsageProfile: "Gone"}); err == nil || !strings.Contains(err.Error(), "Gone") {
		t.Fatalf("unknown profile: err = %v", err)
	}
	if mt.sessionAlive("legato-task-unknown") {
		t.Fatal("launched with an unknown profile")
	}
}
