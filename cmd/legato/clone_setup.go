package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/cpave3/legato/internal/engine/clonesetup"
)

// cloneSetupStatusFile holds how a clone's setup ended, as the pane's shell
// writes it when Legato runs the setup there.
const cloneSetupStatusFile = "legato-setup.status"

// cloneSetupLog is the log of a clone's setup, in its .git, so it is never
// part of the work.
const cloneSetupLog = "legato-setup.log"

// noteSetupFailure records a failed setup on the task. It runs
// `legato task note`, which the sandbox forwards to the host Legato.
var noteSetupFailure = func(taskID, text string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return exec.Command(exe, "task", "note", taskID, text).Run()
}

// recordCloneSetup leaves how a clone's setup ended in its .git.
func recordCloneSetup(dir string, setupErr error) {
	status := "0\n"
	if setupErr != nil {
		status = fmt.Sprintf("%d\n", exitInternal)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", cloneSetupStatusFile), []byte(status), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "legato: recording how the setup ended: %v\n", err)
	}
}

// runCloneSetupCmd runs the setup commands of the clone in the working
// directory (its .legato.toml, else its .yggdrasil.toml's post_create
// hooks, else those of the main checkout it was provisioned from). Legato runs it in a fresh clone's pane, in the agent's sandbox,
// before the agent tool starts. What the commands write goes to the
// terminal and to .git/legato-setup.log; a failure is noted on the task.
func runCloneSetupCmd(args []string) int {
	const command = "clone setup"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("clone", "setup"))
	if parseErr != nil {
		return renderCommandError(command, parseErr, false)
	}
	if len(parsed.Positionals) != 0 {
		return renderCommandError(command, usageError("unexpected_argument", "clone setup accepts no positional arguments"), false)
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "legato: %v\n", err)
		return exitEnvironment
	}
	if ran, err := runCloneSetup(dir, parsed.Values["base"], parsed.Values["primary"], os.Stdout); ran && err != nil {
		return exitInternal // the setup failed; the agent still starts
	}
	return exitOK
}

// runCloneSetup runs the setup commands of the clone at dir, what they write
// going to terminal and to the log. ran is false with none to run. A failure
// is noted on the session's task, and returned naming the log.
func runCloneSetup(dir, base, primary string, terminal io.Writer) (ran bool, err error) {
	setup, err := clonesetup.LoadCommands(dir)
	if errors.Is(err, clonesetup.ErrNoSetup) || (err == nil && len(setup.Run) == 0) {
		return false, nil
	}
	out, logPath, closeLog := cloneSetupOutput(dir, terminal)
	defer closeLog()
	if err == nil {
		fmt.Fprintf(out, "legato: setting up this clone from %s\n", setup.File)
		err = clonesetup.Run(context.Background(), setup.Run, clonesetup.RunOptions{Dir: dir, Base: base, Primary: primary, Out: out})
	}
	recordCloneSetup(dir, err)
	if err == nil {
		fmt.Fprintln(out, "legato: this clone is set up")
		return true, nil
	}
	fmt.Fprintf(out, "legato: setting up this clone failed: %v\n", err)
	failure := fmt.Sprintf("Setting up the clone at %s failed: %v.", dir, err)
	if logPath != "" {
		failure += " Its output is in " + logPath + "."
	}
	if taskID := os.Getenv("LEGATO_TASK_ID"); taskID != "" {
		if noteErr := noteSetupFailure(taskID, "[legato clone setup] "+failure); noteErr != nil {
			fmt.Fprintf(os.Stderr, "legato: noting the failure on %s: %v\n", taskID, noteErr)
		}
	}
	return true, errors.New(failure)
}

// cloneSetupOutput is where a setup's commands write: the terminal and the
// log in the clone's .git, whose path is "" when it cannot be written.
func cloneSetupOutput(dir string, terminal io.Writer) (out io.Writer, logPath string, closeLog func()) {
	logPath = filepath.Join(dir, ".git", cloneSetupLog)
	logFile, err := os.Create(logPath)
	if err != nil {
		return terminal, "", func() {}
	}
	return io.MultiWriter(terminal, logFile), logPath, func() { _ = logFile.Close() }
}
