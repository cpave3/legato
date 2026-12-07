// Package obsidiansync runs Obsidian Headless's `ob sync --continuous` for a
// vault, knowing nothing of Legato: Start (its own process group, a
// parent-death signal on Linux, both output streams read line by line),
// Stop (SIGTERM to the group, SIGKILL when the grace runs out), and the
// means to find and stop an `ob` an earlier process left behind
// (ReadCommandLine, CommandLine.Syncs, Alive, StopPID).
//
// ob's behaviour (obsidian-headless 0.0.14) was read from its shipped code,
// not from a documented interface: exit 3 at start is no sync set up for
// the path, 2 not logged in, 1 with "Another sync instance is already
// running for this vault." another ob holding the folder; a failing login
// prints "Failed to authenticate" and keeps running; an idle, healthy ob
// prints "Fully synced" about every 30 seconds.
package obsidiansync

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// What ob prints, as parts of its lines, that tells how it stands.
const (
	LineFullySynced = "Fully synced"
	LineAuthFailing = "Failed to authenticate"
	LineAnotherSync = "Another sync instance"
)

// Exit codes ob gives at start; 1 is another sync instance with
// LineAnotherSync, else any other failure.
const (
	ExitNotLoggedIn = 2
	ExitNotSetUp    = 3
)

const (
	maxLine     = 64 << 10
	eventBuffer = 64
	// stopPoll is how often StopPID looks whether the process has ended,
	// and killWait how long it waits for that after SIGKILL.
	stopPoll = 50 * time.Millisecond
	killWait = 5 * time.Second
)

// Args are ob's arguments for a vault.
func Args(vault string) []string { return []string{"sync", "--continuous", "--path", vault} }

// Exit is how ob ended: an exit code, a signal (Code -1), or an error
// waiting for it.
type Exit struct {
	Code   int
	Signal string
	Err    error
}

func (e Exit) String() string {
	switch {
	case e.Err != nil:
		return e.Err.Error()
	case e.Signal != "":
		return "signal " + e.Signal
	default:
		return fmt.Sprintf("exit code %d", e.Code)
	}
}

// Event is a line ob printed, on either stream, or its exit, which is the
// last event.
type Event struct {
	Line string
	Exit *Exit
}

// Process is a running ob.
type Process struct {
	pid    int
	events chan Event
}

// PID is ob's process ID, which is also its process group's.
func (p *Process) PID() int { return p.pid }

// Events are ob's lines and then its exit; the channel closes after it.
func (p *Process) Events() <-chan Event { return p.events }

// Start runs `<path> sync --continuous --path <vault>`. It starts ob from a
// goroutine locked to its OS thread that lives until ob exits, since Linux
// sends the parent-death signal when the thread that started the child
// ends, not the process.
func Start(path, vault string) (*Process, error) {
	type started struct {
		pid int
		err error
	}
	ready := make(chan started)
	events := make(chan Event, eventBuffer)
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends with ob
		cmd := exec.Command(path, Args(vault)...)
		cmd.SysProcAttr = sysProcAttr()
		stdout, errOut := cmd.StdoutPipe()
		stderr, errErr := cmd.StderrPipe()
		if err := errors.Join(errOut, errErr); err != nil {
			ready <- started{err: err}
			return
		}
		if err := cmd.Start(); err != nil {
			ready <- started{err: err}
			return
		}
		ready <- started{pid: cmd.Process.Pid}
		var readers sync.WaitGroup
		for _, r := range []io.Reader{stdout, stderr} {
			readers.Add(1)
			go func() { defer readers.Done(); readLines(r, events) }()
		}
		readers.Wait()
		exit := exitOf(cmd.Wait())
		events <- Event{Exit: &exit}
		close(events)
	}()
	s := <-ready
	if s.err != nil {
		return nil, s.err
	}
	return &Process{pid: s.pid, events: events}, nil
}

// readLines sends each line of r, cut at maxLine, until r ends.
func readLines(r io.Reader, events chan<- Event) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), maxLine)
	for sc.Scan() {
		events <- Event{Line: sc.Text()}
	}
	// A line past maxLine stops the scanner: the rest is read and dropped,
	// so ob never blocks on a full pipe.
	_, _ = io.Copy(io.Discard, r)
}

func exitOf(err error) Exit {
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		return Exit{Code: -1, Err: err}
	}
	if ee == nil {
		return Exit{}
	}
	if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return Exit{Code: -1, Signal: ws.Signal().String()}
	}
	return Exit{Code: ee.ExitCode()}
}

// Stop sends SIGTERM to ob's process group and, when grace fires before ob
// has exited, SIGKILL. Lines printed meanwhile are dropped. It returns ob's
// exit.
func (p *Process) Stop(grace <-chan time.Time) Exit {
	_ = signalGroup(p.pid, syscall.SIGTERM)
	for {
		select {
		case ev, ok := <-p.events:
			if !ok {
				return Exit{Code: -1, Err: errors.New("ob's events ended without its exit")}
			}
			if ev.Exit != nil {
				return *ev.Exit
			}
		case <-grace:
			grace = nil
			_ = signalGroup(p.pid, syscall.SIGKILL)
		}
	}
}

// signalGroup signals pid's process group, or pid alone when it leads
// none.
func signalGroup(pid int, sig syscall.Signal) error {
	if err := syscall.Kill(-pid, sig); err == nil {
		return nil
	}
	return syscall.Kill(pid, sig)
}

// StopPID stops a process this one did not start (an ob left behind by an
// earlier Legato): SIGTERM to its group, SIGKILL when grace fires, then
// waiting for it to end. It reports whether it ended.
func StopPID(pid int, grace <-chan time.Time) bool {
	if signalGroup(pid, syscall.SIGTERM) != nil {
		return !Alive(pid)
	}
	var giveUp <-chan time.Time
	for Alive(pid) {
		select {
		case <-grace:
			grace = nil
			giveUp = time.After(killWait)
			_ = signalGroup(pid, syscall.SIGKILL)
		case <-giveUp:
			return false
		case <-time.After(stopPoll):
		}
	}
	return true
}

// CommandLine is a process's command line: its arguments where the OS
// gives them apart (Linux), else one line (macOS's ps).
type CommandLine struct {
	Args []string
	Line string
}

// Syncs says whether the command line is ob syncing vault: the last
// arguments exactly `sync --continuous --path <vault>`, after a program
// whose base name is ob (Node runs ob as `node /…/ob sync …`, which ends
// the same). On one line, the line ends with ` sync --continuous --path
// <vault>` after a word whose base name is ob; a vault with spaces may be
// taken wrongly there.
func (c CommandLine) Syncs(vault string) bool {
	if len(c.Args) > 0 {
		n := len(c.Args)
		return n >= 5 && slices.Equal(c.Args[n-4:], Args(vault)) && isOb(c.Args[n-5])
	}
	head, ok := strings.CutSuffix(c.Line, " "+strings.Join(Args(vault), " "))
	if !ok {
		return false
	}
	words := strings.Fields(head)
	return len(words) > 0 && isOb(words[len(words)-1])
}

func isOb(program string) bool { return filepath.Base(program) == "ob" }
