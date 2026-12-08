package obsidiansync

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/obsidiansync/obsidiansynctest"
)

// The fake ob is this test binary, started as one.
func TestMain(m *testing.M) {
	obsidiansynctest.Serve()
	os.Exit(m.Run())
}

func TestACommandLineIsOursOnlyWhenObSyncsThisVault(t *testing.T) {
	t.Parallel()
	vault := "/home/me/My Notes"
	cases := []struct {
		name string
		cl   CommandLine
		want bool
	}{
		{"ob on PATH", CommandLine{Args: []string{"ob", "sync", "--continuous", "--path", vault}}, true},
		{"ob by its path", CommandLine{Args: []string{"/usr/local/bin/ob", "sync", "--continuous", "--path", vault}}, true},
		{"node running ob", CommandLine{Args: []string{"node", "/usr/lib/node_modules/obsidian-headless/bin/ob", "sync", "--continuous", "--path", vault}}, true},
		{"another vault", CommandLine{Args: []string{"ob", "sync", "--continuous", "--path", "/home/me/Other"}}, false},
		{"a vault with more after it", CommandLine{Args: []string{"ob", "sync", "--continuous", "--path", vault, "--verbose"}}, false},
		{"not continuous", CommandLine{Args: []string{"ob", "sync", "--path", vault}}, false},
		{"another program", CommandLine{Args: []string{"/tmp/go-build/service.test", "sync", "--continuous", "--path", vault}}, false},
		{"a program named like ob", CommandLine{Args: []string{"/usr/bin/bob", "sync", "--continuous", "--path", vault}}, false},
		{"nothing", CommandLine{}, false},
		{"macOS: ob", CommandLine{Line: "/opt/homebrew/bin/ob sync --continuous --path " + vault}, true},
		{"macOS: node running ob", CommandLine{Line: "node /opt/homebrew/lib/node_modules/obsidian-headless/bin/ob sync --continuous --path " + vault}, true},
		{"macOS: another vault", CommandLine{Line: "ob sync --continuous --path /home/me/Other"}, false},
		{"macOS: another program", CommandLine{Line: "/tmp/service.test sync --continuous --path " + vault}, false},
	}
	for _, tc := range cases {
		if got := tc.cl.Syncs(vault); got != tc.want {
			t.Errorf("%s: Syncs = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// events reads a process's events until it exits.
func events(t *testing.T, p *Process) ([]string, Exit) {
	t.Helper()
	var lines []string
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-p.Events():
			if !ok {
				t.Fatal("events closed without an exit")
			}
			if ev.Exit != nil {
				return lines, *ev.Exit
			}
			lines = append(lines, ev.Line)
		case <-timeout:
			t.Fatal("ob did not exit")
		}
	}
}

func TestObIsStartedOnTheVaultAndItsLinesFromBothStreamsComeBeforeItsExit(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	if err := obsidiansynctest.Script(vault, "say Fully synced", "err Another sync instance is already running for this vault.", "exit 1"); err != nil {
		t.Fatal(err)
	}
	p, err := Start(os.Args[0], vault)
	if err != nil {
		t.Fatal(err)
	}
	lines, exit := events(t, p)
	slices.Sort(lines)
	if !slices.Equal(lines, []string{"Another sync instance is already running for this vault.", "Fully synced"}) {
		t.Fatalf("lines = %q", lines)
	}
	if exit.Code != 1 || exit.String() != "exit code 1" {
		t.Fatalf("exit = %+v (%s)", exit, exit)
	}
	starts := obsidiansynctest.Starts(vault)
	if len(starts) != 1 || starts[0].PID != p.PID() || !slices.Equal(starts[0].Args, []string{"sync", "--continuous", "--path", vault}) {
		t.Fatalf("starts = %+v, pid %d", starts, p.PID())
	}
}

// started waits for the n-th start of the fake, so its script has run.
func started(t *testing.T, vault string, n int) obsidiansynctest.Start {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s := obsidiansynctest.Starts(vault); len(s) >= n {
			return s[n-1]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("start %d of the fake ob never came", n)
	return obsidiansynctest.Start{}
}

func TestStopEndsObWithSIGTERMBeforeTheGraceRunsOut(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	p, err := Start(os.Args[0], vault)
	if err != nil {
		t.Fatal(err)
	}
	started(t, vault, 1)
	exit := p.Stop(make(chan time.Time))
	if exit.Signal != "terminated" {
		t.Fatalf("exit = %+v", exit)
	}
}

func TestStopKillsAnObThatIgnoresSIGTERMWhenTheGraceRunsOut(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	if err := obsidiansynctest.Script(vault, "ignore-term", "say ready"); err != nil {
		t.Fatal(err)
	}
	p, err := Start(os.Args[0], vault)
	if err != nil {
		t.Fatal(err)
	}
	if ev := <-p.Events(); ev.Line != "ready" {
		t.Fatalf("first event = %+v", ev)
	}
	grace := make(chan time.Time)
	done := make(chan Exit)
	go func() { done <- p.Stop(grace) }()
	select {
	case exit := <-done:
		t.Fatalf("ob ended before the grace ran out: %+v", exit)
	case <-time.After(300 * time.Millisecond):
	}
	if !Alive(p.PID()) {
		t.Fatal("ob is not alive before the grace runs out")
	}
	grace <- time.Now()
	if exit := <-done; exit.Signal != "killed" {
		t.Fatalf("exit = %+v", exit)
	}
}

func TestAStartThatCannotRunIsAnError(t *testing.T) {
	t.Parallel()
	if _, err := Start("/nonexistent/ob", t.TempDir()); err == nil {
		t.Fatal("Start of a missing program succeeded")
	}
}

func TestTheCommandLineOfARunningObIsRead(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	p, err := Start(os.Args[0], vault)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Stop(time.After(time.Second)) })
	started(t, vault, 1)
	cl, err := ReadCommandLine(p.PID())
	if err != nil {
		t.Fatal(err)
	}
	text := cl.Line
	if len(cl.Args) > 0 {
		text = strings.Join(cl.Args, " ")
	}
	if !strings.HasSuffix(text, " sync --continuous --path "+vault) {
		t.Fatalf("command line = %+v", cl)
	}
	if cl.Syncs(vault) {
		t.Fatal("the test binary was taken for ob")
	}
}

func TestStopPIDEndsAProcessGroupItDidNotStart(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	p, err := Start(os.Args[0], vault)
	if err != nil {
		t.Fatal(err)
	}
	started(t, vault, 1)
	go func() { // reaps it, as init reaps an orphan
		for range p.Events() {
		}
	}()
	if !StopPID(p.PID(), make(chan time.Time)) {
		t.Fatal("StopPID did not end it")
	}
	if Alive(p.PID()) {
		t.Fatal("still alive")
	}
}
