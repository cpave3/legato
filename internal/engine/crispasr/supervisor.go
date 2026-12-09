package crispasr

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Launch is one way to run the server: a binary, a model and how.
type Launch struct {
	Binary string
	Model  string
	// Language is passed as -l: a code, or auto.
	Language string
	// Threads is -t; 4 when 0.
	Threads int
	// NoGPU passes --no-gpu.
	NoGPU bool
	// Label names the launch in logs and states, such as "vulkan" or "cpu".
	Label string
	// Env is added to the process's environment.
	Env []string
}

// Args are the server's arguments for port.
func (l Launch) Args(port int) []string {
	threads := l.Threads
	if threads <= 0 {
		threads = 4
	}
	lang := l.Language
	if lang == "" {
		lang = "auto"
	}
	args := []string{"--server", "--host", "127.0.0.1", "--port", strconv.Itoa(port),
		"--backend", "cohere_v2", "-m", l.Model, "-l", lang, "-t", strconv.Itoa(threads)}
	if l.NoGPU {
		args = append(args, "--no-gpu")
	}
	return args
}

// The states a supervisor reports.
const (
	StateStopped    = "stopped"
	StateStarting   = "starting"
	StateReady      = "ready"
	StateRestarting = "restarting"
	StateFailed     = "failed"
)

// State is where the supervisor's server stands.
type State struct {
	State string `json:"state"`
	// Label is the launch running or tried last; Fallback whether it is
	// not the first.
	Label    string `json:"label"`
	Fallback bool   `json:"fallback"`
	// FallbackReason is why the launch before it was given up.
	FallbackReason string `json:"fallback_reason,omitempty"`
	// URL is the server's address while it is ready.
	URL       string `json:"url,omitempty"`
	LastError string `json:"last_error,omitempty"`
	Restarts  int    `json:"restarts"`
}

// Supervisor runs a CrispASR server on 127.0.0.1 on a free port, checks
// its health, restarts it with a growing pause when it dies or stops
// answering, and stops it when Run's context ends. A launch that never
// becomes ready FallbackAfter times in a row is given up for the next one
// (a GPU build whose driver is missing, for the CPU build).
type Supervisor struct {
	Launches []Launch
	// Logf receives the server's output, a line at a time, and the
	// supervisor's own notes; dropped when nil.
	Logf func(format string, args ...any)
	// StartTimeout is how long a server has to load its model and answer
	// /health; 3 minutes when 0.
	StartTimeout time.Duration
	// HealthEvery is how often a ready server is checked; 10s when 0.
	HealthEvery time.Duration
	// Backoff is the pause before restart n (from 1); doubling from 1s up
	// to a minute when nil.
	Backoff func(n int) time.Duration
	// FallbackAfter is how many failed starts in a row give a launch up;
	// 2 when 0.
	FallbackAfter int
	// PIDFile, when set, holds the running server's PID, so a server left
	// by a supervisor that died is stopped by the next.
	PIDFile string

	mu    sync.Mutex
	state State
}

// State is where the server stands now.
func (s *Supervisor) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.State == "" {
		return State{State: StateStopped}
	}
	return s.state
}

func (s *Supervisor) set(f func(*State)) {
	s.mu.Lock()
	f(&s.state)
	s.mu.Unlock()
}

func (s *Supervisor) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// Run supervises until ctx ends, then stops the server and returns.
func (s *Supervisor) Run(ctx context.Context) {
	if len(s.Launches) == 0 {
		s.set(func(st *State) { *st = State{State: StateFailed, LastError: "nothing to run"} })
		<-ctx.Done()
		return
	}
	s.stopLeftover()
	idx, fails, restarts := 0, 0, 0
	for ctx.Err() == nil {
		l := s.Launches[idx]
		s.set(func(st *State) {
			st.State, st.Label, st.Fallback, st.URL = StateStarting, l.Label, idx > 0, ""
		})
		readyAt, err := s.runOnce(ctx, l)
		if ctx.Err() != nil {
			break
		}
		if !readyAt.IsZero() {
			fails = 0
			if time.Since(readyAt) > time.Minute {
				restarts = 0
			}
		} else {
			fails++
		}
		s.logf("[voice local] the %s runtime stopped: %v", l.Label, err)
		after := s.FallbackAfter
		if after <= 0 {
			after = 2
		}
		if readyAt.IsZero() && fails >= after && idx+1 < len(s.Launches) {
			next := s.Launches[idx+1]
			s.logf("[voice local] warning: the %s runtime failed to start %d times (%v); falling back to %s", l.Label, fails, err, next.Label)
			idx, fails, restarts = idx+1, 0, 0
			s.set(func(st *State) { st.FallbackReason = fmt.Sprintf("the %s runtime failed to start: %v", l.Label, err) })
			continue
		}
		restarts++
		state := StateRestarting
		if readyAt.IsZero() {
			state = StateFailed
		}
		s.set(func(st *State) {
			st.State, st.URL, st.LastError = state, "", err.Error()
			st.Restarts++
		})
		select {
		case <-ctx.Done():
		case <-time.After(s.backoff(restarts)):
		}
	}
	s.set(func(st *State) { st.State, st.URL = StateStopped, "" })
}

func (s *Supervisor) backoff(n int) time.Duration {
	if s.Backoff != nil {
		return s.Backoff(n)
	}
	d := time.Second << min(n-1, 6)
	return min(d, time.Minute)
}

// runOnce starts l, waits for it to be ready and watches it until it ends,
// stops answering or ctx ends. It returns when it became ready (zero if it
// never did) and why it ended.
func (s *Supervisor) runOnce(ctx context.Context, l Launch) (time.Time, error) {
	port, err := freePort()
	if err != nil {
		return time.Time{}, err
	}
	p, err := startProcess(l, port, func(line string) {
		if strings.TrimSpace(line) != "" && !noisy(line) {
			s.logf("[voice local] %s", line)
		}
	})
	if err != nil {
		return time.Time{}, fmt.Errorf("runtime could not start: %w", err)
	}
	s.writePID(p.pid)
	defer s.removePID()
	defer p.stop(5 * time.Second)
	client := &Client{BaseURL: "http://127.0.0.1:" + strconv.Itoa(port), HTTP: &http.Client{}}
	if err := s.waitReady(ctx, p, client); err != nil {
		return time.Time{}, err
	}
	readyAt := time.Now()
	s.logf("[voice local] the %s runtime is ready on %s", l.Label, client.BaseURL)
	s.set(func(st *State) { st.State, st.URL, st.LastError = StateReady, client.BaseURL, "" })
	return readyAt, s.watch(ctx, p, client)
}

// waitReady waits for the server to answer /health, until it exits,
// StartTimeout passes or ctx ends.
func (s *Supervisor) waitReady(ctx context.Context, p *process, client *Client) error {
	timeout := s.StartTimeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	deadline := time.After(timeout)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for health(ctx, client) != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
			return p.exitError()
		case <-deadline:
			return fmt.Errorf("the model did not load within %s", timeout)
		case <-tick.C:
		}
	}
	return nil
}

// watch checks a ready server's health until it exits, misses three
// checks in a row or ctx ends, and says why it stopped.
func (s *Supervisor) watch(ctx context.Context, p *process, client *Client) error {
	every := s.HealthEvery
	if every <= 0 {
		every = 10 * time.Second
	}
	check := time.NewTicker(every)
	defer check.Stop()
	missed := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
			return p.exitError()
		case <-check.C:
		}
		// A long transcription can hold the one worker: three checks
		// before calling the server stuck.
		if err := health(ctx, client); err == nil {
			missed = 0
		} else if missed++; missed >= 3 {
			return fmt.Errorf("runtime stopped answering: %w", err)
		}
	}
}

func health(ctx context.Context, c *Client) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return c.Health(ctx)
}

// noisy is output not worth Legato's log: a line per tensor at each load.
func noisy(line string) bool {
	return strings.HasPrefix(line, "repack: ")
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// process is a started server.
type process struct {
	pid  int
	done chan struct{}
	mu   sync.Mutex
	exit error
	last []string
}

const keepLines = 5

func startProcess(l Launch, port int, line func(string)) (*process, error) {
	p := &process{done: make(chan struct{})}
	started := make(chan error, 1)
	go func() {
		// Never unlocked: Pdeathsig follows the thread that started the
		// child, so the thread ends with it.
		runtime.LockOSThread()
		cmd := exec.Command(l.Binary, l.Args(port)...)
		cmd.Env = append(os.Environ(), l.Env...)
		cmd.SysProcAttr = sysProcAttr()
		cmd.Stdin = nil
		out, err := cmd.StdoutPipe()
		if err != nil {
			started <- err
			return
		}
		cmd.Stderr = cmd.Stdout
		if err := cmd.Start(); err != nil {
			started <- err
			return
		}
		p.pid = cmd.Process.Pid
		started <- nil
		p.read(out, line)
		err = cmd.Wait()
		p.mu.Lock()
		p.exit = err
		p.mu.Unlock()
		close(p.done)
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	return p, nil
}

func (p *process) read(r io.Reader, line func(string)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 64<<10)
	for sc.Scan() {
		text := sc.Text()
		p.mu.Lock()
		if strings.TrimSpace(text) != "" && !noisy(text) {
			p.last = append(p.last, text)
			if len(p.last) > keepLines {
				p.last = p.last[1:]
			}
		}
		p.mu.Unlock()
		line(text)
	}
	_, _ = io.Copy(io.Discard, r)
}

// exitError says how the process ended, with its last line of output.
func (p *process) exitError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	why := "it exited"
	var ee *exec.ExitError
	switch {
	case errors.As(p.exit, &ee):
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			why = "it was killed by " + ws.Signal().String()
		} else {
			why = fmt.Sprintf("it exited with code %d", ee.ExitCode())
		}
	case p.exit != nil:
		why = p.exit.Error()
	}
	if n := len(p.last); n > 0 {
		return fmt.Errorf("runtime exited: %s: %s", why, p.last[n-1])
	}
	return fmt.Errorf("runtime exited: %s", why)
}

// stop sends SIGTERM to the process group, then SIGKILL after grace.
func (p *process) stop(grace time.Duration) {
	select {
	case <-p.done:
		return
	default:
	}
	_ = signalGroup(p.pid, syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(grace):
		_ = signalGroup(p.pid, syscall.SIGKILL)
		<-p.done
	}
}

func signalGroup(pid int, sig syscall.Signal) error {
	if err := syscall.Kill(-pid, sig); err == nil {
		return nil
	}
	return syscall.Kill(pid, sig)
}

func (s *Supervisor) writePID(pid int) {
	if s.PIDFile != "" {
		_ = os.WriteFile(s.PIDFile, []byte(strconv.Itoa(pid)), 0o600)
	}
}

func (s *Supervisor) removePID() {
	if s.PIDFile != "" {
		_ = os.Remove(s.PIDFile)
	}
}

// stopLeftover stops a server a supervisor that died left running, when
// its PID still names a CrispASR server.
func (s *Supervisor) stopLeftover() {
	if s.PIDFile == "" {
		return
	}
	raw, err := os.ReadFile(s.PIDFile)
	if err != nil {
		return
	}
	defer s.removePID()
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 1 || syscall.Kill(pid, 0) != nil {
		return
	}
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return
	}
	line := string(out)
	if !strings.Contains(line, "--server") || !strings.Contains(line, "cohere_v2") {
		return
	}
	s.logf("[voice local] stopping a runtime an earlier Legato left running (pid %d)", pid)
	_ = signalGroup(pid, syscall.SIGTERM)
	for i := 0; i < 50 && syscall.Kill(pid, 0) == nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	_ = signalGroup(pid, syscall.SIGKILL)
}
