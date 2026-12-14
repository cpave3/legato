package service

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// ToolchainPathVar names, inside a sandbox, the folders of the operator's
// toolchains' commands that the sandbox shows, in toolchainBins' order,
// joined with ':'. The launch line and Legato's shell startup files
// (ShellStartup) put each that PATH lacks on it: a login shell's profile
// rebuilds PATH from the operator's files and would drop a version
// manager's shims that only Legato's own process had.
const ToolchainPathVar = "LEGATO_TOOLCHAIN_PATH"

// toolchainBinsRel are the home folder's toolchain command folders, in the
// order they go on PATH: the operator's own commands, then the language
// installers', then the version managers' shims, then the rest of linkDirs.
var toolchainBinsRel = []string{".local/bin", "go/bin", ".cargo/bin", ".asdf/shims", ".bun/bin", ".deno/bin", ".volta/bin"}

// MiseDirs are where mise keeps its installs and shims (data) and its
// configuration, as mise resolves them for Legato's own process:
// MISE_DATA_DIR and MISE_CONFIG_DIR, else under XDG_DATA_HOME and
// XDG_CONFIG_HOME when absolute, else under home. getenv is os.Getenv in
// production.
func MiseDirs(home string, getenv func(string) string) (data, config string) {
	data, config = getenv("MISE_DATA_DIR"), getenv("MISE_CONFIG_DIR")
	if !filepath.IsAbs(data) {
		data = filepath.Join(home, ".local/share/mise")
		if xdg := getenv("XDG_DATA_HOME"); filepath.IsAbs(xdg) {
			data = filepath.Join(xdg, "mise")
		}
	}
	if !filepath.IsAbs(config) {
		config = filepath.Join(home, ".config/mise")
		if xdg := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(xdg) {
			config = filepath.Join(xdg, "mise")
		}
	}
	return filepath.Clean(data), filepath.Clean(config)
}

// miseDirs are the input's mise folders, the defaults under its home when
// it names none.
func (in SandboxPlanInput) miseDirs() (data, config string) {
	data, config = in.MiseDataDir, in.MiseConfigDir
	if data == "" {
		data = filepath.Join(in.Home, ".local/share/mise")
	}
	if config == "" {
		config = filepath.Join(in.Home, ".config/mise")
	}
	return data, config
}

// toolchainMounts are the toolchain folders a sandbox shows read-only: the
// home folder's toolchainsRO and mise's own folders, wherever they are.
func toolchainMounts(in SandboxPlanInput) []string {
	var out []string
	for _, rel := range toolchainsRO {
		out = append(out, filepath.Join(in.Home, rel))
	}
	data, config := in.miseDirs()
	for _, p := range []string{data, config} {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// toolchainBins are the candidate toolchain command folders, in PATH
// order: toolchainBinsRel with mise's shims after ~/.cargo/bin.
func toolchainBins(in SandboxPlanInput) []string {
	data, _ := in.miseDirs()
	var out []string
	for _, rel := range toolchainBinsRel {
		out = append(out, filepath.Join(in.Home, rel))
		if rel == ".cargo/bin" {
			out = append(out, filepath.Join(data, "shims"))
		}
	}
	return out
}

// shownToolchainBins are those of toolchainBins that exist and that the
// plan's mounts show: the last mount that holds a folder decides, as
// bwrap mounts in order.
func shownToolchainBins(in SandboxPlanInput, mounts []sandbox.Mount) []string {
	var out []string
	for _, dir := range toolchainBins(in) {
		if info := in.FS.Probe(dir); info.Exists && (info.Dir || info.Link != "") && shownBy(mounts, dir) {
			out = append(out, dir)
		}
	}
	return out
}

// shownBy says whether the last of mounts that holds path shows the
// host's own files there.
func shownBy(mounts []sandbox.Mount, path string) bool {
	shown := false
	for _, m := range mounts {
		dest := m.Dest
		if dest == "" {
			dest = m.Path
		}
		if !within(path, dest) {
			continue
		}
		switch {
		case binds(m.Kind):
			shown = m.Dest == "" || m.Dest == m.Path
		case m.Kind == sandbox.Symlink:
			shown = dest == path
		default:
			shown = false
		}
	}
	return shown
}

// setToolchainEnv names the shown toolchain folders (ToolchainPathVar)
// and, when mise's folders are shown, where they are, so its shims find
// them whatever the session's XDG variables say.
func (b *planBuilder) setToolchainEnv() {
	if bins := shownToolchainBins(b.in, b.plan.Mounts); len(bins) > 0 {
		b.plan.Setenv[ToolchainPathVar] = strings.Join(bins, string(os.PathListSeparator))
	}
	data, config := b.in.miseDirs()
	if shownBy(b.plan.Mounts, data) && b.in.FS.Probe(data).Exists {
		b.plan.Setenv["MISE_DATA_DIR"] = data
	}
	if shownBy(b.plan.Mounts, config) && b.in.FS.Probe(config).Exists {
		b.plan.Setenv["MISE_CONFIG_DIR"] = config
	}
}

// toolchainPathWord is a shell word that expands to $PATH with each of
// dirs it lacks added, in dirs' order, after first when PATH starts with
// it (Legato's gh wrapper stays first) and in front otherwise. The folders
// PATH already has keep their place. It runs in a subshell, so the shell
// that expands it keeps its own variables.
func toolchainPathWord(dirs []string, first string) string {
	if len(dirs) == 0 {
		return `"$PATH"`
	}
	words := make([]string, len(dirs))
	for i, d := range dirs {
		words[i] = shellWord(d)
	}
	script := `t=; for d in ` + strings.Join(words, " ") + `; do case ":$PATH:" in *":$d:"*) ;; *) t="$t$d:" ;; esac; done; `
	if first != "" {
		script += `f=` + shellWord(first) + `; case "$PATH" in "") printf '%s' "${t%:}" ;; "$f") printf '%s' "$f:${t%:}" ;; "$f":*) printf '%s' "$f:$t${PATH#"$f":}" ;; *) printf '%s' "$t$PATH" ;; esac`
	} else {
		script += `case "$PATH" in "") printf '%s' "${t%:}" ;; *) printf '%s' "$t$PATH" ;; esac`
	}
	return `"$(` + script + `)"`
}
