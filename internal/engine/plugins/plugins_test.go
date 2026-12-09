package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const good = `name: report
description: A report on an agent's changes
adds:
  agent_button: {label: Report, page: index.html}
requires:
  paths: [{name: tool, path: /opt/tool}]
  commands: [git]
actions:
  run:
    command: [./run.sh, --json]
    timeout: 300
    args:
      from: {type: commit, required: true}
      tree: {type: bool}
      depth: {type: choice, choices: [quick, full]}
      note: {type: string}
`

// folder makes a plugins folder holding one plugin, report.
func folder(t *testing.T, manifest string) string {
	t.Helper()
	dir := t.TempDir()
	put(t, filepath.Join(dir, "report", FileName), manifest)
	put(t, filepath.Join(dir, "report", "index.html"), `<link href="app.css"><script src="lib/app.js"></script><img src="../secret.png"><img src="out.png"><a href="other.html">x</a><script src="https://example.com/x.js"></script>`)
	put(t, filepath.Join(dir, "report", "app.css"), "h1{}")
	put(t, filepath.Join(dir, "report", "lib", "app.js"), "1")
	put(t, filepath.Join(dir, "secret.png"), "secret")
	if err := os.Symlink(filepath.Join(dir, "secret.png"), filepath.Join(dir, "report", "out.png")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func one(t *testing.T, dir string) Plugin {
	t.Helper()
	list, err := Scan(dir)
	if err != nil || len(list) != 1 {
		t.Fatalf("%v, %v", list, err)
	}
	return list[0]
}

func TestScanReadsAPlugin(t *testing.T) {
	t.Parallel()
	p := one(t, folder(t, good))
	if p.Err != "" || p.Name != "report" || len(p.Menu) != 1 || p.Menu[0] != (MenuEntry{Label: "Report", Page: "index.html"}) || len(p.Tools) != 0 {
		t.Fatalf("got %+v", p)
	}
	run := p.Actions["run"]
	if run.Timeout != 300 || strings.Join(run.Command, " ") != "./run.sh --json" || !run.Args["from"].Required || len(run.Args) != 4 {
		t.Errorf("run %+v", run)
	}
	if len(p.Requires.Paths) != 1 || p.Requires.Paths[0].As != "TOOL" || p.Requires.Commands[0] != "git" {
		t.Errorf("requires %+v", p.Requires)
	}
	if list, err := Scan(filepath.Join(t.TempDir(), "none")); err != nil || len(list) != 0 {
		t.Errorf("a folder that is not there: %v, %v", list, err)
	}
}

func TestScanSaysWhatIsWrongWithAManifest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, from, to, want string }{
		{"unknown field", "timeout: 300", "timout: 300", "timout"},
		{"another name", "name: report", "name: other", "is not the folder's name"},
		{"no description", "description: A report on an agent's changes", "description: ''", "no description"},
		{"nothing added", "  agent_button: {label: Report, page: index.html}", "  {}", "adds nothing"},
		{"no label", "label: Report", "label: ''", "agent_button.label"},
		{"page outside", "page: index.html", "page: ../index.html", "agent_button.page"},
		{"no such page", "page: index.html", "page: gone.html", "agent_button.page"},
		{"long timeout", "timeout: 300", "timeout: 601", "1 to 600"},
		{"program outside", "./run.sh", "./../run.sh", "not in the plugin's folder"},
		{"absolute program", "./run.sh", "/bin/sh", "starting with ./"},
		{"no command", "command: [./run.sh, --json]", "command: []", "no command"},
		{"unknown type", "{type: bool}", "{type: number}", "commit, string, bool or choice"},
		{"choice without choices", "choices: [quick, full]", "choices: []", "needs choices"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := one(t, folder(t, strings.Replace(good, tc.from, tc.to, 1)))
			if !strings.Contains(p.Err, tc.want) || !strings.HasPrefix(p.Err, FileName) {
				t.Errorf("error %q, want %q", p.Err, tc.want)
			}
		})
	}
}

func TestPagePutsInOnlyTheFoldersOwnFiles(t *testing.T) {
	t.Parallel()
	html, err := Page(context.Background(), one(t, folder(t, good)), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="data:text/css;base64,`, `src="data:text/javascript;base64,`, `src="../secret.png"`, `src="out.png"`, `href="other.html"`, `src="https://example.com/x.js"`} {
		if !strings.Contains(html, want) {
			t.Errorf("no %s in %s", want, html)
		}
	}
}

func TestAnActionChecksItsArguments(t *testing.T) {
	t.Parallel()
	run := one(t, folder(t, good)).Actions["run"]
	commit := strings.Repeat("a", 40)
	given := func(text string) map[string]json.RawMessage {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(text), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	values, err := run.Check(given(`{"from":"` + commit + `","tree":true,"depth":"full","note":null}`))
	if err != nil || values["from"] != commit || values["tree"] != true || values["depth"] != "full" || len(values) != 3 {
		t.Errorf("%v, %v", values, err)
	}
	for _, bad := range []string{`{}`, `{"from":"--output=x"}`, `{"from":"HEAD"}`, `{"from":"` + commit + `","tree":"yes"}`,
		`{"from":"` + commit + `","depth":"deep"}`, `{"from":"` + commit + `","extra":1}`, `{"from":"` + commit + `","note":"` + strings.Repeat("x", 5000) + `"}`} {
		if _, err := run.Check(given(bad)); !errors.Is(err, ErrBadArgs) {
			t.Errorf("%.60s: %v", bad, err)
		}
	}
}

const v2 = `name: report
description: A report on an agent's changes
adds:
  agent_button: {label: Report, page: index.html}
  menu:
    - {label: Latest report, page: index.html, view: latest, badge: records.submit}
    - {label: Settings, page: lib/settings.html, badge: value.unread}
  tools:
    - name: submit
      description: Submit a report.
      store: true
      input_schema:
        type: object
        properties:
          title: {type: string}
          shot: {type: string, x-legato-file: true}
        required: [title]
    - name: check
      description: Check the tree.
      action: run
      input_schema:
        type: object
        properties:
          depth: {type: string, enum: [quick, full]}
actions:
  run:
    command: [./run.sh]
`

func v2Folder(t *testing.T, manifest string) string {
	t.Helper()
	dir := folder(t, manifest)
	put(t, filepath.Join(dir, "report", "lib", "settings.html"), "<p>settings</p>")
	return dir
}

func TestScanReadsMenuEntriesAndTools(t *testing.T) {
	t.Parallel()
	p := one(t, v2Folder(t, v2))
	if p.Err != "" {
		t.Fatal(p.Err)
	}
	want := []MenuEntry{{Label: "Report", Page: "index.html"}, {Label: "Latest report", Page: "index.html", View: "latest", Badge: "records.submit"},
		{Label: "Settings", Page: "lib/settings.html", Badge: "value.unread"}}
	if !slices.Equal(p.Menu, want) {
		t.Errorf("menu %+v", p.Menu)
	}
	submit, ok := p.Tool("submit")
	if !ok || !submit.Store || submit.Action != "" || submit.Input.Properties["shot"].File != true || submit.Description != "Submit a report." {
		t.Errorf("submit %+v", submit)
	}
	check, ok := p.Tool("check")
	if !ok || check.Store || check.Action != "run" {
		t.Errorf("check %+v", check)
	}
	if !p.HasPage("lib/settings.html") || p.HasPage("app.css") {
		t.Error("pages")
	}
	if html, err := Page(context.Background(), p, "lib/settings.html"); err != nil || !strings.Contains(html, "settings") {
		t.Errorf("%q, %v", html, err)
	}
	if _, err := Page(context.Background(), p, "app.css"); !errors.Is(err, ErrNoPage) {
		t.Errorf("a file no entry names: %v", err)
	}
}

func TestAPluginMayAddOnlyTools(t *testing.T) {
	t.Parallel()
	manifest := strings.Replace(v2, `  agent_button: {label: Report, page: index.html}
  menu:
    - {label: Latest report, page: index.html, view: latest, badge: records.submit}
    - {label: Settings, page: lib/settings.html, badge: value.unread}
`, "", 1)
	if p := one(t, v2Folder(t, manifest)); p.Err != "" || len(p.Menu) != 0 || len(p.Tools) != 2 {
		t.Errorf("%+v", p)
	}
}

func TestToolNamesAreNamespacedByPlugin(t *testing.T) {
	t.Parallel()
	if got := ToolName("report", "submit"); got != "plugin_report__submit" {
		t.Errorf("got %s", got)
	}
	if plugin, tool, ok := SplitToolName("plugin_my-report__submit_it"); !ok || plugin != "my-report" || tool != "submit_it" {
		t.Errorf("%s %s %v", plugin, tool, ok)
	}
	for _, name := range []string{"report__submit", "plugin_report", "plugin___x", "show_card"} {
		if _, _, ok := SplitToolName(name); ok {
			t.Errorf("%s split", name)
		}
	}
}

func TestScanSaysWhatIsWrongWithMenusAndTools(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, from, to, want string }{
		{"menu without a page", "page: lib/settings.html", "page: ''", "adds.menu[1].page"},
		{"menu page missing", "page: lib/settings.html", "page: lib/gone.html", "adds.menu[1].page"},
		{"long label", "label: Settings", "label: " + strings.Repeat("x", 25), "adds.menu[1].label"},
		{"unknown badge", "badge: value.unread", "badge: count", "adds.menu[1].badge"},
		{"badge of an action tool", "badge: records.submit", "badge: records.check", "not a store tool"},
		{"badge of no tool", "badge: records.submit", "badge: records.gone", "not a store tool"},
		{"bad view", "view: latest", "view: 'a b'", "adds.menu[0].view"},
		{"tool name", "name: submit", "name: Submit", "adds.tools[0].name"},
		{"tool twice", "name: check", "name: submit", "twice"},
		{"no description", "description: Submit a report.", "description: ''", "adds.tools[0].description"},
		{"no handler", "      store: true\n", "", "store: true or action"},
		{"both handlers", "action: run", "action: run\n      store: true", "store: true or action"},
		{"no such action", "action: run", "action: gone", "no action gone"},
		{"file in an action tool", "depth: {type: string, enum: [quick, full]}", "depth: {type: string, x-legato-file: true}", "only a store tool"},
		{"schema not an object", "      input_schema:\n        type: object\n        properties:\n          depth", "      input_schema:\n        type: string\n        properties:\n          depth", "adds.tools[1].input_schema"},
		{"unknown schema keyword", "title: {type: string}", "title: {type: string, format: uri}", "format"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			manifest := strings.Replace(v2, tc.from, tc.to, 1)
			if manifest == v2 {
				t.Fatalf("%q is not in the manifest", tc.from)
			}
			p := one(t, v2Folder(t, manifest))
			if !strings.Contains(p.Err, tc.want) {
				t.Errorf("error %q, want %q", p.Err, tc.want)
			}
		})
	}
}
