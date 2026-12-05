package obsidianvault

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ErrUnsupported: the package does not work on this OS (only Linux and
// macOS). DesktopApps returns it, so a caller cannot tell whether the
// desktop app syncs a vault and must not start a sync.
var ErrUnsupported = errors.New("obsidianvault: not supported on this OS")

// Installs DesktopApp.Install names.
const (
	InstallNative  = "native" // a package, an AppImage, or the macOS app
	InstallFlatpak = "flatpak"
	InstallSnap    = "snap"
)

// FlatpakAppID is the desktop app's Flatpak application ID.
const FlatpakAppID = "md.obsidian.Obsidian"

// Env is what DesktopApps needs of the host; HostEnv is this host's.
type Env struct {
	Home          string // required
	XDGConfigHome string // used only when absolute, and only on Linux
	Hostname      string
	// PIDAlive says whether a process of this PID runs (required).
	PIDAlive func(pid int) bool
	// FlatpakApps lists the application IDs Flatpak runs (`flatpak ps
	// --columns=application`). Linux only; nil means it cannot be asked.
	FlatpakApps func() ([]string, error)
}

// DesktopApp is one install of Obsidian's desktop app whose config folder
// exists. Every uncertain case resolves to "possibly another sync":
// Running is true when it cannot be told, and Err then says what could not
// be read. A caller should treat an install with Err as knowing a vault it
// cannot resolve.
type DesktopApp struct {
	Install   string
	ConfigDir string
	Vaults    []KnownVault // sorted by Path; nil when obsidian.json cannot be read
	Running   bool
	Err       string
}

// KnownVault is a vault the app lists in obsidian.json. Open means it
// reopens at the app's next start, not that the app runs. Unresolvable
// means Path cannot be mapped to a host folder (a document-portal path,
// an empty or relative one), so a caller should treat it as overlapping.
type KnownVault struct {
	Path         string
	Open         bool
	Unresolvable bool
}

// configDir is a folder an install keeps its config in.
type configDir struct {
	install string
	path    string
}

// DesktopApps lists the installs of Obsidian's desktop app that have a
// config folder, in the order native, flatpak, snap, with the vaults each
// knows and whether it runs on this host. It reads only: obsidian.json,
// and the SingletonLock link whose target is "<hostname>-<pid>".
//
// It returns an error only for an incomplete Env (no Home or no PIDAlive)
// and ErrUnsupported on an OS other than Linux and macOS; anything else
// it cannot read is a DesktopApp's Err.
func DesktopApps(env Env) ([]DesktopApp, error) {
	// configDirs only names the folders, and gives ErrUnsupported first.
	dirs, err := configDirs(env)
	if err != nil {
		return nil, err
	}
	if env.Home == "" {
		return nil, errors.New("obsidianvault: Env.Home is empty")
	}
	if env.PIDAlive == nil {
		return nil, errors.New("obsidianvault: Env.PIDAlive is nil")
	}
	var apps []DesktopApp
	var seen []fs.FileInfo
	for _, d := range dirs {
		info, err := os.Stat(d.path)
		switch {
		case errors.Is(err, fs.ErrNotExist), err == nil && !info.IsDir():
			continue
		case err != nil:
			apps = append(apps, DesktopApp{Install: d.install, ConfigDir: d.path, Running: true, Err: err.Error()})
			continue
		case seenBefore(info, seen):
			continue
		}
		seen = append(seen, info)
		apps = append(apps, readDesktopApp(d, env))
	}
	return apps, nil
}

func seenBefore(info fs.FileInfo, seen []fs.FileInfo) bool {
	for _, s := range seen {
		if os.SameFile(info, s) {
			return true
		}
	}
	return false
}

func readDesktopApp(d configDir, env Env) DesktopApp {
	app := DesktopApp{Install: d.install, ConfigDir: d.path}
	var errs []string
	vaults, err := readKnownVaults(filepath.Join(d.path, "obsidian.json"))
	if err != nil {
		errs = append(errs, err.Error())
	}
	app.Vaults = vaults
	if d.install == InstallFlatpak {
		app.Running, err = flatpakRunning(env)
	} else {
		app.Running, err = singletonLockRunning(d.path, env)
	}
	if err != nil {
		errs = append(errs, err.Error())
	}
	app.Err = strings.Join(errs, "; ")
	return app
}

// obsidianJSON is the part of obsidian.json read here: "vaults", an object
// of "<id>": {path, ts, open}, where "open" is present on open vaults only.
type obsidianJSON struct {
	Vaults map[string]struct {
		Path string `json:"path"`
		Open bool   `json:"open"`
	} `json:"vaults"`
}

func readKnownVaults(path string) ([]KnownVault, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("could not read the app's known vaults: %w", err)
	}
	var doc obsidianJSON
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("could not read the app's known vaults in %s: %w", path, err)
	}
	vaults := make([]KnownVault, 0, len(doc.Vaults))
	for _, v := range doc.Vaults {
		vaults = append(vaults, KnownVault{Path: v.Path, Open: v.Open, Unresolvable: unresolvable(v.Path)})
	}
	sort.Slice(vaults, func(i, j int) bool { return vaults[i].Path < vaults[j].Path })
	return vaults, nil
}

// portalPath matches a path under the document portal, which a sandboxed
// app sees in place of a host folder and which cannot be mapped back.
var portalPath = regexp.MustCompile(`^/run/user/[0-9]+/doc(/|$)`)

func unresolvable(path string) bool {
	return !filepath.IsAbs(path) || portalPath.MatchString(filepath.ToSlash(filepath.Clean(path)))
}

// flatpakRunning asks Flatpak. The Flatpak app's SingletonLock names a PID
// in the sandbox's PID namespace, so it decides nothing.
func flatpakRunning(env Env) (bool, error) {
	if env.FlatpakApps == nil {
		return true, errors.New("could not ask flatpak whether Obsidian runs: no way to ask")
	}
	apps, err := env.FlatpakApps()
	if err != nil {
		return true, fmt.Errorf("could not ask flatpak whether Obsidian runs: %w", err)
	}
	for _, a := range apps {
		if strings.TrimSpace(a) == FlatpakAppID {
			return true, nil
		}
	}
	return false, nil
}

// singletonLockRunning reads the SingletonLock link, "<hostname>-<pid>":
// the app runs when the host is this one and the PID is alive. No lock
// means it does not run; a lock it cannot read means it may.
func singletonLockRunning(dir string, env Env) (bool, error) {
	target, err := os.Readlink(filepath.Join(dir, "SingletonLock"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, fmt.Errorf("could not read SingletonLock: %w", err)
	}
	host, pid, err := parseSingletonLock(target)
	if err != nil {
		return true, err
	}
	if env.Hostname == "" {
		return true, errors.New("could not tell whether SingletonLock is this host's: the hostname is unknown")
	}
	return strings.EqualFold(host, env.Hostname) && env.PIDAlive(pid), nil
}

// parseSingletonLock splits a lock target at its last "-", since
// hostnames hold dashes.
func parseSingletonLock(target string) (host string, pid int, err error) {
	i := strings.LastIndex(target, "-")
	if i > 0 {
		pid, err = strconv.Atoi(target[i+1:])
	}
	if i <= 0 || err != nil || pid <= 0 {
		return "", 0, fmt.Errorf("could not read SingletonLock %q: want <hostname>-<pid>", target)
	}
	return target[:i], pid, nil
}

// parseFlatpakPS reads `flatpak ps --columns=application`: one ID a line,
// a header "Application" dropped, a process each, so an app may repeat.
func parseFlatpakPS(out string) []string {
	var apps []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && line != "Application" {
			apps = append(apps, line)
		}
	}
	return apps
}
