package service

import (
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// Obsidian Headless (`ob`) keeps its login in auth_token and each vault's
// key in sync/<vault>/config.json, in ~/.config/obsidian-headless (Linux,
// or $XDG_CONFIG_HOME/obsidian-headless) and ~/.obsidian-headless (macOS).
// No agent may read them (LEG-834).
func TestObsidianHeadlesssFoldersAreRefusedAndHidden(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		"/var/home/me/.config/obsidian-headless", "/var/home/me/.config/obsidian-headless/auth_token",
		"/var/home/me/.obsidian-headless", "/var/home/me/.obsidian-headless/sync/vault-1/config.json",
	} {
		in := baseInput()
		in.Extra = []SandboxPath{{Path: path, Access: "read"}}
		if _, err := BuildSandboxPlan(in); err == nil {
			t.Errorf("%s was mounted", path)
		}
	}

	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/.config/obsidian-headless"] = "dir"
	fs["/var/home/me/.obsidian-headless"] = "dir"
	in.FS = fs
	in.Extra = []SandboxPath{{Path: "/var/home/me", Access: "read"}}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	for _, path := range []string{"/var/home/me/.config/obsidian-headless", "/var/home/me/.obsidian-headless"} {
		if m[path].Kind != sandbox.HideDir {
			t.Errorf("%s = %+v; want hidden", path, m[path])
		}
	}
}

func TestObsidianHeadlesssLoginVariableIsNotInherited(t *testing.T) {
	t.Parallel()
	plan, err := BuildSandboxPlan(baseInput())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(plan.Unsetenv, "OBSIDIAN_AUTH_TOKEN") {
		t.Fatalf("OBSIDIAN_AUTH_TOKEN reaches the sandbox: %v", plan.Unsetenv)
	}
}

// ob finds its folder under $XDG_CONFIG_HOME when that is set; Legato reads
// the variable from its own environment.
func TestObsidianHeadlesssFolderUnderXDGConfigHomeIsRefusedAndHidden(t *testing.T) {
	t.Parallel()
	in := baseInput()
	in.XDGConfigHome = "/var/home/me/xdg"
	in.Extra = []SandboxPath{{Path: "/var/home/me/xdg/obsidian-headless/auth_token", Access: "read"}}
	if _, err := BuildSandboxPlan(in); err == nil {
		t.Error("$XDG_CONFIG_HOME/obsidian-headless/auth_token was mounted")
	}

	fs := hostFS()
	fs["/var/home/me/xdg/obsidian-headless"] = "dir"
	in.FS = fs
	in.Extra = []SandboxPath{{Path: "/var/home/me", Access: "read"}}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if got := mounted(plan)["/var/home/me/xdg/obsidian-headless"]; got.Kind != sandbox.HideDir {
		t.Errorf("$XDG_CONFIG_HOME/obsidian-headless = %+v; want hidden", got)
	}
}

func TestObsidianHeadlesssFolderIsRefusedThroughALink(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ xdg, mount string }{
		"xdg named through the link":     {"/home/me/xdg", "/var/home/me/xdg/obsidian-headless"},
		"mount named through the link":   {"/var/home/me/xdg", "/home/me/xdg/obsidian-headless/auth_token"},
		"home's folder through the link": {"", "/home/me/.obsidian-headless"},
	} {
		in := baseInput()
		in.FS = linkedFS{hostFS()}
		in.Home, in.WorkDir = "/home/me", "/home/me/Projects/app"
		in.XDGConfigHome = tc.xdg
		in.Extra = []SandboxPath{{Path: tc.mount, Access: "read"}}
		if _, err := BuildSandboxPlan(in); err == nil {
			t.Errorf("%s: %s was mounted", name, tc.mount)
		}
	}
}

// The XDG spec says to ignore a relative XDG_CONFIG_HOME, and ~/.config
// applies; a value that is ~/.config adds nothing twice.
func TestARelativeOrDefaultXDGConfigHomeAddsNothing(t *testing.T) {
	t.Parallel()
	base := forbidden(withRealPaths(baseInput()))
	for _, xdg := range []string{"xdg", "./xdg", "", "/home/me/.config", "/var/home/me/.config/"} {
		in := baseInput()
		in.FS = linkedFS{hostFS()}
		in.XDGConfigHome = xdg
		got := forbidden(withRealPaths(in))
		if !slices.Equal(got, base) {
			t.Errorf("XDG_CONFIG_HOME=%q: forbidden %v, want %v", xdg, got, base)
		}
	}
}
