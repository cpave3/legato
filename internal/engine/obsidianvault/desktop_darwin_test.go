package obsidianvault_test

import (
	"fmt"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

func TestDesktopAppsMacOS(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := install(t, home, "Library/Application Support/obsidian", "native-obsidian.json", fmt.Sprintf("%s-%d", testHost, livePID))
	mkdir(t, home, ".var/app/md.obsidian.Obsidian/config/obsidian") // not looked at here
	env := fakeEnv(home)
	env.FlatpakApps = nil
	app := only(t, desktopApps(t, env))
	if app.Install != obsidianvault.InstallNative || app.ConfigDir != dir || !app.Running || app.Err != "" {
		t.Fatalf("app = %+v, want native at %s, running, no error", app, dir)
	}
	wantVaults(t, app.Vaults,
		obsidianvault.KnownVault{Path: "/home/user/Archive"},
		obsidianvault.KnownVault{Path: "/home/user/Notes", Open: true})
}
