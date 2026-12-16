package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

func settingsServer(t *testing.T, file string) *Server {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(file), 0o600)
	t.Setenv("LEGATO_CONFIG", filepath.Join(dir, "config.yaml"))
	db, err := storetest.Open(t, filepath.Join(dir, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	srv.SetSettingsService(service.NewSettingsService(db, nil))
	return srv
}

type listedSettings struct {
	Settings []service.SettingValue `json:"settings"`
}

func findSetting(t *testing.T, srv *Server, key string) service.SettingValue {
	t.Helper()
	rec := callUpdates(srv, http.MethodGet, "/api/config/settings", "")
	var got listedSettings
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("GET: %d %s", rec.Code, rec.Body)
	}
	for _, s := range got.Settings {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("%s not listed", key)
	return service.SettingValue{}
}

func TestSettingsAreListedWithTheirSource(t *testing.T) {
	srv := settingsServer(t, "icons: nerdfonts\n")
	if got := findSetting(t, srv, "icons"); got.Source != service.SettingFromFile || !got.Pinned || got.Value != "nerdfonts" {
		t.Fatalf("icons = %+v", got)
	}
	if got := findSetting(t, srv, "agents.reviews"); got.Source != service.SettingFromDefault || got.Class != "change" || got.Mode != "restart" {
		t.Fatalf("agents.reviews = %+v", got)
	}
}

// Each setting is served with its home in Settings, its help (and the old
// description beside it) and its unit.
func TestSettingsAreListedWithTheirSectionGroupHelpAndUnit(t *testing.T) {
	srv := settingsServer(t, "")
	rec := callUpdates(srv, http.MethodGet, "/api/config/settings", "")
	var got struct {
		Settings []map[string]any `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, s := range got.Settings {
		if s["key"] != "swarm.brief_kickoff_delay_ms" {
			continue
		}
		if s["section"] != "swarms" || s["group"] != "Advanced" || s["unit"] != "ms" {
			t.Fatalf("kickoff delay = %v", s)
		}
		return
	}
	t.Fatal("swarm.brief_kickoff_delay_ms not listed")
}

// The file-only settings come with their values, to show read-only.
func TestFileOnlySettingsAreListedWithTheirValues(t *testing.T) {
	srv := settingsServer(t, "web:\n  port: \"4080\"\n")
	rec := callUpdates(srv, http.MethodGet, "/api/config/settings", "")
	var got struct {
		Values map[string]string `json:"file_only_values"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Values["web.port"] != "4080" {
		t.Fatalf("file_only_values = %v, %v", got.Values, err)
	}
}

func TestASettingIsSetAndReset(t *testing.T) {
	srv := settingsServer(t, "")
	rec := callUpdates(srv, http.MethodPut, "/api/config/settings/agents.reviews", `{"value": false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	if got := findSetting(t, srv, "agents.reviews"); got.Source != service.SettingFromDatabase || got.Value != false {
		t.Fatalf("after PUT = %+v", got)
	}
	if rec := callUpdates(srv, http.MethodDelete, "/api/config/settings/agents.reviews", ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE: %d %s", rec.Code, rec.Body)
	}
	if got := findSetting(t, srv, "agents.reviews"); got.Source != service.SettingFromDefault {
		t.Fatalf("after DELETE = %+v", got)
	}
}

func TestASettingChangeIsRefusedWithItsReason(t *testing.T) {
	srv := settingsServer(t, "icons: unicode\n")
	for path, want := range map[string]int{
		"/api/config/settings/icons":        http.StatusConflict,   // pinned
		"/api/config/settings/theme.colour": http.StatusNotFound,   // not a setting
		"/api/config/settings/updates.mode": http.StatusBadRequest, // not a mode
	} {
		rec := callUpdates(srv, http.MethodPut, path, `{"value": "sometimes"}`)
		if rec.Code != want {
			t.Errorf("PUT %s: %d %s, want %d", path, rec.Code, rec.Body, want)
		}
	}
	rec := callUpdates(srv, http.MethodPut, "/api/config/settings/icons", `{"value": "nerdfonts"}`)
	if !strings.Contains(rec.Body.String(), "config.yaml") {
		t.Errorf("a pinned refusal does not say where to change it: %s", rec.Body)
	}
	_ = context.Background()
}

func TestListEntriesAreAddedAndRemovedButNotTheFiles(t *testing.T) {
	srv := settingsServer(t, "workspaces:\n  - name: Work\n")
	if rec := callUpdates(srv, http.MethodPut, "/api/config/lists/workspaces/Home", `{"value": {"color": "#00ff00"}}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	if rec := callUpdates(srv, http.MethodPut, "/api/config/lists/workspaces/work", `{"value": {}}`); rec.Code != http.StatusConflict {
		t.Fatalf("PUT a name the file has: %d %s", rec.Code, rec.Body)
	}
	rec := callUpdates(srv, http.MethodGet, "/api/config/lists", "")
	var got struct {
		Lists []service.SettingList `json:"lists"`
	}
	json.Unmarshal(rec.Body.Bytes(), &got)
	var names []string
	for _, l := range got.Lists {
		if l.Key == "workspaces" {
			for _, e := range l.Entries {
				names = append(names, e.Name+":"+e.Source)
			}
		}
	}
	if strings.Join(names, ",") != "Work:config.yaml,Home:database" {
		t.Fatalf("workspaces = %v", names)
	}
	if rec := callUpdates(srv, http.MethodDelete, "/api/config/lists/workspaces/Home", ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE: %d %s", rec.Code, rec.Body)
	}
	if rec := callUpdates(srv, http.MethodDelete, "/api/config/lists/workspaces/Home", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE again: %d", rec.Code)
	}
}

func TestSettingsExportDownloadsYAML(t *testing.T) {
	srv := settingsServer(t, "icons: nerdfonts\n")
	callUpdates(srv, http.MethodPut, "/api/config/settings/agents.reviews", `{"value": false}`)
	rec := callUpdates(srv, http.MethodGet, "/api/config/export", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "reviews: false") || strings.Contains(rec.Body.String(), "icons") {
		t.Fatalf("export: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "legato-settings.yaml") {
		t.Fatalf("headers = %v", rec.Header())
	}
	if rec := callUpdates(srv, http.MethodGet, "/api/config/export?pinned=1", ""); !strings.Contains(rec.Body.String(), "icons: nerdfonts") {
		t.Fatalf("pinned export: %s", rec.Body)
	}
}

func TestAnOwnRuleOfTheReeveIsRefusedWithNoDeviceToSign(t *testing.T) {
	srv := settingsServer(t, "")
	rec := callUpdates(srv, http.MethodPut, "/api/config/settings/reeve.levels.risky", `{"value": "approve"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "signed approval") {
		t.Fatalf("PUT an own rule: %d %s", rec.Code, rec.Body)
	}
}

// Undo is a PUT of the started value, or a DELETE when the setting started
// from its default; either way it no longer waits for a restart.
func TestUndoingAWaitingChangeThroughTheAPI(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.yaml"), nil, 0o600)
	t.Setenv("LEGATO_CONFIG", filepath.Join(dir, "config.yaml"))
	db, err := storetest.Open(t, filepath.Join(dir, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	settings := service.NewSettingsService(db, nil)
	settings.Set(ctx, "jira.sync_interval_seconds", json.RawMessage(`90`), "web")
	settings.MarkStarted(ctx)
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	srv.SetSettingsService(settings)

	callUpdates(srv, http.MethodPut, "/api/config/settings/jira.sync_interval_seconds", `{"value": 120}`)
	callUpdates(srv, http.MethodPut, "/api/config/settings/swarm.max_concurrent_agents", `{"value": 6}`)
	var raw struct {
		Settings []map[string]any `json:"settings"`
	}
	json.Unmarshal(callUpdates(srv, http.MethodGet, "/api/config/settings", "").Body.Bytes(), &raw)
	started := map[string]any{}
	for _, s := range raw.Settings {
		if v, ok := s["started_value"]; ok {
			started[s["key"].(string)] = v
		}
		if s["pending_restart"] == true && s["key"] != "jira.sync_interval_seconds" && s["key"] != "swarm.max_concurrent_agents" {
			t.Errorf("%s waits", s["key"])
		}
	}
	if len(started) != 2 || started["jira.sync_interval_seconds"] != float64(90) {
		t.Fatalf("started values = %v, want the two waiting settings only", started)
	}

	if rec := callUpdates(srv, http.MethodPut, "/api/config/settings/jira.sync_interval_seconds", `{"value": 90}`); rec.Code != http.StatusOK {
		t.Fatalf("undo by PUT: %d %s", rec.Code, rec.Body)
	}
	if rec := callUpdates(srv, http.MethodDelete, "/api/config/settings/swarm.max_concurrent_agents", ""); rec.Code != http.StatusOK {
		t.Fatalf("undo by DELETE: %d %s", rec.Code, rec.Body)
	}
	for _, key := range []string{"jira.sync_interval_seconds", "swarm.max_concurrent_agents"} {
		if got := findSetting(t, srv, key); got.PendingRestart {
			t.Errorf("%s still waits after Undo", key)
		}
	}
}

// A setting's save says what it did, as a list's does.
func TestASettingsSaveSaysWhenItApplies(t *testing.T) {
	srv := settingsServer(t, "")
	rec := callUpdates(srv, http.MethodPut, "/api/config/settings/agents.reviews", `{"value": false}`)
	var got struct {
		Key     string                  `json:"key"`
		Effects []service.SettingEffect `json:"effects"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Key != "agents.reviews" {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	if len(got.Effects) != 1 || got.Effects[0].Applies != service.AppliesRestart {
		t.Fatalf("effects = %+v", got.Effects)
	}
	rec = callUpdates(srv, http.MethodPut, "/api/config/settings/web.tint", `{"value": "teal"}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != http.StatusOK || len(got.Effects) != 1 || got.Effects[0].Applies != service.AppliesNow {
		t.Fatalf("a live setting: %d %s", rec.Code, rec.Body)
	}
}
