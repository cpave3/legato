package obsidianvault_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

const (
	nativeDir  = ".config/obsidian"
	flatpakDir = ".var/app/md.obsidian.Obsidian/config/obsidian"
	snapDir    = "snap/obsidian/current/.config/obsidian"
	flatpakID  = "md.obsidian.Obsidian"
)

var liveLock = fmt.Sprintf("%s-%d", testHost, livePID)

func TestDesktopAppsNative(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, lock string
		running    bool
	}{
		{"locked by a live PID on this host", liveLock, true},
		{"locked on another host", fmt.Sprintf("other-host-%d", livePID), false},
		{"locked by a dead PID", testHost + "-999", false},
		{"not locked", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			dir := install(t, home, nativeDir, "native-obsidian.json", tc.lock)
			app := only(t, desktopApps(t, fakeEnv(home)))
			if app.Install != obsidianvault.InstallNative || app.ConfigDir != dir || app.Running != tc.running || app.Err != "" {
				t.Fatalf("app = %+v, want native at %s, running %v, no error", app, dir, tc.running)
			}
			wantVaults(t, app.Vaults,
				obsidianvault.KnownVault{Path: "/home/user/Archive"},
				obsidianvault.KnownVault{Path: "/home/user/Notes", Open: true})
		})
	}
}

func TestDesktopAppsSingletonLockItCannotReadCountsAsRunning(t *testing.T) {
	t.Parallel()
	for name, lock := range map[string]string{
		"no dash":       "fedora-box",
		"no PID":        testHost + "-",
		"a PID of text": testHost + "-abc",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			install(t, home, nativeDir, "native-obsidian.json", lock)
			if app := only(t, desktopApps(t, fakeEnv(home))); !app.Running || app.Err == "" {
				t.Fatalf("app = %+v, want running with an error", app)
			}
		})
	}
	t.Run("a regular file", func(t *testing.T) {
		t.Parallel()
		home := t.TempDir()
		dir := install(t, home, nativeDir, "native-obsidian.json", "")
		write(t, dir, "SingletonLock", liveLock)
		if app := only(t, desktopApps(t, fakeEnv(home))); !app.Running || app.Err == "" {
			t.Fatalf("app = %+v, want running with an error", app)
		}
	})
}

func TestDesktopAppsFlatpakRunsWhenFlatpakListsIt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		apps    []string
		running bool
	}{
		// The operator's host listed it twice, once per process.
		{"listed twice", []string{flatpakID, flatpakID}, true},
		{"listed among others", []string{"org.gnome.Calculator", flatpakID}, true},
		{"not listed", []string{"org.gnome.Calculator"}, false},
		{"nothing runs", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			// The lock's PID is in the sandbox's namespace, so it decides
			// nothing.
			dir := install(t, home, flatpakDir, "flatpak-obsidian.json", liveLock)
			app := only(t, desktopApps(t, fakeEnv(home, tc.apps...)))
			if app.Install != obsidianvault.InstallFlatpak || app.ConfigDir != dir || app.Running != tc.running || app.Err != "" {
				t.Fatalf("app = %+v, want flatpak at %s, running %v, no error", app, dir, tc.running)
			}
			wantVaults(t, app.Vaults,
				obsidianvault.KnownVault{Path: "/home/user/Documents/Personal"},
				obsidianvault.KnownVault{Path: "/home/user/Documents/Work", Open: true})
		})
	}
}

func TestDesktopAppsFlatpakCountsAsRunningWhenFlatpakCannotSay(t *testing.T) {
	t.Parallel()
	failing := func() ([]string, error) { return nil, errors.New("flatpak: not found") }
	for name, ask := range map[string]func() ([]string, error){"it fails": failing, "no way to ask": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			install(t, home, flatpakDir, "flatpak-obsidian.json", "")
			install(t, home, nativeDir, "native-obsidian.json", "")
			env := fakeEnv(home)
			env.FlatpakApps = ask
			apps := desktopApps(t, env)
			if len(apps) != 2 || apps[0].Running || apps[0].Err != "" {
				t.Fatalf("apps = %+v, want native unaffected", apps)
			}
			if flatpak := apps[1]; !flatpak.Running || flatpak.Err == "" || len(flatpak.Vaults) != 2 {
				t.Fatalf("flatpak = %+v, want running with an error and its vaults", flatpak)
			}
		})
	}
}

func TestDesktopAppsSnap(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := install(t, home, snapDir, "snap-obsidian.json", liveLock)
	app := only(t, desktopApps(t, fakeEnv(home)))
	if app.Install != obsidianvault.InstallSnap || app.ConfigDir != dir || !app.Running || app.Err != "" {
		t.Fatalf("app = %+v, want snap at %s, running, no error", app, dir)
	}
	wantVaults(t, app.Vaults, obsidianvault.KnownVault{Path: "/home/user/snap-vault", Open: true})
}

func TestDesktopAppsObsidianJSONItCannotRead(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]*string{"missing": nil, "empty": ptr(""), "malformed": ptr(`{"vaults": [`)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			dir := install(t, home, nativeDir, "", liveLock)
			if content != nil {
				write(t, dir, "obsidian.json", *content)
			}
			app := only(t, desktopApps(t, fakeEnv(home)))
			if app.Vaults != nil || app.Err == "" || !app.Running {
				t.Fatalf("app = %+v, want no vaults, an error, and still running", app)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func TestDesktopAppsPathsItCannotMapAreUnresolvable(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := install(t, home, snapDir, "", "")
	write(t, dir, "obsidian.json", `{"vaults":{
		"a":{"path":"/run/user/1000/doc/3f2a9c1b/Vault","ts":1},
		"b":{"path":"/home/user/Notes","ts":2},
		"c":{"path":"","ts":3},
		"d":{"path":"Notes","ts":4}}}`)
	wantVaults(t, only(t, desktopApps(t, fakeEnv(home))).Vaults,
		obsidianvault.KnownVault{Path: "", Unresolvable: true},
		obsidianvault.KnownVault{Path: "/home/user/Notes"},
		obsidianvault.KnownVault{Path: "/run/user/1000/doc/3f2a9c1b/Vault", Unresolvable: true},
		obsidianvault.KnownVault{Path: "Notes", Unresolvable: true})
}

func TestDesktopAppsInOrderWithBothNativeFolders(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	snap := install(t, home, snapDir, "snap-obsidian.json", "")
	flatpak := install(t, home, flatpakDir, "flatpak-obsidian.json", "")
	dotConfig := install(t, home, nativeDir, "native-obsidian.json", "")
	xdg := install(t, home, "xdg/obsidian", "native-obsidian.json", "")
	env := fakeEnv(home)
	env.XDGConfigHome = filepath.Join(home, "xdg")
	var got []string
	for _, app := range desktopApps(t, env) {
		got = append(got, app.Install+" "+app.ConfigDir)
	}
	want := []string{"native " + xdg, "native " + dotConfig, "flatpak " + flatpak, "snap " + snap}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("apps = %q, want %q", got, want)
	}
}

func TestDesktopAppsNativeFolderReachedTwiceIsOneInstall(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	install(t, home, nativeDir, "native-obsidian.json", "")
	for name, xdg := range map[string]string{
		"the same path": filepath.Join(home, ".config"),
		"through a link": func() string {
			link := filepath.Join(home, "linked-config")
			symlink(t, filepath.Join(home, ".config"), link)
			return link
		}(),
	} {
		env := fakeEnv(home)
		env.XDGConfigHome = xdg
		if apps := desktopApps(t, env); len(apps) != 1 {
			t.Errorf("%s: found %d apps, want 1: %+v", name, len(apps), apps)
		}
	}
}

func TestDesktopAppsNoneInstalled(t *testing.T) {
	t.Parallel()
	if apps := desktopApps(t, fakeEnv(t.TempDir())); len(apps) != 0 {
		t.Fatalf("apps = %+v, want none", apps)
	}
}
