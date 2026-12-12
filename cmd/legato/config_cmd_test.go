package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/storetest"
)

// configCmdInstance is an instance whose file pins icons and whose database
// keeps agents.reviews.
func configCmdInstance(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legato.db")
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte("db:\n  path: "+dbPath+"\nicons: nerdfonts\n"), 0o600)
	t.Setenv("LEGATO_CONFIG", cfgPath)
	db, err := storetest.Open(t, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	db.SetSetting(context.Background(), "agents.reviews", json.RawMessage(`false`), "web")
	db.Close()
}

func TestConfigShowPrintsTheEffectiveSettings(t *testing.T) {
	configCmdInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"config", "show"}) })
	for _, want := range []string{"agents.reviews: false\n", "icons: nerdfonts\n", "agents.peer_awareness: true\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "  (default)") || strings.Contains(out, "  (set here)") || strings.Contains(out, "  (built in)") {
		t.Errorf("sources shown without --sources:\n%s", out)
	}
}

func TestConfigShowSourcesSaysWhereEachComesFrom(t *testing.T) {
	configCmdInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"config", "show", "--sources"}) })
	for _, want := range []string{"agents.reviews: false  (set here)", "icons: nerdfonts  (config.yaml, pinned)", "agents.peer_awareness: true  (default)"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestConfigShowJSON(t *testing.T) {
	configCmdInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"config", "show", "--json"}) })
	var envelope struct {
		Data struct {
			Settings []struct {
				Key    string `json:"key"`
				Source string `json:"source"`
			} `json:"settings"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil || len(envelope.Data.Settings) != len(config.Settings()) {
		t.Fatalf("output = %s, %v", out, err)
	}
}

func TestConfigExportWritesTheDatabasesSettingsAsYAML(t *testing.T) {
	configCmdInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"config", "export"}) })
	if !strings.Contains(out, "reviews: false") || strings.Contains(out, "icons") {
		t.Fatalf("export:\n%s", out)
	}
	pinned := captureStdout(t, func() int { return runCLI([]string{"config", "export", "--pinned"}) })
	if !strings.Contains(pinned, "icons: nerdfonts") {
		t.Fatalf("export --pinned:\n%s", pinned)
	}
}

func TestConfigImportProposesOneChangeSet(t *testing.T) {
	configCmdInstance(t)
	file := filepath.Join(t.TempDir(), "settings.yaml")
	os.WriteFile(file, []byte("agents:\n  peer_awareness: false\ndata_dir: /elsewhere\n"), 0o600)
	out := captureStdout(t, func() int { return runCLI([]string{"config", "import", file}) })
	if !strings.Contains(out, "1 changes wait for your approval") || !strings.Contains(out, "Left out, since they live only in config.yaml: data_dir") {
		t.Fatalf("output:\n%s", out)
	}
}

// Plain `config show --sources` is read by people and scripts: the
// registry's labels and layout fields never change it.
func TestConfigShowSourcesOutputIsUnchanged(t *testing.T) {
	configCmdInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"config", "show", "--sources"}) })
	out = strings.ReplaceAll(out, os.Getenv("HOME"), "~")
	golden := filepath.Join("testdata", "config_show_sources.golden")
	if os.Getenv("LEGATO_UPDATE_GOLDEN") != "" {
		os.MkdirAll("testdata", 0o755)
		os.WriteFile(golden, []byte(out), 0o644)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (record it with LEGATO_UPDATE_GOLDEN=1)", err)
	}
	if out != string(want) {
		t.Fatalf("config show --sources changed:\n%s", out)
	}
}

// configLookupInstance is configCmdInstance with a usage profile kept in
// the database and a secret in config.yaml.
func configLookupInstance(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legato.db")
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte("db:\n  path: "+dbPath+"\nicons: nerdfonts\njira:\n  api_token: sk-SENTINEL\nreview_passes:\n  reviewer:\n    agent: chimera\n"), 0o600)
	t.Setenv("LEGATO_CONFIG", cfgPath)
	db, err := storetest.Open(t, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	db.SetSettingEntry(context.Background(), "usage.profiles", "Economy", json.RawMessage(`{"agent":"codex","reviewer":{"agent":"codex"}}`), "web")
	// The policy has committed the Economy profile.
	db.SaveUsageProfile(context.Background(), `{"profile":{"name":"Economy","agent":"codex","reviewer":{"agent":"codex"}}}`, nil)
	db.Close()
}

func TestConfigShowListsEntriesWithoutSecrets(t *testing.T) {
	configLookupInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"config", "show", "--sources"}) })
	if !strings.Contains(out, `usage.profiles/Economy: {"agent":"codex","reviewer":{"agent":"codex"}}  (set here)`) {
		t.Fatalf("output lacks the profile:\n%s", out)
	}
	jsonOut := captureStdout(t, func() int { return runCLI([]string{"config", "show", "--json"}) })
	if !strings.Contains(jsonOut, `"lists"`) {
		t.Fatalf("JSON lacks lists:\n%s", jsonOut)
	}
	if strings.Contains(out+jsonOut, "sk-SENTINEL") {
		t.Fatal("config show printed a secret")
	}
}

func TestConfigSearchGetAndExplain(t *testing.T) {
	configLookupInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"config", "search", "reviewer", "--json"}) })
	var search struct {
		Data struct {
			Hits []struct {
				Ref      string `json:"ref"`
				Source   string `json:"source"`
				FileLine int    `json:"file_line"`
				Docs     string `json:"docs"`
			} `json:"hits"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &search); err != nil || len(search.Data.Hits) == 0 {
		t.Fatalf("search: %s, %v", out, err)
	}
	first := search.Data.Hits[0]
	if first.Ref != "review_passes.reviewer.agent" || first.Source != "config.yaml" || first.FileLine != 8 || !strings.Contains(first.Docs, "#review-passes") {
		t.Fatalf("first hit %+v", first)
	}
	get := captureStdout(t, func() int { return runCLI([]string{"config", "get", "usage.profiles/Economy.reviewer.agent"}) })
	if !strings.Contains(get, `usage.profiles/Economy.reviewer.agent = "codex"`) {
		t.Fatalf("get:\n%s", get)
	}
	explain := captureStdout(t, func() int {
		return runCLI([]string{"config", "explain", "review_passes.reviewer", "--repo", "cpave3/legato"})
	})
	if !strings.Contains(explain, "review_passes.reviewer for") || !strings.Contains(explain, "[WON] The usage profile's reviewer: codex") || !strings.Contains(explain, "[not used] review_passes.reviewer: chimera") {
		t.Fatalf("explain:\n%s", explain)
	}
	if strings.Contains(out+get+explain, "sk-SENTINEL") {
		t.Fatal("a secret showed")
	}
}

func TestConfigSetProposesAChangeSetAtTheSettingsClass(t *testing.T) {
	configLookupInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"config", "set", "agents.sandbox.enabled", "true"}) })
	if !strings.Contains(out, "class risky") || !strings.Contains(out, "waits for your approval") {
		t.Fatalf("set:\n%s", out)
	}
	pinned := captureStdout(t, func() int { return runCLI([]string{"config", "set", "review_passes.reviewer.agent", "codex"}) })
	if !strings.Contains(pinned, "config.yaml pins this") {
		t.Fatalf("set of a pinned key:\n%s", pinned)
	}
}

// The calls a settings change plans are classed by the setting's own
// class, as every change set's are.
func TestPlannedSettingCallsTakeTheSettingsClass(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"/api/config/settings/agents.reviews":         "change",
		"/api/config/settings/agents.sandbox.enabled": "risky",
		"/api/config/lists/usage.profiles/Economy":    "change",
		"/api/config/lists/credentials/github":        "risky",
	} {
		if class, _ := classifyCall("PUT", path, []byte(`{"value":{}}`)); class != want {
			t.Errorf("PUT %s is %s, want %s", path, class, want)
		}
	}
	for _, path := range []string{"/api/config/search?q=x", "/api/config/describe?ref=x", "/api/config/explain?key=x"} {
		if class, _ := classifyCall("GET", path, nil); class != "read" {
			t.Errorf("GET %s is %s, want read", path, class)
		}
	}
	if class, _ := classifyCall("POST", "/api/config/check", []byte(`{}`)); class != "read" {
		t.Errorf("POST /api/config/check is %s, want read", class)
	}
}
