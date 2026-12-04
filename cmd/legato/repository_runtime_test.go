package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

func TestJobClonesAreKeptIdleAsConfigured(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		keepIdle string
		want     time.Duration
	}{{"", 7 * 24 * time.Hour}, {"2d", 48 * time.Hour}, {"0", service.KeepIdleForever}} {
		cfg := &config.Config{RepositoryCache: config.RepositoryCacheConfig{KeepIdle: tc.keepIdle}}
		if got := jobCloneKeepIdle(cfg); got != tc.want {
			t.Errorf("keep_idle %q = %v, want %v", tc.keepIdle, got, tc.want)
		}
	}
}

func TestTheRepositoriesCopiedAtTheStartAreTheGitHubOnesOffered(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := &config.Config{Repositories: []config.RepositoryConfig{
		{Name: "Legato", Repo: "cpave3/legato"},
		{Name: "Notes", PrimaryDir: t.TempDir()},
		{Name: "Chimera", Repo: "cpave3/chimera"},
	}}
	got := offeredRepositories(context.Background(), newRepositoryPresetService(cfg, db, nil))
	if strings.Join(got, ",") != "cpave3/legato,cpave3/chimera" {
		t.Fatalf("copied %v", got)
	}
}

type cloneHookAgents struct {
	service.AgentService
	hooks *service.CloneHooks
}

func (a *cloneHookAgents) SetCloneHooks(h *service.CloneHooks) { a.hooks = h }

// A repository's clone hook is read from the settings as they are when a
// clone is made, so one saved in the web UI applies to the next agent.
func TestAgentsRunTheCloneHooksTheSettingsHaveNow(t *testing.T) {
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := &config.Config{DataDir: t.TempDir()}
	agents := &cloneHookAgents{}

	hooks := cloneHooksFor(cfg, db)
	giveAgentsCloneHooks(agents, hooks)
	if agents.hooks != hooks || cloneHooksFor(cfg, db) != hooks {
		t.Fatal("the agents were not given this database's clone hooks")
	}

	ctx := context.Background()
	id, err := db.CreateJobClone(ctx, store.JobClone{ExecutionID: "ex-1", TaskID: "task-1", Repo: "acme/widget", Path: t.TempDir(), CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if view, err := hooks.View(ctx, id); err != nil || view.Configured {
		t.Fatalf("before the setting: %+v, %v", view, err)
	}
	if err := settingsFor(db).SetEntry(ctx, "agents.clone_hooks", "acme/widget", json.RawMessage(`{"run": "true", "on_failure": "refuse"}`), "web"); err != nil {
		t.Fatal(err)
	}
	if view, err := hooks.View(ctx, id); err != nil || !view.Configured || view.OnFailure != config.CloneHookRefuse {
		t.Fatalf("after the setting: %+v, %v", view, err)
	}
}
