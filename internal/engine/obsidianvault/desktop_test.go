package obsidianvault_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

// The fixtures in testdata/desktop are copies of the desktop app's
// obsidian.json, and the lock targets below are what `readlink
// SingletonLock` gives.
//
// Flatpak: CONFIRMED from the operator's host (Fedora Atomic, Flatpak
// Obsidian running with a vault open, names redacted, LEG-847). The file
// has only "vaults"; each is "<16 hex>": {path, ts in ms, open}, with
// "open" present on the open vault only; the paths are host paths under
// /home (a link to /var/home there), not document-portal paths. `flatpak
// ps --columns=application` listed md.obsidian.Obsidian twice, once per
// process. SingletonLock read "<FQDN>-<pid>".
//
// Native: the same forms, which the app writes the same way however it
// is installed.
//
// Snap: UNCONFIRMED. The folder and forms come from Obsidian's shipped
// code (1.15.1), not from a real install.
const (
	testHost = "fedora-box.example-lan.local" // a hostname with dots and dashes
	livePID  = 4242
)

// fakeEnv is a host named testHost on which only livePID runs and
// Flatpak runs the apps listed.
func fakeEnv(home string, flatpak ...string) obsidianvault.Env {
	return obsidianvault.Env{
		Home:        home,
		Hostname:    testHost,
		PIDAlive:    func(pid int) bool { return pid == livePID },
		FlatpakApps: func() ([]string, error) { return flatpak, nil },
	}
}

// install makes a config folder at rel under home, with a copy of the
// fixture as its obsidian.json ("" for none) and a SingletonLock linking
// to lock ("" for none). It returns the folder.
func install(t *testing.T, home, rel, fixture, lock string) string {
	t.Helper()
	dir := mkdir(t, home, rel)
	if fixture != "" {
		b, err := os.ReadFile(filepath.Join("testdata", "desktop", fixture))
		if err != nil {
			t.Fatal(err)
		}
		write(t, dir, "obsidian.json", string(b))
	}
	if lock != "" {
		symlink(t, lock, filepath.Join(dir, "SingletonLock"))
	}
	return dir
}

func desktopApps(t *testing.T, env obsidianvault.Env) []obsidianvault.DesktopApp {
	t.Helper()
	apps, err := obsidianvault.DesktopApps(env)
	if err != nil {
		t.Fatalf("DesktopApps: %v", err)
	}
	return apps
}

// only is the one app found, failing the test if there is not one.
func only(t *testing.T, apps []obsidianvault.DesktopApp) obsidianvault.DesktopApp {
	t.Helper()
	if len(apps) != 1 {
		t.Fatalf("found %d apps, want 1: %+v", len(apps), apps)
	}
	return apps[0]
}

func wantVaults(t *testing.T, got []obsidianvault.KnownVault, want ...obsidianvault.KnownVault) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("vaults = %+v, want %+v", got, want)
	}
}

func TestDesktopAppsRefusesAnIncompleteEnv(t *testing.T) {
	t.Parallel()
	for name, env := range map[string]obsidianvault.Env{
		"no home":     {PIDAlive: func(int) bool { return false }},
		"no PIDAlive": {Home: t.TempDir()},
	} {
		_, err := obsidianvault.DesktopApps(env)
		if err == nil || errors.Is(err, obsidianvault.ErrUnsupported) {
			t.Errorf("%s: DesktopApps error = %v, want a programming error", name, err)
		}
	}
}
