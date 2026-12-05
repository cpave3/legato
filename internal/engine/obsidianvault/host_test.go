//go:build unix

package obsidianvault_test

import (
	"os"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

func TestHostEnv(t *testing.T) {
	t.Parallel()
	env := obsidianvault.HostEnv()
	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	if env.Home != home || env.Hostname != host || env.FlatpakApps == nil {
		t.Fatalf("env = %+v, want home %q, host %q and a way to ask flatpak", env, home, host)
	}
	if !env.PIDAlive(os.Getpid()) {
		t.Error("this process is not alive")
	}
	for _, pid := range []int{0, -1} {
		if env.PIDAlive(pid) {
			t.Errorf("PIDAlive(%d) = true, want false", pid)
		}
	}
}

func TestParseFlatpakPS(t *testing.T) {
	t.Parallel()
	got := obsidianvault.ParseFlatpakPS("Application\nmd.obsidian.Obsidian\nmd.obsidian.Obsidian\n\n org.gnome.Calculator \n")
	want := []string{"md.obsidian.Obsidian", "md.obsidian.Obsidian", "org.gnome.Calculator"}
	if !slices.Equal(got, want) {
		t.Fatalf("parseFlatpakPS = %q, want %q", got, want)
	}
}
