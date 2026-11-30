package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

func TestARequiredPathIsMountedReadOnlyForTheHookAndHiddenFromTheAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	binary := toolFile(t, "codeeval")
	link := filepath.Join(t.TempDir(), "current")
	if err := os.Symlink(filepath.Dir(binary), link); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(filepath.Dir(binary))
	if err != nil {
		t.Fatal(err)
	}
	notes := t.TempDir()
	f.hook(t, "gate", "requires: {paths: [{name: code-eval, path: "+link+"}], commands: [sh]}")
	f.spawn(t, "task-required-path", AgentSpawnOptions{Resources: []Resource{{Name: "notes", Paths: []ResourcePath{{Path: notes, Access: "read"}}}}})

	wantOffs(t, "task-required-path", f.offs(t, ctx, "task-required-path"), map[string][]string{"gate": nil})
	bundle, executionID, env := f.bundle(t, "legato-task-required-path")
	if got := readHookEnv(t, filepath.Join(bundle, "env", "gate.env"))["LEGATO_HOOK_PATH_CODE_EVAL"]; got != real {
		t.Fatalf("LEGATO_HOOK_PATH_CODE_EVAL = %q, want where the link leads, %q", got, real)
	}
	if len(f.backend.plans) != 1 {
		t.Fatalf("plans = %d, want 1", len(f.backend.plans))
	}
	if m, ok := mountOf(f.backend.plans[0], real); !ok || m.Kind != sandbox.ReadOnly {
		t.Fatalf("the required path: %+v, %v; want it mounted read-only", m, ok)
	}

	attached, err := f.store.ListExecutionResources(ctx, executionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attached) != 1 || attached[0] != "notes" {
		t.Fatalf("the execution's resources = %v, want only notes", attached)
	}
	prompt, err := os.ReadFile(env["LEGATO_ROLE_PROMPT_FILE"])
	if err != nil {
		t.Fatalf("the launch prompt: %v", err)
	}
	if !strings.Contains(string(prompt), notes) || strings.Contains(string(prompt), real) || strings.Contains(string(prompt), link) {
		t.Fatalf("the launch prompt lists the agent's own resource and never the hook's path:\n%s", prompt)
	}
	for key, value := range env {
		if strings.HasPrefix(key, "LEGATO_HOOK_PATH") || strings.Contains(value, real) || strings.Contains(value, link) {
			t.Fatalf("the session's environment has %s=%s; only the hook's hook.env may name its paths", key, value)
		}
	}
}

func TestAHookMissingWhatItRequiresIsOffWithANote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	here := toolFile(t, "tool")
	gone := filepath.Join(t.TempDir(), "not-there")
	dangling := filepath.Join(t.TempDir(), "current")
	if err := os.Symlink(gone, dangling); err != nil {
		t.Fatal(err)
	}
	f.hook(t, "gate", "requires: {paths: [{name: tool, path: "+here+"}, {name: codeeval, path: "+gone+"}]}")
	f.hook(t, "linked", "requires: {paths: [{name: codeeval, path: "+dangling+"}]}")
	f.hook(t, "lint", "requires: {commands: [sh, legato-no-such-command]}")
	f.hook(t, "plain")
	f.hook(t, "quiet", "requires: {commands: [legato-no-such-command]}")
	f.hook(t, "both", "resources: [absent]", "requires: {commands: [legato-no-such-command]}")
	if err := f.hooks.SetEnabled(ctx, "quiet", false); err != nil {
		t.Fatal(err)
	}
	f.spawn(t, "task-required-missing", AgentSpawnOptions{})

	missing := string(OffMissingDependency)
	wantOffs(t, "task-required-missing", f.offs(t, ctx, "task-required-missing"), map[string][]string{
		"gate": {missing}, "linked": {missing}, "lint": {missing}, "plain": nil,
		"quiet": {string(OffGlobal), missing},
		"both":  {string(OffMissingResource), missing},
	})
	if got := f.given(t, "legato-task-required-missing"); len(got) != 1 || got[0] != "plain" {
		t.Fatalf("hooks given = %v, want only plain", got)
	}
	var dependency, resource string
	notes := f.notes(t, "task-required-missing")
	for _, note := range notes {
		if strings.Contains(note.Body, missing) {
			dependency = note.Body
		} else {
			resource = note.Body
		}
	}
	if len(notes) != 2 {
		t.Fatalf("notes = %+v, want one for dependencies and one for resources", notes)
	}
	for _, want := range []string{"gate (path codeeval: " + gone + ")", "linked (path codeeval: " + dangling + ")", "lint (command legato-no-such-command)", "both (command legato-no-such-command)"} {
		if !strings.Contains(dependency, want) {
			t.Errorf("note %q does not name %q", dependency, want)
		}
	}
	// A hook off anyway would not have run: the note leaves it out.
	if strings.Contains(dependency, "quiet") {
		t.Errorf("note %q names quiet, which is off globally", dependency)
	}
	// A hook missing both kinds is in both notes.
	if !strings.Contains(resource, "both (absent)") {
		t.Errorf("note %q does not name the resource both lacks", resource)
	}
}

func TestAHookMayUseRequiresAndResourcesTogether(t *testing.T) {
	t.Parallel()
	f := newHookPolicyFixture(t)
	required, resource := toolFile(t, "required"), toolFile(t, "resource")
	f.withResources(Resource{Name: "codeeval", Paths: []ResourcePath{{Path: resource, Access: "read"}}})
	f.hook(t, "gate", "resources: [codeeval]", "requires: {paths: [{name: codeeval, path: "+required+"}]}")
	f.spawn(t, "task-required-both", AgentSpawnOptions{})

	bundle, _, _ := f.bundle(t, "legato-task-required-both")
	got := readHookEnv(t, filepath.Join(bundle, "env", "gate.env"))
	if got["LEGATO_HOOK_PATH_CODEEVAL"] != required || got["LEGATO_HOOK_RESOURCE_CODEEVAL"] != resource {
		t.Fatalf("hook.env = %v, want both the required path and the resource", got)
	}
	for _, path := range []string{required, resource} {
		if m, ok := mountOf(f.backend.plans[0], path); !ok || m.Kind != sandbox.ReadOnly {
			t.Errorf("%s: %+v, %v; want it mounted read-only", path, m, ok)
		}
	}
}

func TestTheListSaysWhatEachHookRequiresAndWhetherItIsMet(t *testing.T) {
	t.Parallel()
	f := newHookPolicyFixture(t)
	here := toolFile(t, "tool")
	f.withResources(Resource{Name: "notes", Paths: []ResourcePath{{Path: here, Access: "read"}}})
	f.hook(t, "gate", "resources: [notes, gone]",
		"requires: {paths: [{name: tool, path: "+here+"}, {name: home, path: ~/legato-no-such-folder}], commands: [sh, legato-no-such-command]}")
	f.hook(t, "plain")
	list, err := f.hooks.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []ManagedHookRequirement{
		{Kind: RequiresPath, Name: "tool", Path: here, Met: true},
		{Kind: RequiresPath, Name: "home", Path: "~/legato-no-such-folder"},
		{Kind: RequiresCommand, Name: "sh", Met: true},
		{Kind: RequiresCommand, Name: "legato-no-such-command"},
		{Kind: RequiresResource, Name: "notes", Met: true},
		{Kind: RequiresResource, Name: "gone"},
	}
	got := list[0].Requirements
	if len(got) != len(want) {
		t.Fatalf("requirements = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("requirement %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if list[1].Requirements == nil || len(list[1].Requirements) != 0 {
		t.Fatalf("plain's requirements = %#v, want an empty list", list[1].Requirements)
	}
}
