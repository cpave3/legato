// Package clonehook runs an operator's clone hook, a shell script, on the
// host and puts the files it wrote into a clone. It knows nothing of Legato.
//
// The hook runs outside any sandbox, as the operator, so it never runs in,
// reads through or writes through the clone: a branch's committed links
// (.env.local -> ~/.bashrc) and scripts would take the host. It runs in an
// empty folder of its own and writes its files there; Place then copies the
// regular files into the clone through os.Root, replacing a link rather than
// following it, and only where the clone's git ignores the file.
package clonehook

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// MaxLog is the most of a hook's output its log keeps: the start and the
// end, with a line saying how much was cut between them.
const MaxLog = 1 << 20

// waitDelay is how long a hook that has exited may hold its output open
// through a child it left running.
const waitDelay = 2 * time.Second

// Options says where and how a hook runs.
type Options struct {
	// OutDir is the folder the hook runs in and writes its files to, as
	// $LEGATO_HOOK_OUT. Run empties it first and makes it 0700.
	OutDir string
	// LogPath is the file the hook's output (stdout and stderr) goes to,
	// 0600, replaced on each run. Its output goes nowhere else.
	LogPath string
	// Env is the hook's whole environment; Run adds LEGATO_HOOK_OUT.
	Env []string
	// Timeout is how long the hook may run before it is killed with every
	// process in its group.
	Timeout time.Duration
}

// Result is how a hook ended.
type Result struct {
	ExitCode int
	TimedOut bool
	Duration time.Duration
}

// OK reports whether the hook exited 0 in time.
func (r Result) OK() bool { return r.ExitCode == 0 && !r.TimedOut }

// Run runs script with sh -c in opt.OutDir. The error is one that kept it
// from running (or its log from being written); a script that fails is a
// Result with its exit code.
func Run(ctx context.Context, script string, opt Options) (Result, error) {
	if err := os.RemoveAll(opt.OutDir); err != nil {
		return Result{}, fmt.Errorf("emptying the hook's folder: %w", err)
	}
	if err := os.MkdirAll(opt.OutDir, 0o700); err != nil {
		return Result{}, fmt.Errorf("making the hook's folder: %w", err)
	}
	if err := os.Chmod(opt.OutDir, 0o700); err != nil {
		return Result{}, err
	}
	logFile, err := os.OpenFile(opt.LogPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return Result{}, fmt.Errorf("opening the hook's log: %w", err)
	}
	defer logFile.Close()
	if err := logFile.Chmod(0o600); err != nil {
		return Result{}, err
	}
	out := newCappedLog(logFile, MaxLog)

	if opt.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opt.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	cmd.Dir = opt.OutDir
	cmd.Env = append(append([]string(nil), opt.Env...), "LEGATO_HOOK_OUT="+opt.OutDir)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = waitDelay

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("starting the hook: %w", err)
	}
	waitErr := cmd.Wait()
	// Whatever the hook left running goes with it.
	_ = killGroup(cmd)
	res := Result{Duration: time.Since(start), TimedOut: ctx.Err() != nil}
	if closeErr := out.Close(); closeErr != nil {
		return res, fmt.Errorf("writing the hook's log: %w", closeErr)
	}
	var exit *exec.ExitError
	switch {
	case res.TimedOut:
		res.ExitCode = -1
	case waitErr == nil, errors.Is(waitErr, exec.ErrWaitDelay):
		res.ExitCode = cmd.ProcessState.ExitCode()
	case errors.As(waitErr, &exit):
		res.ExitCode = exit.ExitCode()
	default:
		return res, fmt.Errorf("running the hook: %w", waitErr)
	}
	return res, nil
}

func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
