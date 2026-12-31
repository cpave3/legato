package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/config"
)

func TestAToolLinkedFromACheckoutIsFoundThroughItsLauncher(t *testing.T) {
	root := t.TempDir()
	checkout := filepath.Join(root, "Projects", "tool")
	_ = os.MkdirAll(filepath.Join(checkout, ".git"), 0o755)
	_ = os.MkdirAll(filepath.Join(checkout, "packages", "cli", "dist"), 0o755)
	_ = os.WriteFile(filepath.Join(checkout, "packages", "cli", "dist", "bin.js"), []byte("//"), 0o644)
	bin := filepath.Join(root, "bin")
	_ = os.MkdirAll(bin, 0o755)
	launcher := filepath.Join(bin, "tool")
	script := "#!/bin/sh\nbasedir=x\nexec node \"$basedir/../../../" + checkout + "/packages/cli/dist/bin.js\" \"$@\"\n"
	_ = os.WriteFile(launcher, []byte(script), 0o755)
	t.Setenv("PATH", bin)

	got := toolInstallPaths([]string{"tool", "missing-tool"})
	if len(got) != 1 || got[0] != checkout {
		t.Fatalf("paths = %v, want [%s]", got, checkout)
	}
}

func TestAToolThatIsALinkIsFoundWhereItLeads(t *testing.T) {
	root := t.TempDir()
	install := filepath.Join(root, "share", "tool", "versions", "1.0")
	_ = os.MkdirAll(install, 0o755)
	_ = os.WriteFile(filepath.Join(install, "tool"), []byte("\x7fELF"), 0o755)
	bin := filepath.Join(root, "bin")
	_ = os.MkdirAll(bin, 0o755)
	_ = os.Symlink(filepath.Join(install, "tool"), filepath.Join(bin, "tool"))
	t.Setenv("PATH", bin)

	got := toolInstallPaths([]string{"tool"})
	if len(got) != 1 || got[0] != install {
		t.Fatalf("paths = %v, want [%s]", got, install)
	}
}

func TestASymlinkedNodeToolScriptMountsItsNodeModules(t *testing.T) {
	root := t.TempDir()
	nm := filepath.Join(root, "node_modules")
	pkg := filepath.Join(nm, "@earendil-works", "pi-coding-agent", "dist", "bundle")
	bin := filepath.Join(nm, ".bin")
	_ = os.MkdirAll(pkg, 0o755)
	_ = os.MkdirAll(bin, 0o755)
	cliJS := filepath.Join(pkg, "cli.js")
	_ = os.WriteFile(cliJS, []byte("#!/usr/bin/env node\nconsole.log('pi');\n"), 0o755)
	_ = os.Symlink("../@earendil-works/pi-coding-agent/dist/bundle/cli.js", filepath.Join(bin, "pi"))

	got := toolInstallPaths([]string{filepath.Join(bin, "pi")})
	if len(got) != 1 || got[0] != nm {
		t.Fatalf("paths = %v, want [%s]", got, nm)
	}
}

// Both sandboxes are told Legato's own $XDG_CONFIG_HOME, raw, so they forbid
// Obsidian Headless's folder under it (LEG-834); the plan ignores a relative one.
func TestTheSandboxesAreToldLegatosXDGConfigHome(t *testing.T) {
	for _, xdg := range []string{"/srv/me/config", "relative/config"} {
		t.Setenv("XDG_CONFIG_HOME", xdg)
		cfg := &config.Config{}
		cfg.Agents.Sandbox.Enabled = true
		if got := sandboxSettings(cfg, nil).Base.XDGConfigHome; got != xdg {
			t.Errorf("agents' sandbox: XDGConfigHome = %q, want %q", got, xdg)
		}
		if got := pluginSandbox(cfg).Base.XDGConfigHome; got != xdg {
			t.Errorf("plugin actions' sandbox: XDGConfigHome = %q, want %q", got, xdg)
		}
	}
}
