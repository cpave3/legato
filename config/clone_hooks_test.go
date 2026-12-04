package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestARepositoryHasNoCloneHookUnlessOneNamesIt(t *testing.T) {
	cfg, err := LoadBytes([]byte("{}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Agents.CloneHook("acme/widget"); ok {
		t.Error("with no setting a repository has a hook")
	}

	cfg, err = LoadBytes([]byte(`
agents:
  clone_hooks:
    - repo: github.com/Acme/Widget
      run: |
        cp ~/env "$LEGATO_HOOK_OUT/.env"
    - {repo: acme/strict, run: "true", on_failure: refuse}
`))
	if err != nil {
		t.Fatal(err)
	}
	for repo, want := range map[string]string{
		"acme/widget":                    CloneHookWarn,
		"git@github.com:acme/widget.git": CloneHookWarn,
		"ACME/strict":                    CloneHookRefuse,
	} {
		hook, ok := cfg.Agents.CloneHook(repo)
		if !ok || hook.OnFailure != want {
			t.Errorf("%q: %+v, %v; want on_failure %q", repo, hook, ok, want)
		}
	}
	if hook, _ := cfg.Agents.CloneHook("acme/widget"); !strings.Contains(hook.Run, "LEGATO_HOOK_OUT") {
		t.Errorf("run = %q", hook.Run)
	}
	for _, repo := range []string{"acme/other", "gitlab.com/acme/widget", "", "acme/*"} {
		if _, ok := cfg.Agents.CloneHook(repo); ok {
			t.Errorf("%q has a hook", repo)
		}
	}
}

func TestCloneHooksAreChecked(t *testing.T) {
	for name, body := range map[string]string{
		"no script":           "- {repo: a/b}",
		"a blank script":      "- {repo: a/b, run: '  '}",
		"a bad on_failure":    "- {repo: a/b, run: 'true', on_failure: maybe}",
		"a pattern":           "- {repo: 'a/*', run: 'true'}",
		"not a repository":    "- {repo: legato, run: 'true'}",
		"not GitHub":          "- {repo: gitlab.com/a/b, run: 'true'}",
		"the same repository": "- {repo: a/B, run: 'true'}\n    - {repo: github.com/A/b, run: 'true'}",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadBytes([]byte("agents:\n  clone_hooks:\n    " + body + "\n"))
			if err == nil || !strings.Contains(err.Error(), "agents.clone_hooks") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestCloneHooksAreAnEntryListTheReeveChangesOnlyAsRisky(t *testing.T) {
	l, ok := LookupEntryList("agents.clone_hooks")
	if !ok {
		t.Fatal("agents.clone_hooks is not an entry list")
	}
	if l.Class != ClassRisky || l.Mode != ModeLive || l.NameField != "repo" {
		t.Errorf("list = %+v", l)
	}

	cfg, err := LoadBytes([]byte("{}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := OverlayEntries(cfg, map[string]map[string]json.RawMessage{
		"agents.clone_hooks": {"acme/widget": json.RawMessage(`{"run": "true", "on_failure": "refuse"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if hook, ok := cfg.Agents.CloneHook("acme/widget"); !ok || hook.OnFailure != CloneHookRefuse {
		t.Errorf("hook from the database = %+v, %v", hook, ok)
	}
}
