package sandbox

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// runSeatbelt runs a shell line in a real Seatbelt sandbox made from plan.
func runSeatbelt(t *testing.T, plan Plan, line string) (string, error) {
	t.Helper()
	if err := (Seatbelt{}).Available(); err != nil {
		t.Skip(err)
	}
	args, err := Seatbelt{}.Wrap(plan, []string{"/bin/sh", "-c", line})
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
	return string(out), err
}

func TestInsideSeatbeltTheHomeHoldsOnlyItsMounts(t *testing.T) {
	f := newSeatbeltFixture(t)
	if err := os.WriteFile(filepath.Join(f.secret, "id_ed25519"), []byte("KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.home, ".claude", "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := f.plan()
	out, err := runSeatbelt(t, plan, `cat "$HOME/.claude/settings.json" && echo ok > "$HOME/.claude/written" && echo home > "$HOME/new" && echo tmp > "$TMPDIR/t" && pwd`)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(out, "{}") || !strings.Contains(out, f.work) {
		t.Fatalf("out: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(f.home, ".claude", "written")); string(b) != "ok\n" {
		t.Fatal("a write to a mounted folder did not reach the host")
	}
	if _, err := os.Stat(filepath.Join(f.home, "new")); err == nil {
		t.Fatal("a write to the home reached the real home")
	}
	if _, err := os.Stat(filepath.Join(f.tmp, "t")); err != nil {
		t.Fatal("TMPDIR is not the execution's own /tmp")
	}
	for _, line := range []string{
		`cat ` + filepath.Join(f.secret, "id_ed25519"),
		`ls ` + f.home,
		`echo x > ` + filepath.Join(f.home, ".claude", "skills", "mine", "planted"),
		`echo x > /tmp/legato-seatbelt-test`,
		`cat ` + filepath.Join(f.work, ".env"),
		`/usr/bin/security find-generic-password -s legato-seatbelt-test-nothing`,
	} {
		if out, err := runSeatbelt(t, plan, line); err == nil {
			t.Errorf("%s: allowed: %s", line, out)
		}
	}
}

func TestInsideSeatbeltClaudeCodeCanMakeItsTempFolder(t *testing.T) {
	f := newSeatbeltFixture(t)
	// What Claude Code makes before each shell command.
	out, err := runSeatbelt(t, f.plan(), `mkdir -p "${CLAUDE_CODE_TMPDIR:-/tmp}/claude-$(id -u)/-project" && echo made`)
	if err != nil || !strings.Contains(out, "made") {
		t.Fatalf("Claude Code's temp folder could not be made: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(f.tmp, "claude-"+strconv.Itoa(os.Getuid()), "-project")); err != nil {
		t.Fatal("Claude Code's temp folder is not in the execution's own /tmp")
	}
}

func TestInsideSeatbeltOnlyTheMountsSocketsConnect(t *testing.T) {
	f := newSeatbeltFixture(t)
	// Socket paths are short on a Mac; t.TempDir's are not.
	dir, err := os.MkdirTemp("/tmp", "sb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	dir, _ = filepath.EvalSymlinks(dir)
	for _, name := range []string{"mounted", "other"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("unix", filepath.Join(dir, name, "s"))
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
	plan := f.plan()
	plan.Mounts = append(plan.Mounts, Mount{Kind: ReadOnly, Path: filepath.Join(dir, "mounted")})
	// nc only connects and writes nothing: the server closes each connection
	// at once, so a write could land after the close and end nc with SIGPIPE
	// (exit 141) although the connection was allowed.
	connect := `/usr/bin/nc -U `
	if out, err := runSeatbelt(t, plan, connect+filepath.Join(dir, "mounted", "s")+" </dev/null"); err != nil {
		t.Fatalf("the mounted socket: %v %s", err, out)
	}
	if out, err := runSeatbelt(t, plan, connect+filepath.Join(dir, "other", "s")+" </dev/null"); err == nil {
		t.Fatalf("a socket outside the mounts connected: %s", out)
	}
}

func TestInsideSeatbeltNoNetworkHasNone(t *testing.T) {
	f := newSeatbeltFixture(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	line := "/usr/bin/nc -z 127.0.0.1 " + strconv.Itoa(port)
	plan := f.plan()
	if out, err := runSeatbelt(t, plan, line); err != nil {
		t.Fatalf("with the network: %v %s", err, out)
	}
	plan.NoNetwork = true
	if out, err := runSeatbelt(t, plan, line); err == nil {
		t.Fatalf("NoNetwork connected: %s", out)
	}
}

func TestWritesIntoASeatbeltThrowawayCheckoutNeverReachTheHost(t *testing.T) {
	f := newSeatbeltFixture(t)
	repo := filepath.Join(f.root, "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("host"), 0o600); err != nil {
		t.Fatal(err)
	}
	upper := filepath.Join(f.root, "scratch", "x1", "overlay", "0", "upper")
	plan := f.plan()
	plan.Chdir = repo
	plan.Mounts = append(plan.Mounts, Mount{Kind: Overlay, Path: repo, Upper: upper, Work: upper + "-work"})
	out, err := runSeatbelt(t, plan, `cat a.txt && echo agent > a.txt && echo new > b.txt && cat a.txt`)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out != "hostagent\n" {
		t.Fatalf("out: %q", out)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "a.txt")); string(b) != "host" {
		t.Fatalf("the host's checkout was written: %q", b)
	}
	if _, err := os.Stat(filepath.Join(repo, "b.txt")); err == nil {
		t.Fatal("a new file reached the host's checkout")
	}
	if out, err := runSeatbelt(t, plan, "echo x > "+filepath.Join(repo, "c.txt")); err == nil {
		t.Fatalf("the host's checkout is writable by its own path: %s", out)
	}
}
