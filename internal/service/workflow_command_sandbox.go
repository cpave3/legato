package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/gitrepo"
)

// A command.run step's command (LEG-1033) runs in a plugin action's
// sandbox, with what a command needs beyond it: its checkout (writable
// when it is the step's own clone, read-only when it is an earlier step's
// folder), the operator's toolchains read-only and on its PATH, and an out
// folder in its own /tmp. No network, no broker, no credential, no SSH
// agent, no Docker, nothing of the operator's environment and none of
// their caches: a pull request's code may run in it.

// CommandStepOut is where a command's sandbox shows its out folder
// (LEGATO_STEP_OUT): inside its own /tmp, which the host reads after.
const CommandStepOut = "/tmp/legato-step-out"

// commandScratchPrefix starts the scratch folder of a command's sandbox.
const commandScratchPrefix = "command-"

// commandToolchainBins are the toolchain folders of the home folder a
// command finds programs in, before the system's.
var commandToolchainBins = []string{".local/bin", "go/bin", ".cargo/bin"}

// SandboxedCommand is one command to run in a sandbox.
type SandboxedCommand struct {
	// Dir is where it runs: a checkout or a folder.
	Dir string
	// ReadOnly shows Dir read-only: an earlier step's folder, which the
	// command must not change.
	ReadOnly bool
	// JobDir is Dir when it is a job clone in Legato's data folder, the one
	// part of that folder the sandbox may see, and RepoCache the cached
	// repository it borrows objects from, read-only; both "" for a folder
	// elsewhere.
	JobDir, RepoCache string
	Script            string
	Env               map[string]string
	Timeout           time.Duration
}

// CommandRunResult is how a sandboxed command went.
type CommandRunResult struct {
	ExitCode       int
	Stdout, Stderr string
	Truncated      bool
	TimedOut       bool
	// OutDir is a host folder holding what the command wrote to
	// LEGATO_STEP_OUT; the caller removes it.
	OutDir string
}

// CommandSandbox runs commands sandboxed.
type CommandSandbox interface {
	RunCommand(ctx context.Context, command SandboxedCommand) (*CommandRunResult, error)
}

// ErrCommandSandbox is a command that cannot run because this machine has
// no sandbox to run it in.
var ErrCommandSandbox = errors.New("commands run only in Legato's sandbox, which this machine does not have")

// RunCommand runs a command in a sandbox of its own and waits for it; it
// stops when ctx ends or the command's time is up.
func (s PluginSandbox) RunCommand(ctx context.Context, command SandboxedCommand) (*CommandRunResult, error) {
	if err := s.commandSandboxAvailable(); err != nil {
		return nil, err
	}
	in, err := s.commandInput(command)
	if err != nil {
		return nil, err
	}
	scratch, out, err := makeCommandScratch(in)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := scratch.Remove(in.ExecutionID); err != nil {
			log.Printf("workflows: removing a command's scratch folder: %v", err)
		}
	}()
	argv, err := s.commandArgv(in, command)
	if err != nil {
		return nil, err
	}
	run, err := runAction(ctx, "command", argv, nil, command.Timeout)
	if err != nil {
		return nil, err
	}
	kept, err := keepCommandOut(scratch, in.ExecutionID, out)
	if err != nil {
		return nil, err
	}
	return &CommandRunResult{ExitCode: run.ExitCode, Stdout: run.Stdout, Stderr: run.Stderr, Truncated: run.Truncated, TimedOut: run.TimedOut, OutDir: kept}, nil
}

// commandSandboxAvailable is ErrCommandSandbox when there is no sandbox
// to run a command in.
func (s PluginSandbox) commandSandboxAvailable() error {
	if s.Backend == nil {
		return ErrCommandSandbox
	}
	if err := s.Backend.Available(); err != nil {
		return fmt.Errorf("%w: %w", ErrCommandSandbox, err)
	}
	return nil
}

// makeCommandScratch makes a command's empty home and /tmp, with the out
// folder in its /tmp, and removes what crashed commands left.
func makeCommandScratch(in SandboxPlanInput) (SandboxScratch, string, error) {
	scratch, err := makePluginScratch(in)
	if err != nil {
		return scratch, "", err
	}
	sweepCommandScratch(scratch)
	out := filepath.Join(scratch.Tmp(in.ExecutionID), filepath.Base(CommandStepOut))
	return scratch, out, os.MkdirAll(out, 0o700)
}

// commandArgv is the command wrapped in its sandbox, with its environment.
func (s PluginSandbox) commandArgv(in SandboxPlanInput, command SandboxedCommand) ([]string, error) {
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		return nil, err
	}
	plan.Setenv["HOME"], plan.Setenv["GIT_OPTIONAL_LOCKS"], plan.Setenv["PATH"] = in.Home, "0", commandPath(in.Home)
	maps.Copy(plan.Setenv, command.Env)
	plan.Setenv["LEGATO_STEP_OUT"] = CommandStepOut
	return s.Backend.Wrap(plan, []string{"/bin/sh", "-c", command.Script})
}

// keepCommandOut moves the out folder out of the scratch, which goes when
// the command ends: the caller reads it, then removes its parent.
func keepCommandOut(scratch SandboxScratch, executionID, out string) (string, error) {
	kept, err := os.MkdirTemp(filepath.Dir(scratch.Dir(executionID)), commandScratchPrefix+"out-")
	if err == nil {
		err = os.Rename(out, filepath.Join(kept, "out"))
	}
	if err != nil {
		return "", fmt.Errorf("keeping the command's out folder: %w", err)
	}
	return filepath.Join(kept, "out"), nil
}

// commandPath is a command's PATH: the toolchains it is shown, then the
// system's folders.
func commandPath(home string) string {
	var dirs []string
	for _, rel := range commandToolchainBins {
		dirs = append(dirs, filepath.Join(home, rel))
	}
	for _, dir := range systemToolchains {
		dirs = append(dirs, filepath.Join(dir, "bin"))
	}
	return strings.Join(append(dirs, pluginPath), ":")
}

// commandInput is the plan's input for a command: an action's sandbox,
// with its folder and the toolchains.
func (s PluginSandbox) commandInput(command SandboxedCommand) (SandboxPlanInput, error) {
	base := s.Base
	id, err := pluginScratchID()
	if err != nil {
		return SandboxPlanInput{}, err
	}
	id = commandScratchPrefix + strings.TrimPrefix(id, pluginScratchPrefix)
	in := SandboxPlanInput{
		Home: base.Home, DataDir: base.DataDir, ConfigPath: base.ConfigPath, XDGConfigHome: base.XDGConfigHome, RuntimeDir: base.RuntimeDir, ScratchDir: base.ScratchDir,
		SkillsDir: base.SkillsDir, ManagedHooksDir: base.ManagedHooksDir, PluginsDir: base.PluginsDir,
		AgentState: s.agentState(), FS: base.FS,
		ExecutionID: id, WorkDir: command.Dir, ReadOnlyCheckout: command.ReadOnly, Action: true, JobDir: command.JobDir, RepoCache: command.RepoCache,
	}
	if place, err := gitrepo.PlaceOf(command.Dir); err == nil && place.Checkout == filepath.Clean(command.Dir) {
		in.GitCommonDir = place.GitDir
	}
	// A folder that holds the home folder holds every secret in it.
	home := HostFS{}.Real(in.Home)
	if within(home, HostFS{}.Real(command.Dir)) {
		return SandboxPlanInput{}, fmt.Errorf("%s holds the home folder: a command may not run there", command.Dir)
	}
	for _, rel := range toolchainsRO {
		path := filepath.Join(in.Home, rel)
		if _, err := os.Stat(path); err == nil {
			in.Extra = append(in.Extra, SandboxPath{Path: path, Access: "read"})
		}
	}
	for _, path := range systemToolchains {
		if _, err := os.Stat(path); err == nil {
			in.Extra = append(in.Extra, SandboxPath{Path: path, Access: "read"})
		}
	}
	return in, nil
}

// commandScratchAge is when a command's scratch folder, or its kept out
// folder, that a crash left is removed: well past the longest command.
const commandScratchAge = 2*time.Hour + pluginScratchAge

// sweepCommandScratch removes what crashed commands left of their scratch
// and out folders.
func sweepCommandScratch(scratch SandboxScratch) {
	entries, err := os.ReadDir(scratch.Root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !entry.IsDir() || !strings.HasPrefix(entry.Name(), commandScratchPrefix) || time.Since(info.ModTime()) <= commandScratchAge {
			continue
		}
		if strings.HasPrefix(entry.Name(), commandScratchPrefix+"out-") {
			_ = os.RemoveAll(filepath.Join(scratch.Root, entry.Name()))
		} else {
			_ = scratch.Remove(entry.Name())
		}
	}
}
