package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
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
	return knowledgeHealthServerWith(t, path, k, service.KnowledgeOptions{})
}

func knowledgeHealthServerWith(t *testing.T, path string, k config.KnowledgeConfig, opts service.KnowledgeOptions) (*Server, *service.KnowledgeService) {
	t.Helper()
	db, err := storetest.Open(t, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	opts.DataDir = t.TempDir()
	if opts.Ob == nil {
		// No ob, npm or node: the host's are never asked.
		opts.Ob = service.NewObsidianHeadless(service.ObOptions{Path: t.TempDir()})
	}
	svc := service.NewKnowledgeService(db, knowledgeConfig(k), opts)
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
		if !reflect.DeepEqual(b[field], v) {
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

// The sync's state comes from the knowledge_sync row the supervising
// process writes, so every server reports it; Try again is offered for the
// states that wait for it.
func TestTheKnowledgeHealthReportsObsidianSyncAndWhenToOfferTryAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	since := knowledgeScanTime
	synced := since.Add(30 * time.Second)
	cases := []struct {
		name  string
		rec   store.KnowledgeSyncRecord
		retry bool
	}{
		{"synced", store.KnowledgeSyncRecord{State: "synced", Since: &since, PID: 42, LastSyncedAt: &synced}, false},
		{"signing in fails, ob still up", store.KnowledgeSyncRecord{State: "auth_failing", Detail: "ob cannot sign in", Since: &since, PID: 42, AuthFailingSince: &since}, false},
		{"stopped for failing to sign in", store.KnowledgeSyncRecord{State: "auth_failing", Detail: "stopped after 5 minutes of failed sign-in", Since: &since, AuthFailingSince: &since}, true},
		{"not logged in", store.KnowledgeSyncRecord{State: "not_logged_in", Detail: "run ob login on this host", Since: &since}, true},
		{"not set up", store.KnowledgeSyncRecord{State: "not_set_up", Since: &since}, true},
		{"another sync", store.KnowledgeSyncRecord{State: "another_sync", Since: &since}, true},
		{"not installed", store.KnowledgeSyncRecord{State: "not_installed", Since: &since}, true},
		{"restarting", store.KnowledgeSyncRecord{State: "restarting", Since: &since}, false},
		{"stopped", store.KnowledgeSyncRecord{State: "stopped", Detail: "turned off in Settings", Since: &since}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := storetest.Path(t)
			k := obsidian(t.TempDir(), "")
			k.Obsidian.RunSync = true
			first, _ := knowledgeHealthServer(t, path, k)
			second, _ := knowledgeHealthServer(t, path, k)
			db, err := store.New(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			if err := db.PutKnowledgeSync(ctx, tc.rec, nil); err != nil {
				t.Fatal(err)
			}
			got := knowledgeHealthOf(t, first)["sync"].(map[string]any)
			if got["enabled"] != true || got["state"] != tc.rec.State || got["detail"] != tc.rec.Detail || got["retry_offered"] != tc.retry {
				t.Fatalf("sync = %v", got)
			}
			if got["since"] != since.Format(time.RFC3339) {
				t.Fatalf("since = %v", got["since"])
			}
			if (got["last_synced_at"] != nil) != (tc.rec.LastSyncedAt != nil) {
				t.Fatalf("last_synced_at = %v", got["last_synced_at"])
			}
			other := knowledgeHealthOf(t, second)["sync"].(map[string]any)
			for field, v := range got {
				if !reflect.DeepEqual(other[field], v) {
					t.Fatalf("%s: first %v, second %v", field, v, other[field])
				}
			}
		})
	}
}

func TestTheKnowledgeHealthSaysObsidianSyncIsStoppedBeforeItEverRan(t *testing.T) {
	t.Parallel()
	srv, _ := knowledgeHealthServer(t, storetest.Path(t), obsidian(t.TempDir(), ""))
	got := knowledgeHealthOf(t, srv)["sync"].(map[string]any)
	if got["enabled"] != false || got["state"] != "stopped" || got["detail"] != "" || got["since"] != nil || got["last_synced_at"] != nil || got["retry_offered"] != false {
		t.Fatalf("sync = %v", got)
	}
}

// Any server asks for Try again; the process that runs ob acts on it.
func TestTryAgainAsksTheSupervisingProcessToStartObAgain(t *testing.T) {
	t.Parallel()
	path := storetest.Path(t)
	srv, _ := knowledgeHealthServer(t, path, obsidian(t.TempDir(), ""))
	rec := callAs(srv, "secret", http.MethodPost, "/api/knowledge/sync/retry", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
	db, err := store.New(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	row, err := db.KnowledgeSync(context.Background())
	if err != nil || row.RetryRequestedAt == nil {
		t.Fatalf("row %+v, %v", row, err)
	}
}

// LEG-849: the duplicate as stored, the vault as typed, and whether the
// card asks for confirmation, with the installs and vaults it names: read
// from the row, and from the desktop app now while ob runs.
func TestTheKnowledgeHealthReportsAnotherSyncAndWhatTheAppKnows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	since := knowledgeScanTime
	vault := t.TempDir()
	apps := func() ([]obsidianvault.DesktopApp, error) {
		return []obsidianvault.DesktopApp{
			{Install: "native", ConfigDir: "/home/x/.config/obsidian", Vaults: []obsidianvault.KnownVault{{Path: vault}, {Path: "/elsewhere"}}},
			{Install: "flatpak", ConfigDir: "/home/x/.var/app/md.obsidian.Obsidian/config/obsidian", Err: "could not read the app's known vaults"},
		}, nil
	}
	known := []any{
		map[string]any{"kind": "native", "path": vault, "unresolvable": false, "error": ""},
		map[string]any{"kind": "flatpak", "path": "/home/x/.var/app/md.obsidian.Obsidian/config/obsidian", "unresolvable": false, "error": "could not read the app's known vaults"},
	}
	cases := []struct {
		name      string
		rec       store.KnowledgeSyncRecord
		confirmed string
		dup       any
		asks      bool
		known     []any
	}{
		{"another sync", store.KnowledgeSyncRecord{State: "another_sync", Since: &since, Duplicate: &store.KnowledgeSyncDuplicate{Kind: "snap", Path: "/v", DetectedAt: since}}, "",
			map[string]any{"kind": "snap", "path": "/v", "detected_at": "2026-12-05T04:00:00Z"}, false, []any{}},
		{"waiting for confirmation", store.KnowledgeSyncRecord{State: "needs_confirmation", Since: &since}, "", nil, true, known},
		{"running, the app knows the vault", store.KnowledgeSyncRecord{State: "running", Since: &since, PID: 42}, "", nil, true, known},
		{"running, confirmed", store.KnowledgeSyncRecord{State: "running", Since: &since, PID: 42}, vault + "/", nil, false, []any{}},
		{"stopped", store.KnowledgeSyncRecord{State: "stopped", Since: &since}, "", nil, false, []any{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := storetest.Path(t)
			k := obsidian(vault, "")
			k.Obsidian.RunSync = true
			k.Obsidian.DesktopConfirmed = tc.confirmed
			srv, _ := knowledgeHealthServerWith(t, path, k, service.KnowledgeOptions{DesktopApps: apps})
			db, err := store.New(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			if err := db.PutKnowledgeSync(ctx, tc.rec, nil); err != nil {
				t.Fatal(err)
			}
			got := knowledgeHealthOf(t, srv)["sync"].(map[string]any)
			if got["vault"] != vault || !reflect.DeepEqual(got["duplicate"], tc.dup) || got["needs_confirmation"] != tc.asks || !reflect.DeepEqual(got["known"], tc.known) {
				t.Fatalf("sync = %v", got)
			}
		})
	}
}
