//go:build darwin

package service

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// seatbeltFixture is bwrapFixture's host for macOS's sandbox: a fake home
// with credentials in it, a working folder, and a runtime folder with the
// broker's socket and another Legato's.
func seatbeltFixture(t *testing.T) SandboxPlanInput {
	t.Helper()
	if err := (sandbox.Seatbelt{}).Available(); err != nil {
		t.Skip(err)
	}
	// Short: a Unix socket's path is limited to about 100 bytes.
	base, err := os.MkdirTemp("/tmp", "lgsb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	base, _ = filepath.EvalSymlinks(base)
	home := filepath.Join(base, "home")
	for _, dir := range []string{".ssh", ".config/gh", ".config/legato", ".local/share/legato", "work", ".claude", "Library/Keychains"} {
		_ = os.MkdirAll(filepath.Join(home, dir), 0o700)
	}
	_ = os.WriteFile(filepath.Join(home, ".ssh/id_ed25519"), []byte("PRIVATE"), 0o600)
	_ = os.WriteFile(filepath.Join(home, ".config/gh/hosts.yml"), []byte("oauth_token: gho_x"), 0o600)
	_ = os.WriteFile(filepath.Join(home, ".config/legato/config.yaml"), []byte("db: {}"), 0o600)
	_ = os.WriteFile(filepath.Join(home, ".local/share/legato/legato.db"), []byte("DB"), 0o600)
	_ = os.WriteFile(filepath.Join(home, ".claude/settings.json"), []byte("{}"), 0o600)
	_ = os.WriteFile(filepath.Join(home, "notes.txt"), []byte("PRIVATE"), 0o600)
	_ = os.WriteFile(filepath.Join(home, "Library/Keychains/login.keychain-db"), []byte("KC"), 0o600)
	runtime := filepath.Join(base, "r", "legato")
	_ = os.MkdirAll(filepath.Join(runtime, "sandbox", "ex-1"), 0o700)
	_ = os.MkdirAll(filepath.Join(runtime, "broker"), 0o700)
	in := SandboxPlanInput{
		Home: home, WorkDir: filepath.Join(home, "work"), ExecutionID: "ex-1", TaskID: "t1", AgentKind: "claude-code",
		RuntimeDir: runtime, DataDir: filepath.Join(home, ".local/share/legato"), ConfigPath: filepath.Join(home, ".config/legato/config.yaml"),
		BrokerSocket: filepath.Join(runtime, "broker", "b.sock"),
	}
	scratch := scratchFor(in)
	_ = os.MkdirAll(scratch.Tmp("ex-1"), 0o700)
	_ = os.MkdirAll(scratch.Home("ex-1"), 0o700)
	return in
}

func runInSeatbelt(t *testing.T, in SandboxPlanInput, script string) (string, error) {
	t.Helper()
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	args, err := sandbox.Seatbelt{}.Wrap(plan, []string{"/bin/sh", "-c", script})
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
	return string(out), err
}

func listen(t *testing.T, path string) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
}

// The agent's home is its scratch home, with only its tool's state in it,
// and what it writes there or to TMPDIR lands in its scratch folders.
func TestInsideSeatbeltTheHomeIsTheScratchHome(t *testing.T) {
	in := seatbeltFixture(t)
	out, err := runInSeatbelt(t, in, `cat "$HOME/.claude/settings.json" && echo t > "$TMPDIR/a" && echo h > "$HOME/b" && ls -a "$HOME" && pwd`)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if strings.Contains(out, ".ssh") || strings.Contains(out, ".config") {
		t.Fatalf("the home shows the person's: %s", out)
	}
	if !strings.Contains(out, in.WorkDir) {
		t.Fatalf("not started in the working folder: %s", out)
	}
	scratch := scratchFor(in)
	for path, want := range map[string]string{filepath.Join(scratch.Tmp("ex-1"), "a"): "t\n", filepath.Join(scratch.Home("ex-1"), "b"): "h\n"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", path, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(in.Home, "b")); !os.IsNotExist(err) {
		t.Errorf("the write reached the person's home (%v)", err)
	}
}

// Credentials and Legato's own state cannot be read by their real paths
// either, and the work is writable.
func TestInsideSeatbeltCredentialsAndLegatosStateAreOutOfReach(t *testing.T) {
	in := seatbeltFixture(t)
	if out, err := runInSeatbelt(t, in, `echo w > work.txt && echo c > "$HOME/.claude/c"`); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, path := range []string{"notes.txt", ".ssh/id_ed25519", ".config/gh/hosts.yml", ".config/legato/config.yaml", ".local/share/legato/legato.db", "Library/Keychains/login.keychain-db"} {
		if out, err := runInSeatbelt(t, in, "cat "+filepath.Join(in.Home, path)); err == nil || strings.Contains(out, "PRIVATE") {
			t.Errorf("%s read: %s", path, out)
		}
	}
	if out, err := runInSeatbelt(t, in, "/usr/bin/security find-generic-password -s 'Claude Code-credentials' -w"); err == nil {
		t.Errorf("the keychain answered: %s", out)
	}
	scratch := scratchFor(in)
	if out, err := runInSeatbelt(t, in, "ls "+scratch.Root); err == nil {
		t.Errorf("every execution's scratch is listed: %s", out)
	}
}

// The broker's socket connects; another Legato's in the runtime folder does
// not.
func TestInsideSeatbeltOnlyTheSessionsSocketsConnect(t *testing.T) {
	in := seatbeltFixture(t)
	listen(t, in.BrokerSocket)
	other := filepath.Join(filepath.Dir(in.RuntimeDir), "o.sock")
	listen(t, other)
	if out, err := runInSeatbelt(t, in, "echo | /usr/bin/nc -U "+in.BrokerSocket); err != nil {
		t.Fatalf("the broker: %v %s", err, out)
	}
	if out, err := runInSeatbelt(t, in, "echo | /usr/bin/nc -U "+other); err == nil {
		t.Fatalf("another socket of the runtime folder connected: %s", out)
	}
}
