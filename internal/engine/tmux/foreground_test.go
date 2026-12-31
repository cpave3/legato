package tmux

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func isBwrap(name string) bool { return name == "bwrap" }

// A sandboxed agent's pane: the pane's shell started bwrap with job control,
// so bwrap leads the foreground, and in a PID namespace bwrap forks a second
// bwrap before the tool. The walk names the tool (LEG-874).
func TestThroughWrappersNamesTheProgramASandboxRuns(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		procs []Process
		pane  int
		want  string
		ok    bool
	}{
		{
			name:  "shell, two bwraps, then the tool",
			procs: []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}, {12, 11, "bwrap"}, {13, 12, "claude"}, {14, 13, "node"}, {15, 13, "legato"}, {99, 1, "tmux"}},
			pane:  10,
			want:  "claude", ok: true,
		},
		{
			name:  "one bwrap",
			procs: []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}, {13, 11, "codex"}},
			pane:  10,
			want:  "codex", ok: true,
		},
		{
			name:  "the pane's own process is bwrap",
			procs: []Process{{10, 1, "bwrap"}, {11, 10, "bwrap"}, {12, 11, "chimera"}},
			pane:  10,
			want:  "chimera", ok: true,
		},
		{
			name:  "a shell under bwrap: clone setup or a sandboxed shell",
			procs: []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}, {12, 11, "bwrap"}, {13, 12, "sh"}},
			pane:  10,
			want:  "sh", ok: true,
		},
		{
			name:  "bwrap with two children",
			procs: []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}, {12, 11, "claude"}, {13, 11, "claude"}},
			pane:  10,
		},
		{
			name:  "three bwraps: nesting is followed to any depth",
			procs: []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}, {12, 11, "bwrap"}, {13, 12, "bwrap"}, {14, 13, "claude"}},
			pane:  10,
			want:  "claude", ok: true,
		},
		{
			name:  "the tool exited and left a shell under bwrap",
			procs: []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}, {12, 11, "bwrap"}, {13, 12, "bash"}},
			pane:  10,
			want:  "bash", ok: true,
		},
		{
			name:  "the inner bwrap has two children",
			procs: []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}, {12, 11, "bwrap"}, {13, 12, "claude"}, {14, 12, "bash"}},
			pane:  10,
		},
		{
			name:  "bwrap with no child",
			procs: []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}},
			pane:  10,
		},
		{
			name:  "the pane's shell has two children",
			procs: []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}, {12, 11, "claude"}, {20, 10, "sleep"}},
			pane:  10,
		},
		{
			name:  "the pane's shell runs no wrapper",
			procs: []Process{{10, 1, "zsh"}, {11, 10, "claude"}},
			pane:  10,
		},
		{
			name:  "the pane's process is not in the table",
			procs: []Process{{11, 10, "bwrap"}, {12, 11, "claude"}},
			pane:  10,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := throughWrappers(test.procs, test.pane, isBwrap)
			if got != test.want || ok != test.ok {
				t.Fatalf("throughWrappers = %q, %v; want %q, %v", got, ok, test.want, test.ok)
			}
		})
	}
}

func TestParseProcessTableReadsPsRows(t *testing.T) {
	t.Parallel()
	out := "    1     0 systemd\n  657     2 zsh\n  700   657 Web Content\nbroken\n"
	got := parseProcessTable(out)
	want := []Process{{1, 0, "systemd"}, {657, 2, "zsh"}, {700, 657, "Web Content"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("parseProcessTable = %v, want %v", got, want)
	}
}

// fakeTmuxPane is a tmux that shows one pane, %7 with pane PID 10, whose
// foreground command is read from a file, and records the keys sent to it.
func fakeTmuxPane(t *testing.T, foreground string) (script, sent string) {
	t.Helper()
	dir := t.TempDir()
	commandFile := filepath.Join(dir, "foreground")
	sent = filepath.Join(dir, "sent")
	script = filepath.Join(dir, "tmux")
	if err := os.WriteFile(commandFile, []byte(foreground), 0600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`#!/bin/sh
case "$1 $5" in
 "display-message #{pane_pid}") echo 10 ;;
 display-message*) printf '%%s ' '%%7'; cat %q ;;
 send-keys*) printf '%%s\n' "$*" >> %q ;;
 *) exit 1 ;;
esac
`, commandFile, sent)
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	return script, sent
}

// The tests that write a fake tmux run one at a time: a fork elsewhere in
// the process while the script is open for writing makes running it fail
// with "text file busy".
func TestTheGuardIsToldWhatAWrapperInFrontRuns(t *testing.T) {
	script, sent := fakeTmuxPane(t, "bwrap")
	table := []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}, {12, 11, "bwrap"}, {13, 12, "claude"}}
	m, err := New(Options{
		LookPath:  func(string) (string, error) { return script, nil },
		Processes: func() ([]Process, error) { return table, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	guard := func(_ string, command string) error {
		seen = append(seen, command)
		if command != "claude" {
			return fmt.Errorf("refused %s", command)
		}
		return nil
	}
	m.SetAnswerGuard(guard)
	m.SetDeliveryGuard(guard)

	// Without wrappers named, bwrap is what the guard sees.
	if err := m.AnswerPrompt("legato-x", []string{"Escape"}, "", false); err == nil {
		t.Fatal("bwrap in front took an answer with no wrappers named")
	}
	m.SetForegroundWrappers("bwrap")
	if err := m.AnswerPrompt("legato-x", []string{"Escape"}, "", false); err != nil {
		t.Fatalf("answer refused: %v", err)
	}
	if err := m.SendKey("legato-x", "Enter"); err != nil {
		t.Fatalf("delivery refused: %v", err)
	}
	if strings.Join(seen, ",") != "bwrap,claude,claude" {
		t.Fatalf("the guard saw %v", seen)
	}
	got, err := os.ReadFile(sent)
	if err != nil || string(got) != "send-keys -t %7 Escape\nsend-keys -t %7 Enter\n" {
		t.Fatalf("sent = %q, %v", got, err)
	}
}

// When the walk cannot tell what bwrap runs, the guard is told bwrap and
// decides as it always has: it fails closed.
func TestAWrapperWhoseChildCannotBeToldIsWhatTheGuardSees(t *testing.T) {
	for name, processes := range map[string]func() ([]Process, error){
		"unreadable table": func() ([]Process, error) { return nil, errors.New("no ps") },
		"two children": func() ([]Process, error) {
			return []Process{{10, 1, "zsh"}, {11, 10, "bwrap"}, {12, 11, "claude"}, {13, 11, "sh"}}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			script, _ := fakeTmuxPane(t, "bwrap")
			m, err := New(Options{LookPath: func(string) (string, error) { return script, nil }, Processes: processes})
			if err != nil {
				t.Fatal(err)
			}
			m.SetForegroundWrappers("bwrap")
			var seen string
			m.SetAnswerGuard(func(_ string, command string) error { seen = command; return errors.New("refused") })
			if err := m.AnswerPrompt("legato-x", []string{"Enter"}, "", false); err == nil {
				t.Fatal("answer delivered")
			}
			if seen != "bwrap" {
				t.Fatalf("the guard saw %q, want bwrap", seen)
			}
		})
	}
}

// A refusal by the guard is told apart from tmux failing, so the card can
// say the answer was refused rather than lost.
func TestAGuardsRefusalIsErrRefused(t *testing.T) {
	script, _ := fakeTmuxPane(t, "node")
	m, err := New(Options{LookPath: func(string) (string, error) { return script, nil }})
	if err != nil {
		t.Fatal(err)
	}
	m.SetAnswerGuard(func(string, string) error { return errors.New("node is in front") })
	err = m.AnswerPrompt("legato-x", []string{"Enter"}, "", false)
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "node is in front") {
		t.Fatalf("err = %v, want ErrRefused with the guard's reason", err)
	}
}

// skipWithoutBwrap skips a test where bwrap is missing or may not make the
// namespaces it needs (as on runners that restrict user namespaces).
func skipWithoutBwrap(t *testing.T) {
	t.Helper()
	if err := exec.Command("bwrap", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-pid", "--", "true").Run(); err != nil {
		t.Skipf("bwrap cannot run here: %v", err)
	}
}

// The ticket's case on a real tmux and a real bwrap: a pane whose shell
// started, with job control, bwrap running a program named claude. tmux
// names bwrap; the answer guard is told claude, and the answer reaches it.
func TestAnAnswerReachesTheToolARealBwrapRuns(t *testing.T) {
	skipWithoutTmux(t)
	skipWithoutBwrap(t)
	m := privateServer(t)
	dir := t.TempDir()
	answers := filepath.Join(dir, "answers")
	tool := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nwhile IFS= read -r line; do printf '%s\\n' \"$line\" >> " + answers + "; done\n"
	if err := os.WriteFile(tool, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	name := "legato-test-bwrap-answer"
	if err := m.Spawn(name, dir, 80, 10); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Kill(name) })
	sandboxed := "bwrap --ro-bind / / --bind " + dir + " " + dir + " --dev /dev --proc /proc --unshare-pid -- " + tool + "; exec /bin/sh"
	if err := m.RunInPane(name, []string{"bash", "--norc", "--noprofile", "-i", "-c", sandboxed}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		commands, err := m.PaneCommands()
		if err != nil {
			t.Fatal(err)
		}
		if commands[name] == "bwrap" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("foreground = %q, want bwrap", commands[name])
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The program under bwrap may not have started at once.
	for {
		if procs, err := psProcesses(); err == nil {
			if _, ok := throughWrappers(procs, panePID(t, m, name), isBwrap); ok {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("bwrap never ran its program")
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.SetForegroundWrappers("bwrap")
	var seen string
	m.SetAnswerGuard(func(_ string, command string) error {
		seen = command
		if command != "claude" {
			return fmt.Errorf("%s in front", command)
		}
		return nil
	})

	if err := m.AnswerPrompt(name, nil, "Purple", true); err != nil {
		t.Fatalf("answer refused with %q seen: %v", seen, err)
	}
	awaitFile(t, answers)
	for {
		got, _ := os.ReadFile(answers)
		if string(got) == "Purple\n" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the tool read %q", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func panePID(t *testing.T, m *Manager, name string) int {
	t.Helper()
	out, err := exec.Command(m.tmuxPath, "display-message", "-p", "-t", name, "#{pane_pid}").Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}
