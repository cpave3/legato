package service

import (
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// An Antigravity agent sees agy's state, where its file-stored login and its
// conversations are, and still no keyring or session bus: a login kept only
// in the keyring stays out of reach, which is why agy runs with
// AGY_CLI_FORCE_FILE_TOKEN_STORAGE.
func TestAnAntigravitySandboxSeesAgyStateButNoKeyring(t *testing.T) {
	in := baseInput()
	in.AgentKind = "antigravity"
	fs := hostFS()
	fs["/var/home/me/.gemini"] = "dir"
	fs["/var/home/me/.config/antigravity"] = "dir"
	fs["/var/home/me/.local/share/keyrings"] = "dir"
	in.FS = fs
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	mounts := mounted(plan)
	for _, path := range []string{"/var/home/me/.gemini", "/var/home/me/.config/antigravity"} {
		if m, ok := mounts[path]; !ok || m.Kind != sandbox.ReadWrite {
			t.Errorf("%s: %+v, want read-write", path, m)
		}
	}
	if m, ok := mounts["/var/home/me/.local/share/keyrings"]; ok && m.Kind != sandbox.Hide && m.Kind != sandbox.HideDir {
		t.Errorf("keyrings visible: %+v", m)
	}
	if _, ok := plan.Setenv["DBUS_SESSION_BUS_ADDRESS"]; ok || !slices.Contains(plan.Unsetenv, "DBUS_SESSION_BUS_ADDRESS") {
		t.Errorf("the session bus must stay out: set=%v unset=%v", plan.Setenv["DBUS_SESSION_BUS_ADDRESS"], plan.Unsetenv)
	}
	// Another tool's agent does not see agy's state.
	in.AgentKind = "codex"
	other, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := mounted(other)["/var/home/me/.gemini"]; ok && m.Kind != sandbox.Hide && m.Kind != sandbox.HideDir {
		t.Errorf("codex sees .gemini: %+v", m)
	}
}
