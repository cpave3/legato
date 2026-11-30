package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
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

type provisionedAgents struct {
	service.AgentService
	provisioner *service.CloneProvisioner
}

func (a *provisionedAgents) SetCloneProvisioner(p *service.CloneProvisioner) { a.provisioner = p }

// Clones are provisioned from the repository's primary_dir, once the setting
// is on, read as it is now.
func TestAgentsProvisionClonesFromEachRepositorysMainCheckout(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	checkout := t.TempDir()
	cfg := &config.Config{Repositories: []config.RepositoryConfig{{Name: "Widget", Repo: "acme/widget", PrimaryDir: checkout}}}
	agents := &provisionedAgents{}

	giveAgentsProvisioning(agents, newCloneProvisioner(cfg, db, newRepositoryPresetService(cfg, db, nil)))

	if agents.provisioner == nil || agents.provisioner.PrimaryDir("acme/widget") != checkout {
		t.Fatal("the agents were not told the main checkout of acme/widget")
	}
	ctx := context.Background()
	if mode := agents.provisioner.Mode(ctx, "acme/widget"); mode != config.ProvisionOff {
		t.Fatalf("mode %q before it is turned on", mode)
	}
	if err := settingsFor(db).SetEntry(ctx, "agents.provision", "acme/widget", []byte(`{"mode":"strict"}`), "test"); err != nil {
		t.Fatal(err)
	}
	if mode := agents.provisioner.Mode(ctx, "acme/widget"); mode != config.ProvisionStrict {
		t.Fatalf("mode %q once it is", mode)
	}
}
