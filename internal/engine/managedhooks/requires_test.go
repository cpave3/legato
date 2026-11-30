package managedhooks

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const stopOnly = "events:\n  stop: {command: ./stop.sh}\n"

func TestScanReadsWhatAHookRequires(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	writeHook(t, dir, "gate", `name: gate
description: x
requires:
  paths:
    - {name: codeeval, path: ~/.local/share/codeeval/current}
    - name: rule-set_2
      path: /opt/rules/
  commands: [git, clang++]
`+stopOnly)
	list, err := Scan(dir)
	if err != nil || len(list) != 1 || !list[0].OK() {
		t.Fatalf("hooks = %+v, %v", list, err)
	}
	want := Requires{
		Paths: []RequiredPath{
			{Name: "codeeval", As: "CODEEVAL", Written: "~/.local/share/codeeval/current", Path: filepath.Join(home, ".local/share/codeeval/current")},
			{Name: "rule-set_2", As: "RULE_SET_2", Written: "/opt/rules/", Path: "/opt/rules"},
		},
		Commands: []string{"git", "clang++"},
	}
	if !reflect.DeepEqual(list[0].Requires, want) {
		t.Fatalf("requires = %+v, want %+v", list[0].Requires, want)
	}
}

func TestEveryMistakeInRequiresIsTheHooksError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	// A link from outside the folder into it, and one out of it and back.
	inward := filepath.Join(t.TempDir(), "inward")
	if err := os.Symlink(writeHook(t, dir, "target", "name: target\ndescription: x\n"+stopOnly), inward); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ requires, want string }{
		"path-no-name":   {"{paths: [{path: /opt/x}]}", "requires.paths[0]: no name"},
		"path-bad-name":  {"{paths: [{name: code.eval, path: /opt/x}]}", `name "code.eval" must be letters, digits, _ and -`},
		"path-no-path":   {"{paths: [{name: x}]}", "requires.paths[0]: no path"},
		"path-relative":  {"{paths: [{name: x, path: bin/x}]}", "must be absolute or start with ~"},
		"path-user-home": {"{paths: [{name: x, path: ~bob/x}]}", "must be absolute or start with ~"},
		"path-newline":   {`{paths: [{name: x, path: "/opt/a\nb"}]}`, "control character"},
		"path-dup":       {"{paths: [{name: a-b, path: /opt/x}, {name: A_B, path: /opt/y}]}", "LEGATO_HOOK_PATH_A_B is used twice"},
		"path-inside":    {"{paths: [{name: x, path: " + filepath.Join(dir, "target", "bin") + "}]}", "inside the managed-hooks folder"},
		"path-dots":      {"{paths: [{name: x, path: " + dir + "/../" + filepath.Base(dir) + "}]}", "inside the managed-hooks folder"},
		"path-linked":    {"{paths: [{name: x, path: " + inward + "}]}", "inside the managed-hooks folder"},
		"path-field":     {"{paths: [{name: x, path: /opt/x, as: X}]}", "as"},
		"cmd-empty":      {`{commands: [""]}`, "requires.commands[0]: no command"},
		"cmd-path":       {"{commands: [/usr/bin/git]}", `"/usr/bin/git" must be a command's name`},
		"cmd-args":       {`{commands: ["git status"]}`, "must be a command's name"},
		"cmd-dup":        {"{commands: [git, git]}", "git is named twice"},
		"unknown":        {"{binaries: [git]}", "binaries"},
	} {
		writeHook(t, dir, name, "name: "+name+"\ndescription: x\nrequires: "+tc.requires+"\n"+stopOnly)
		list, err := Scan(dir)
		if err != nil {
			t.Fatal(err)
		}
		hook := byName(list)[name]
		if hook.OK() || !strings.Contains(hook.Err, tc.want) {
			t.Errorf("%s error = %q, want it to mention %q", name, hook.Err, tc.want)
		}
	}
}

func TestARequiredPathNeedNotExistToBeValid(t *testing.T) {
	dir := t.TempDir()
	writeHook(t, dir, "gate", "name: gate\ndescription: x\nrequires: {paths: [{name: x, path: /no/such/place}]}\n"+stopOnly)
	if list, _ := Scan(dir); len(list) != 1 || !list[0].OK() {
		t.Fatalf("hooks = %+v, want it valid: whether it exists is asked at each spawn", list)
	}
}
