package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	enginetmux "github.com/cpave3/legato/internal/engine/tmux"
	"github.com/cpave3/legato/internal/storetest"
)

// On a real tmux server of its own: the shell is the operator's login shell,
// in the agent's folder, with Legato's environment and no agent's, and the
// slot ends when the operator exits it.
func TestOperatorShellOnRealTmux(t *testing.T) {
	t.Parallel()
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not installed")
	}
	shellPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not installed")
	}
	dir := t.TempDir()
	socket := filepath.Join(dir, "tmux.sock")
	t.Cleanup(func() { _ = exec.Command(tmuxPath, "-S", socket, "kill-server").Run() })
	wrapper := filepath.Join(dir, "tmux")
	if err := os.WriteFile(wrapper, []byte(fmt.Sprintf("#!/bin/sh\nexec %q -S %q -f /dev/null \"$@\"\n", tmuxPath, socket)), 0o700); err != nil {
		t.Fatal(err)
	}
	manager, err := enginetmux.New(enginetmux.Options{LookPath: func(string) (string, error) { return wrapper, nil }})
	if err != nil {
		t.Fatal(err)
	}
	display := func(format string) string {
		out, err := exec.Command(wrapper, "display-message", "-p", "-t", "legato-T1_shell", format).Output()
		if err != nil {
			t.Fatalf("display %s: %v", format, err)
		}
		return strings.TrimSpace(string(out))
	}

	db := storetest.New(t)
	createTask(t, db, "T1")
	work := t.TempDir()
	agents := NewAgentService(db, newMockTmux(), t.TempDir())
	if err := agents.SpawnAgent(context.Background(), "T1", 80, 24, AgentSpawnOptions{WorkingDir: work}); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	shells := NewOperatorShells(db, manager)
	shells.environ = func() []string {
		return []string{"SHELL=" + shellPath, "HOME=" + home, "PATH=" + os.Getenv("PATH"), "XDG_CONFIG_HOME=" + home + "/.config", "LEGATO_EXECUTION_ID=ex-leak"}
	}
	ctx := context.Background()
	shell, _, err := shells.Open(ctx, "T1", 100, 30)
	if err != nil {
		t.Fatal(err)
	}

	if got := display("#{pane_current_path}"); !samePath(got, work) {
		t.Fatalf("shell in %q, want %q", got, work)
	}
	pid := display("#{pane_pid}")
	cmdline, err := os.ReadFile("/proc/" + pid + "/cmdline")
	if err == nil && !strings.HasPrefix(string(cmdline), shellPath+"\x00-l") {
		t.Fatalf("pane runs %q, want %s -l", cmdline, shellPath)
	}
	if environ, err := os.ReadFile("/proc/" + pid + "/environ"); err == nil {
		env := "\x00" + string(environ) + "\x00"
		for _, want := range []string{"HOME=" + home, "SHELL=" + shellPath, "XDG_CONFIG_HOME=" + home + "/.config"} {
			if !strings.Contains(env, "\x00"+want+"\x00") {
				t.Errorf("the shell lacks %s", want)
			}
		}
		if strings.Contains(env, "LEGATO_EXECUTION_ID=") {
			t.Error("the shell has an agent's LEGATO_EXECUTION_ID")
		}
	}
	listed, err := shells.List(ctx)
	if err != nil || len(listed) != 1 || listed[0].AgentID != shell.AgentID || !samePath(listed[0].WorkingDir, work) {
		t.Fatalf("List = %+v, %v", listed, err)
	}

	// The operator types exit.
	if err := exec.Command(wrapper, "send-keys", "-t", "legato-T1_shell", "exit", "Enter").Run(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if alive, _ := manager.IsAlive("legato-T1_shell"); !alive {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the shell's session outlived the shell")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if listed, _ := shells.List(ctx); len(listed) != 0 {
		t.Fatalf("List after exit = %+v", listed)
	}
}
