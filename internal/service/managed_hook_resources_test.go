package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// withResources gives the fixture's managed hooks the resources a hook may
// name, as the configuration's resources would.
func (f hookPolicyFixture) withResources(resources ...Resource) {
	f.hooks.SetResources(NewResourceService(nil, resources, ""))
}

// toolFile makes an executable file standing for a hook's tool.
func toolFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAHookNamingAMissingResourceIsOffWithANote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	f.withResources(Resource{Name: "gone", Paths: []ResourcePath{{Path: filepath.Join(t.TempDir(), "not-there"), Access: "read"}}})
	f.hook(t, "gate", "resources: [codeeval]")
	f.hook(t, "lint", "resources: [gone]")
	f.hook(t, "plain")
	f.hook(t, "quiet", "resources: [codeeval]")
	if err := f.hooks.SetEnabled(ctx, "quiet", false); err != nil {
		t.Fatal(err)
	}
	f.spawn(t, "task-m", AgentSpawnOptions{})

	wantOffs(t, "task-m", f.offs(t, ctx, "task-m"), map[string][]string{
		"gate":  {string(OffMissingResource)},
		"lint":  {string(OffMissingResource)},
		"plain": nil,
		"quiet": {string(OffGlobal), string(OffMissingResource)},
	})
	if got := f.given(t, "legato-task-m"); len(got) != 1 || got[0] != "plain" {
		t.Fatalf("hooks given = %v, want only plain", got)
	}
	notes := f.notes(t, "task-m")
	if len(notes) != 1 {
		t.Fatalf("notes = %+v, want one naming the hooks off for a missing resource", notes)
	}
	body := notes[0].Body
	for _, want := range []string{"gate (codeeval)", "lint (gone)", string(OffMissingResource)} {
		if !strings.Contains(body, want) {
			t.Errorf("note %q does not name %q", body, want)
		}
	}
	// A hook off anyway would not have run: the note leaves it out.
	if strings.Contains(body, "quiet") {
		t.Errorf("note %q names quiet, which is off globally", body)
	}
}

func TestAHooksResourceIsMountedReadOnlyAndNamedOnlyInItsHookEnv(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	binary := toolFile(t, "codeeval")
	notes := t.TempDir()
	f.withResources(Resource{Name: "codeeval", Paths: []ResourcePath{{Path: binary, Access: "write"}}})
	f.hook(t, "gate", "resources: [codeeval, {name: codeeval, as: TOOL}]")
	f.spawn(t, "task-hook-resource", AgentSpawnOptions{Resources: []Resource{{Name: "notes", Paths: []ResourcePath{{Path: notes, Access: "read"}}}}})

	wantOffs(t, "task-hook-resource", f.offs(t, ctx, "task-hook-resource"), map[string][]string{"gate": nil})
	bundle, executionID, env := f.bundle(t, "legato-task-hook-resource")
	got := readHookEnv(t, filepath.Join(bundle, "env", "gate.env"))
	if got["LEGATO_HOOK_RESOURCE_CODEEVAL"] != binary || got["LEGATO_HOOK_RESOURCE_TOOL"] != binary {
		t.Fatalf("hook.env = %v, want LEGATO_HOOK_RESOURCE_CODEEVAL and _TOOL naming %s", got, binary)
	}

	if len(f.backend.plans) != 1 {
		t.Fatalf("plans = %d, want 1", len(f.backend.plans))
	}
	plan := f.backend.plans[0]
	if m, ok := mountOf(plan, binary); !ok || m.Kind != sandbox.ReadOnly {
		t.Fatalf("the hook's resource: %+v, %v; want it mounted read-only, whatever access the resource gives", m, ok)
	}
	if m, ok := mountOf(plan, bundle[:strings.Index(bundle, executionID)+len(executionID)]); !ok || m.Kind != sandbox.ReadOnly {
		t.Fatalf("the execution's capabilities, with the bundle: %+v, %v; want read-only", m, ok)
	}

	attached, err := f.store.ListExecutionResources(ctx, executionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attached) != 1 || attached[0] != "notes" {
		t.Fatalf("the execution's resources = %v, want only notes: a hook's resource is never attached", attached)
	}
	prompt, err := os.ReadFile(env["LEGATO_ROLE_PROMPT_FILE"])
	if err != nil {
		t.Fatalf("the launch prompt: %v", err)
	}
	if !strings.Contains(string(prompt), notes) {
		t.Fatalf("the launch prompt does not list the agent's own resource:\n%s", prompt)
	}
	if strings.Contains(string(prompt), "codeeval") || strings.Contains(string(prompt), binary) {
		t.Fatalf("the launch prompt names the hook's resource:\n%s", prompt)
	}
	for key := range env {
		if strings.HasPrefix(key, "LEGATO_HOOK_RESOURCE") {
			t.Fatalf("the session's environment has %s; only the hook's hook.env may name its resources", key)
		}
	}
}

func TestTheSandboxNeverShowsTheManagedHooksFolder(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/.legato"] = "dir"
	fs["/var/home/me/.legato/managed-hooks"] = "dir"
	fs["/var/home/me/.local/share/legato/capabilities/ex-1"] = "dir"
	in.FS = fs
	in.ManagedHooksDir = "/var/home/me/.legato/managed-hooks"
	in.CapabilitiesDir = "/var/home/me/.local/share/legato/capabilities/ex-1"

	in.Extra = []SandboxPath{{Path: "/var/home/me/.legato", Access: "write"}}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	if got := m["/var/home/me/.local/share/legato/capabilities/ex-1"]; got.Kind != sandbox.ReadOnly {
		t.Fatalf("capability folder, which holds the hooks bundle: %+v, want read-only", got)
	}
	if got, ok := m["/var/home/me/.legato/managed-hooks"]; !ok || (got.Kind != sandbox.HideDir && got.Kind != sandbox.Hide) {
		t.Fatalf("managed-hooks folder under a writable mount: %+v, want it hidden", got)
	}

	in.Extra = []SandboxPath{{Path: "/var/home/me/.legato/managed-hooks", Access: "read"}}
	if _, err := BuildSandboxPlan(in); err == nil {
		t.Fatal("the managed-hooks folder was mounted")
	}
	in.Extra = nil
	in.WorkDir = "/var/home/me/.legato/managed-hooks"
	if _, err := BuildSandboxPlan(in); err == nil {
		t.Fatal("an agent was let work in the managed-hooks folder")
	}
}

func TestASpawnedAgentsSandboxHidesTheManagedHooksFolder(t *testing.T) {
	t.Parallel()
	f := newHookPolicyFixture(t)
	f.hook(t, "gate")
	parent := filepath.Dir(f.dir)
	f.spawn(t, "task-h", AgentSpawnOptions{Resources: []Resource{{Name: "wide", Paths: []ResourcePath{{Path: parent, Access: "write"}}}}})
	if len(f.backend.plans) != 1 {
		t.Fatalf("plans = %d, want 1", len(f.backend.plans))
	}
	for _, m := range f.backend.plans[0].Mounts {
		if m.Kind != sandbox.Hide && m.Kind != sandbox.HideDir && within(f.dir, m.Path) && m.Path != parent {
			t.Errorf("mount %+v shows the managed-hooks folder", m)
		}
	}
	if m, ok := mountOf(f.backend.plans[0], f.dir); !ok || (m.Kind != sandbox.HideDir && m.Kind != sandbox.Hide) {
		t.Fatalf("the managed-hooks folder under a wider mount: %+v, %v; want it hidden", m, ok)
	}
}

// Before any hook is installed the folder does not exist; a wider writable
// mount must not let an agent make it and plant a hook later agents run.
func TestTheManagedHooksFolderIsHiddenBeforeItExists(t *testing.T) {
	t.Parallel()
	f := newHookPolicyFixture(t)
	parent := filepath.Dir(f.dir)
	if _, err := os.Stat(f.dir); !os.IsNotExist(err) {
		t.Fatalf("the managed-hooks folder exists before the spawn: %v", err)
	}
	f.spawn(t, "task-n", AgentSpawnOptions{Resources: []Resource{{Name: "wide", Paths: []ResourcePath{{Path: parent, Access: "write"}}}}})
	if len(f.backend.plans) != 1 {
		t.Fatalf("plans = %d, want 1", len(f.backend.plans))
	}
	if m, ok := mountOf(f.backend.plans[0], f.dir); !ok || (m.Kind != sandbox.HideDir && m.Kind != sandbox.Hide) {
		t.Fatalf("the absent managed-hooks folder under a wider mount: %+v, %v; want it made and hidden", m, ok)
	}
}

// A resource named by a link is given at the path the sandbox mounts: its
// real one.
func TestALinkedHookResourceIsNamedWhereTheSandboxMountsIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newHookPolicyFixture(t)
	real := toolFile(t, "codeeval")
	link := filepath.Join(t.TempDir(), "tools")
	if err := os.Symlink(filepath.Dir(real), link); err != nil {
		t.Fatal(err)
	}
	f.withResources(Resource{Name: "codeeval", Paths: []ResourcePath{{Path: filepath.Join(link, "codeeval"), Access: "read"}}})
	f.hook(t, "gate", "resources: [codeeval]")
	f.spawn(t, "task-l", AgentSpawnOptions{})

	wantOffs(t, "task-l", f.offs(t, ctx, "task-l"), map[string][]string{"gate": nil})
	bundle, _, _ := f.bundle(t, "legato-task-l")
	resolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if got := readHookEnv(t, filepath.Join(bundle, "env", "gate.env"))["LEGATO_HOOK_RESOURCE_CODEEVAL"]; got != resolved {
		t.Fatalf("LEGATO_HOOK_RESOURCE_CODEEVAL = %q, want the real path %q", got, resolved)
	}
	if m, ok := mountOf(f.backend.plans[0], resolved); !ok || m.Kind != sandbox.ReadOnly {
		t.Fatalf("the resource's real path: %+v, %v; want it mounted read-only", m, ok)
	}
}
