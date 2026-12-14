package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// A worker's review engine opens each loop with the preset the catalog
// resolves at that moment: config.yaml's presets and default, with the
// database's saved ones.
func TestTheReviewEngineOpensLoopsWithTheCatalogsPreset(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.yaml")
	if err := os.WriteFile(configPath, []byte(`review_passes:
  preset: strict
  presets:
    - name: strict
      extends: legato-v1
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_CONFIG", configPath)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	db, err := storetest.Open(t, filepath.Join(root, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	opts := workerReviewPassOptions(cfg, db, service.ReviewPassOptions{})
	if opts.Presets == nil {
		t.Fatal("no preset resolver")
	}
	got, err := opts.Presets(context.Background(), "")
	if err != nil || got.Name != "strict" {
		t.Fatalf("the default = %q, %v; want strict", got.Name, err)
	}
}
