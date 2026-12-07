package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// knowledgeConfig is a fixed knowledge configuration, as Settings holds it.
type knowledgeConfig config.KnowledgeConfig

func (k knowledgeConfig) Effective(context.Context) (*config.Config, error) {
	cfg := config.Defaults()
	cfg.Knowledge = config.KnowledgeConfig(k)
	return cfg, nil
}

// knowledgeHealthServer serves the knowledge base of k over the database at
// path (a copy of the template made on first use).
func knowledgeHealthServer(t *testing.T, path string, k config.KnowledgeConfig) (*Server, *service.KnowledgeService) {
	t.Helper()
	db, err := storetest.Open(t, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := service.NewKnowledgeService(db, knowledgeConfig(k), service.KnowledgeOptions{DataDir: t.TempDir()})
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	srv.SetKnowledge(svc)
	return srv, svc
}

// knowledgeHealthOf reads the route as JSON values, so null and "" differ.
func knowledgeHealthOf(t *testing.T, srv *Server) map[string]any {
	t.Helper()
	rec := callAs(srv, "secret", http.MethodGet, "/api/knowledge/health", "")
	var got map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("health: %d %s", rec.Code, rec.Body)
	}
	return got
}

var knowledgeScanTime = time.Date(2026, 12, 5, 4, 0, 0, 0, time.UTC)

func obsidian(vault, folder string) config.KnowledgeConfig {
	return config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: vault, Folder: folder}}
}

func TestTheKnowledgeHealthSaysWhyTheBaseCannotBeUsed(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	if err := os.Mkdir(filepath.Join(vault, "legato"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		k      config.KnowledgeConfig
		state  string
		detail bool
	}{
		{"no driver", config.KnowledgeConfig{}, "off", false},
		{"no vault", obsidian("", ""), "vault_not_set", true},
		{"vault missing", obsidian(filepath.Join(vault, "gone"), "legato"), "vault_missing", true},
		{"folder missing", obsidian(vault, "nope"), "root_missing", true},
		{"usable", obsidian(vault, "legato"), "ok", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, _ := knowledgeHealthServer(t, storetest.Path(t), tc.k)
			got := knowledgeHealthOf(t, srv)
			if got["state"] != tc.state {
				t.Fatalf("state = %v, want %s (%v)", got["state"], tc.state, got)
			}
			if (got["detail"] != "") != tc.detail {
				t.Fatalf("detail = %q", got["detail"])
			}
			if got["configured"] != (tc.k.Driver != "") {
				t.Fatalf("configured = %v", got["configured"])
			}
			for _, field := range []string{"driver", "vault", "folder", "root", "detail"} {
				if _, ok := got[field].(string); !ok {
					t.Fatalf("%s = %#v, want a string", field, got[field])
				}
			}
			for _, field := range []string{"last_scan_at", "page_count", "conflicted", "unavailable_since", "error"} {
				if v, ok := got[field]; !ok || v != nil {
					t.Fatalf("%s = %#v before any scan, want null", field, v)
				}
			}
		})
	}
}

func TestTheKnowledgeHealthNamesTheVaultFolderAndRoot(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	if err := os.Mkdir(filepath.Join(vault, "legato"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv, svc := knowledgeHealthServer(t, storetest.Path(t), obsidian(vault, "./legato/"))
	got := knowledgeHealthOf(t, srv)
	if got["driver"] != "obsidian" || got["vault"] != vault || got["folder"] != "legato" || got["root"] != svc.RootKey(context.Background()) {
		t.Fatalf("health = %v", got)
	}
}

// Two Legatos on one data folder answer the same: the scan's facts come
// from the database, not from the process that scanned.
func TestTwoServersOnOneDatabaseReportTheSameKnowledgeScan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()
	root := filepath.Join(vault, "legato")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.md", "b.md", "a (Conflicted copy laptop 202612050400).md", "b (Conflicted copy phone 202612050401).md"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("# page\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path := storetest.Path(t)
	first, scanner := knowledgeHealthServer(t, path, obsidian(vault, "legato"))
	second, _ := knowledgeHealthServer(t, path, obsidian(vault, "legato"))
	if _, err := scanner.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	a, b := knowledgeHealthOf(t, first), knowledgeHealthOf(t, second)
	if a["page_count"] != float64(4) || a["conflicted"] != float64(2) || a["last_scan_at"] == nil || a["unavailable_since"] != nil {
		t.Fatalf("first = %v", a)
	}
	for field, v := range a {
		if b[field] != v {
			t.Fatalf("%s: first %v, second %v", field, v, b[field])
		}
	}
}

func TestTheKnowledgeHealthCarriesWhyARootIsUnavailable(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault := t.TempDir()
	path := storetest.Path(t)
	srv, svc := knowledgeHealthServer(t, path, obsidian(vault, "legato"))
	db, err := store.New(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.MarkKnowledgeScanUnavailable(ctx, svc.RootKey(ctx), knowledgeScanTime, "the folder is gone"); err != nil {
		t.Fatal(err)
	}
	got := knowledgeHealthOf(t, srv)
	if got["state"] != "root_missing" || got["unavailable_since"] == nil || got["error"] != "the folder is gone" || got["page_count"] != nil || got["last_scan_at"] != nil {
		t.Fatalf("health = %v", got)
	}
}
