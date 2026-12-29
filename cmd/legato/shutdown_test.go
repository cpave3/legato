package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type panickingModel struct{}

func (panickingModel) Init() tea.Cmd { return func() tea.Msg { return "start" } }
func (panickingModel) View() string  { return "" }
func (panickingModel) Update(tea.Msg) (tea.Model, tea.Cmd) {
	panic("update failed")
}

func TestRunProgramKeepsTheTraceBubbleTeaRecovers(t *testing.T) {
	// Sequential because we capture the process logger.
	var buf bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&buf)
	p := tea.NewProgram(tracedModel{panickingModel{}}, tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutSignalHandler())
	err := runProgram(p, nil)
	if !errors.Is(err, tea.ErrProgramPanic) || !strings.Contains(buf.String(), "update failed") || !strings.Contains(buf.String(), "shutdown_test.go:") {
		t.Fatalf("caught panic: %v, log %q", err, buf.String())
	}
}

func TestHostExitOnSignal(t *testing.T) {
	if os.Getenv("LEGATO_TEST_SIGNAL") != "" {
		signals := hostSignals()
		sig := syscall.SIGTERM
		if os.Getenv("LEGATO_TEST_SIGNAL") == "SIGHUP" {
			sig = syscall.SIGHUP
		}
		stopped := make(chan struct{})
		err := runHTTPServer(signals, func() error {
			if err := syscall.Kill(os.Getpid(), sig); err != nil {
				return err
			}
			<-stopped
			return nil
		}, func(context.Context) error {
			close(stopped)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Parallel()
	for _, sig := range []string{"SIGHUP", "SIGTERM"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestHostExitOnSignal$", "-test.timeout=10s", "-test.v")
		cmd.Env = append(os.Environ(), "LEGATO_TEST_SIGNAL="+sig)
		out, err := cmd.CombinedOutput()
		if err != nil || strings.Count(string(out), "serve stopping") != 1 || !strings.Contains(string(out), sig) {
			t.Errorf("%s child: %v, output %s", sig, err, out)
		}
	}
}

func TestRunProgramRecordsWhyTheTUIStopped(t *testing.T) {
	// Sequential because we capture the process logger.
	defer log.SetOutput(log.Writer())
	for _, tc := range []struct {
		signal os.Signal
		cause  error
		want   string
	}{
		{nil, nil, "quit"},
		{nil, syscall.EIO, syscall.EIO.Error()},
		{nil, tea.ErrProgramPanic, tea.ErrProgramPanic.Error()},
		{syscall.SIGHUP, nil, "SIGHUP"},
		{syscall.SIGTERM, nil, "SIGTERM"},
	} {
		var buf bytes.Buffer
		log.SetOutput(&buf)
		p := &blockingProgram{quit: make(chan struct{})}
		signals := make(chan os.Signal, 1)
		if tc.signal != nil {
			signals <- tc.signal
		} else {
			if tc.cause != nil {
				p.runError = fmt.Errorf("%w: %w", tea.ErrProgramKilled, tc.cause)
			}
			p.stop()
		}
		err := runProgram(p, signals)
		if !errors.Is(err, tc.cause) || strings.Count(buf.String(), "TUI stopping") != 1 || !strings.Contains(buf.String(), tc.want) {
			t.Errorf("want %q, got error %v and log %q", tc.want, err, buf.String())
		}
	}
}

type blockingProgram struct {
	quit       chan struct{}
	ignoreQuit bool
	killCalls  chan struct{}
	runError   error
}

func (p *blockingProgram) Run() (tea.Model, error) {
	<-p.quit
	return nil, p.runError
}

func (p *blockingProgram) Quit() {
	if p.ignoreQuit {
		return
	}
	p.stop()
}

func (p *blockingProgram) Kill() {
	if p.killCalls != nil {
		select {
		case p.killCalls <- struct{}{}:
		default:
		}
	}
	p.stop()
}

func (p *blockingProgram) stop() {
	select {
	case <-p.quit:
	default:
		close(p.quit)
	}
}

func TestRunProgramQuitsOnTerminationSignal(t *testing.T) {
	t.Parallel()
	program := &blockingProgram{quit: make(chan struct{})}
	signals := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- runProgram(program, signals) }()
	signals <- syscall.SIGTERM
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("program did not quit after termination signal")
	}
}

func TestRunProgramKillsAfterGracefulQuitTimeout(t *testing.T) {
	t.Parallel()
	program := &blockingProgram{quit: make(chan struct{}), ignoreQuit: true, killCalls: make(chan struct{}, 1), runError: tea.ErrProgramKilled}
	signals := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- runProgramWithTimeout(program, signals, 20*time.Millisecond) }()
	signals <- syscall.SIGTERM

	select {
	case <-program.killCalls:
	case <-time.After(time.Second):
		t.Fatal("program was not killed after graceful quit timeout")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("runProgram remained blocked after kill")
	}
}

func TestStopWithTimeoutProvidesBoundedContext(t *testing.T) {
	t.Parallel()
	var hadDeadline bool
	err := stopWithTimeout(50*time.Millisecond, func(ctx context.Context) error {
		_, hadDeadline = ctx.Deadline()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !hadDeadline {
		t.Fatal("stop context had no deadline")
	}
}
