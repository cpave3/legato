package service

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
)

// A hand edit of config.yaml applies without a restart; an invalid one
// changes nothing, and Attention names the error.
func TestAnEditOfConfigYamlAppliesOrIsRefusedWithAnAttentionItem(t *testing.T) {
	settings, db := newSettingsFixture(t, "")
	ctx := context.Background()
	ApplyWorkspaceChanges(settings, db, nil)
	path := config.ResolveConfigPath()
	changed := 0
	w := ConfigFileWatcher{Settings: settings, Path: path, Changed: func() { changed++ }}
	attention := NewSettingsAttentionAdapter(settings, nil)

	if err := os.WriteFile(path, []byte("workspaces:\n  - name: infra\n    color: \"#2DD4BF\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Check(ctx)
	workspaces, err := db.ListWorkspaces(ctx)
	if err != nil || len(workspaces) != 1 || workspaces[0].Name != "infra" {
		t.Fatalf("workspaces after a valid edit = %+v, %v", workspaces, err)
	}
	if items, _ := attention.Snapshot(ctx); len(items) != 0 {
		t.Fatalf("attention after a valid edit = %+v", items)
	}

	if err := os.WriteFile(path, []byte("workspaces: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if effects := w.Check(ctx); effects != nil {
		t.Fatalf("an invalid file applied %+v", effects)
	}
	items, err := attention.Snapshot(ctx)
	if err != nil || len(items) != 1 || items[0].SignalKind != AttentionSignalSettingsFileInvalid || !strings.Contains(items[0].Detail, "yaml") {
		t.Fatalf("attention after an invalid edit = %+v, %v", items, err)
	}
	if changed != 2 {
		t.Fatalf("told of %d changes", changed)
	}

	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Check(ctx)
	if items, _ := attention.Snapshot(ctx); len(items) != 0 {
		t.Fatalf("attention once fixed = %+v", items)
	}
}

// propose_config_edit restarts only when a key it edits needs it.
func TestAConfigEditNeedsARestartOnlyForKeysReadAtStart(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		keys []string
		want string
	}{
		{[]string{"credentials[name=github].policy[0].operation"}, ""},
		{[]string{"workspaces[+]"}, ""},
		{[]string{"agents.reviews", "web.tint"}, "agents.reviews"},
		{[]string{"web.tint"}, ""},
		{[]string{"something.unknown"}, "something.unknown"},
		{[]string{"credentials[name=jira].profile"}, "credentials[name=jira].profile"},
	} {
		var edits []ConfigEdit
		for _, k := range c.keys {
			edits = append(edits, ConfigEdit{Key: k, Value: 1})
		}
		if got := strings.Join(ConfigEditNeedsRestart(edits), ","); got != c.want {
			t.Errorf("%v: %q, want %q", c.keys, got, c.want)
		}
	}
}

// A load error is kept without the values it quotes: one may be a secret
// typed into the file.
func TestAConfigYamlLoadErrorKeepsNoValue(t *testing.T) {
	t.Parallel()
	got := withoutQuotedValues("yaml: unmarshal errors:\n  line 3: cannot unmarshal !!str `sk-live-123` into bool; credentials \"jira\": no profile \"x\"")
	if strings.Contains(got, "sk-live") || strings.Contains(got, "jira") || !strings.Contains(got, "line 3") {
		t.Fatalf("problem = %q", got)
	}
}
