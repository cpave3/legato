package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// The review-pass advert offers the worker's Legato-managed skills that are
// on, beside the agent tools' own, and lists them as managed (LEG-235).
func TestTheReviewPassAdvertOffersTheManagedSkillsThatAreOn(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	dir := filepath.Join(root, "skills")
	for _, name := range []string{"my-review", "turned-off"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		skill := "---\nname: " + name + "\ndescription: Reviews.\n---\n"
		if err := os.WriteFile(filepath.Join(dir, name, "SKILL.md"), []byte(skill), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := storetest.Open(t, filepath.Join(root, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.SetSkillEnabled(ctx, "turned-off", false); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Skills.Dir = dir
	cfg.ReviewPasses.Enabled = true
	cfg.ReviewPasses.Reviewer.Agent = "claude-code"

	advert := reviewPassesAdvert(cfg, db)()
	if advert == nil || !slices.Contains(advert.Skills, "my-review") || !slices.Equal(advert.ManagedSkills, []string{"my-review"}) {
		t.Fatalf("advert %+v; want my-review offered and managed, turned-off left out", advert)
	}
}

// The advert offers the worker's review presets, read live (one saved in
// Settings since start included), and its default (LEG-1077).
func TestTheReviewPassAdvertOffersTheWorkersReviewPresets(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	db, err := storetest.Open(t, filepath.Join(root, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := &config.Config{}
	cfg.ReviewPasses.Enabled = true
	cfg.ReviewPasses.Reviewer.Agent = "claude-code"
	advert := reviewPassesAdvert(cfg, db)

	if err := service.NewReviewPresetCatalog(settingsFor(db)).Save(ctx, config.ReviewPreset{Name: "strict", Extends: "legato-v1", Description: "Every finding blocks"}, "test"); err != nil {
		t.Fatal(err)
	}
	got := advert()
	var names []string
	for _, p := range got.Presets {
		names = append(names, p.Name)
		if p.Digest == "" {
			t.Fatalf("%s advertised with no digest", p.Name)
		}
	}
	if !slices.Equal(names, []string{"legato-v1", "scoped", "scoped+fingerprints", "scoped+groups", "scoped+nits", "strict"}) || got.DefaultPreset != "legato-v1" {
		t.Fatalf("presets %v, default %q", names, got.DefaultPreset)
	}
}
