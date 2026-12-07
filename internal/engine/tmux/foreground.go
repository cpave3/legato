package tmux

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// ErrRefused marks an error from a guard that refused to let keys into a
// pane, as against tmux failing to send them. The error keeps the guard's
// own words.
var ErrRefused = errors.New("agent input refused")

// refusal is a guard's error, unchanged, that is also ErrRefused.
type refusal struct{ err error }

func (r refusal) Error() string   { return r.err.Error() }
func (r refusal) Unwrap() []error { return []error{ErrRefused, r.err} }

// Process is one row of the process table.
type Process struct {
	PID, PPID int
	Name      string
}

// psProcesses reads the process table with ps, whose fields Linux and macOS
// both provide.
func psProcesses() ([]Process, error) {
	out, err := exec.Command("ps", "-ax", "-o", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil, fmt.Errorf("process table: %w", err)
	}
	return parseProcessTable(string(out)), nil
}

func parseProcessTable(out string) []Process {
	var procs []Process
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, errPID := strconv.Atoi(fields[0])
		ppid, errPPID := strconv.Atoi(fields[1])
		if errPID != nil || errPPID != nil {
			continue
		}
		procs = append(procs, Process{PID: pid, PPID: ppid, Name: strings.Join(fields[2:], " ")})
	}
	return procs
}

// SetForegroundWrappers names programs that only run another, such as the
// sandbox's bwrap. When one leads a pane's foreground, tmux reports it, not
// the program it runs; the guards are then told that program instead
// (throughWrappers), or the wrapper itself when it cannot be told.
func (m *Manager) SetForegroundWrappers(names ...string) {
	wrappers := make(map[string]bool, len(names))
	for _, name := range names {
		wrappers[name] = true
	}
	m.guardMu.Lock()
	defer m.guardMu.Unlock()
	m.wrappers = wrappers
}

// foregroundThroughWrappers is command, or, when command is a wrapper, the
// program the wrapper in pane runs.
func (m *Manager) foregroundThroughWrappers(pane, command string) string {
	m.guardMu.RLock()
	wrappers := m.wrappers
	m.guardMu.RUnlock()
	if !wrappers[command] {
		return command
	}
	out, err := exec.Command(m.tmuxPath, "display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	if err != nil {
		return command
	}
	panePID, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return command
	}
	procs, err := m.processes()
	if err != nil {
		return command
	}
	if name, ok := throughWrappers(procs, panePID, func(name string) bool { return wrappers[name] }); ok {
		return name
	}
	return command
}

// throughWrappers names the program a wrapper in front of a pane runs. The
// pane's process is the wrapper, or a shell whose one child is; from there
// each wrapper must have exactly one child, followed down to the first that
// is not a wrapper. In a PID namespace bwrap forks a second bwrap, so there
// may be several. Anything else is not told (false): the caller keeps the
// wrapper's name, and its guard refuses as before.
func throughWrappers(procs []Process, panePID int, wrapper func(string) bool) (string, bool) {
	names := make(map[int]string, len(procs))
	children := make(map[int][]int)
	for _, p := range procs {
		names[p.PID] = p.Name
		children[p.PPID] = append(children[p.PPID], p.PID)
	}
	node := panePID
	name, ok := names[node]
	if !ok {
		return "", false
	}
	if !wrapper(name) {
		// The pane's shell, which started the wrapper.
		kids := children[node]
		if len(kids) != 1 || !wrapper(names[kids[0]]) {
			return "", false
		}
		node = kids[0]
	}
	for wrapper(names[node]) {
		kids := children[node]
		if len(kids) != 1 {
			return "", false
		}
		node = kids[0]
	}
	return names[node], true
}
