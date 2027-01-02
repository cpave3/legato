package service

import (
	"context"
	"fmt"
	"log"
	"maps"
	"os"

	gitpkg "github.com/cpave3/legato/internal/engine/git"
)

// mustBeSandboxed says whether the kind of agent runs in Legato's sandbox
// even when the operator asked for it not to.
func (s *agentSpawn) mustBeSandboxed() bool {
	opt := s.opt
	return opt.Unattended || opt.ReadOnlyCheckout || opt.Blind || opt.ParentTaskID != "" || opt.SubtaskID != "" || opt.WorkflowRunID != ""
}

// buildSandbox decides whether the agent runs in Legato's sandbox, and
// builds it.
func (s *agentSpawn) buildSandbox(ctx context.Context) error {
	opt := s.opt
	s.sandboxed = s.a.sandbox != nil && (!opt.Unsandboxed || s.mustBeSandboxed())
	if !s.sandboxed {
		return nil
	}
	if !opt.DockerHostNetwork && s.repoGrantsHostNetwork() {
		// Recorded on the session too, so the agent is shown with it.
		s.opt.DockerHostNetwork = true
		opt = s.opt
	}
	if s.brokerMissing != nil {
		// Every legato command in the sandbox goes through the broker: an
		// agent without it could not even end its workflow step (LEG-668).
		return s.brokerMissing
	}
	var engram SandboxEngram
	if s.engram.booted() {
		engram = SandboxEngram{Binary: s.engram.Binary, Store: s.engram.Store}
	}
	mounts := append(append([]Resource(nil), s.resources...), s.hookMounts...)
	var blind *SandboxBlind
	if opt.Blind {
		blind = &SandboxBlind{Repository: opt.BlindRepository}
	}
	prefix, sockets, err := s.a.sandboxPrefix(ctx, sandboxLaunch{
		taskID: s.taskID, attributionTaskID: s.execution.TaskID, executionID: s.executionID, agentKind: s.agentKind,
		workDir: s.workDir, env: s.env, resources: mounts,
		readOnly: opt.ReadOnlyCheckout, throwaway: opt.ThrowawayCheckout, dockerHostNetwork: opt.DockerHostNetwork,
		engram: engram, blind: blind, evalTrial: opt.EvalMark != "",
	})
	if err != nil {
		return fmt.Errorf("Legato's sandbox: %w", err)
	}
	s.sandboxPrefix, s.sandboxSockets = prefix, sockets
	return nil
}

// openTmux makes the agent's tmux session: Legato's status line, then the
// user's options, which override it.
func (s *agentSpawn) openTmux(ctx context.Context, width, height int) error {
	a := s.a
	s.envVars = make([]string, 0, len(s.env))
	for k, v := range s.env {
		s.envVars = append(s.envVars, k+"="+v)
	}
	// Snapshot ordinary repository HEAD before the agent starts. Review sync can
	// then import only this session's commits even when no task worktree exists.
	// A named slot's agent is not the task's author: its session is not one.
	if !s.named && gitpkg.IsRepository(ctx, s.workDir) {
		if err := NewReviewService(a.store, nil, nil).BeginCapture(ctx, s.taskID, s.workDir); err != nil && s.opt.ParentTaskID == "" {
			log.Printf("starting review capture for %s: %v", s.taskID, err)
		}
	}
	if err := a.tmux.Spawn(s.sessionName, s.workDir, width, height, s.envVars...); err != nil {
		return fmt.Errorf("spawning tmux session: %w", err)
	}
	s.tmuxStarted = true
	for k, v := range s.statusLine() {
		if err := a.tmux.SetOption(s.sessionName, k, v); err != nil {
			return fmt.Errorf("setting tmux status option %s: %w", k, err)
		}
	}
	for k, v := range a.tmuxOptions {
		if err := a.tmux.SetOption(s.sessionName, k, v); err != nil {
			return fmt.Errorf("setting tmux option %s: %w", k, err)
		}
	}
	return nil
}

// statusLine is Legato's tmux status line for the agent.
func (s *agentSpawn) statusLine() map[string]string {
	binary := s.a.binaryPath
	if binary == "" {
		return nil
	}
	right := fmt.Sprintf("#(%s agent summary --exclude %s)", binary, s.taskID)
	if s.opt.ParentTaskID != "" {
		right = fmt.Sprintf("#(%s agent status %s --format tmux)", binary, s.taskID)
	}
	return map[string]string{
		"status-right":    right,
		"status-interval": "5",
		"status-style":    "bg=colour235,fg=colour245",
		"status-left":     "",
	}
}

// launch runs the agent in the session just made. The launch is the pane's
// own process (LEG-689). One tmux refuses is an error like any other here: an
// agent that never started is not left as a silent shell. When a brief file
// was written, the agent is then kicked off with a short pointer to read it;
// this is more robust than streaming the brief through send-keys because the
// brief is in the agent's filesystem and survives any terminal or shell
// escaping pitfalls.
func (s *agentSpawn) launch(ctx context.Context) error {
	// Capture the lockfile baseline before launching Chimera. Fast agents can
	// write their lockfile synchronously as they launch; taking this
	// snapshot in the discovery goroutine would incorrectly classify it as old.
	var lockfiles map[string]bool
	if s.agentKind == "chimera" {
		lockfiles = snapshotChimeraLockfiles()
	}
	// The adapter is told its tool runs in the sandbox (Chimera then
	// drops its own Docker sandbox) and any launch-scoped provider override;
	// the pane's shell is not.
	toolEnv := s.env
	if s.sandboxed || s.modelProvider != "" {
		toolEnv = maps.Clone(s.env)
		if s.sandboxed {
			toolEnv["LEGATO_SANDBOXED"] = "1"
			// Which sandbox: an agent tool whose own sandbox cannot run inside
			// it (Seatbelt cannot be nested) turns its own off.
			if s.a.sandbox.Backend != nil {
				toolEnv["LEGATO_SANDBOX_BACKEND"] = s.a.sandbox.Backend.Name()
			}
		}
		if s.modelProvider != "" {
			toolEnv["LEGATO_MODEL_PROVIDER"] = s.modelProvider
		}
	}
	setup := s.cloneSetupLine()
	if tool := s.toolCommand(toolEnv); tool != "" {
		if err := s.launchTool(ctx, joinShellLines(setup, tool), toolEnv); err != nil {
			return err
		}
	} else if _, ok := s.adapter.(LaunchCommandAdapter); !ok {
		if err := s.launchShell(ctx, setup); err != nil {
			return err
		}
	}
	// Discover the Chimera lockfile for Chimera agents. The lockfile is
	// written by the interactive command after the server starts; we poll
	// for it asynchronously so spawn doesn't block on the agent's boot.
	// The endpoint and session ID are persisted on the agent session row
	// so the web UI can proxy the SSE stream and send follow-ups via HTTP.
	// Discovery matches by session name (the task ID), which Chimera always
	// preserves from --session-name regardless of collision-avoidance.
	if s.agentKind == "chimera" {
		go s.a.discoverChimeraLockfile(WithAgentSlot(context.Background(), s.slot), s.taskID, s.env["LEGATO_CHIMERA_SESSION_NAME"], lockfiles)
	}
	return nil
}

// cloneSetupLine sets up a clone this spawn made, where the agent will be: in
// its sandbox. The agent starts whether or not the setup succeeds.
func (s *agentSpawn) cloneSetupLine() string {
	if s.clone == nil || s.clone.command == "" {
		return ""
	}
	line := s.clone.command
	if s.sandboxed {
		line = s.sandboxPrefix + " " + line
	}
	// The host shell says how it ended, even when the sandbox failed
	// to start, so nothing waits for a setup that never ran.
	status := cloneSetupStatus(s.workDir)
	_ = os.Remove(status)
	s.a.waitForCloneSetup(s.taskID, status)
	return line + "; echo $? > " + shellWord(status)
}

func joinShellLines(first, then string) string {
	if first == "" {
		return then
	}
	return first + "; " + then
}

// toolCommand is the line that starts the agent tool, empty when the adapter
// has none.
func (s *agentSpawn) toolCommand(env map[string]string) string {
	launcher, ok := s.adapter.(LaunchCommandAdapter)
	if !ok {
		return ""
	}
	opt := s.opt
	wrapped, ownsPrefix := s.adapter.(SandboxLaunchCommandAdapter)
	var cmd string
	if s.sandboxed && ownsPrefix {
		cmd = wrapped.LaunchCommandWithSandbox(env, opt.Brief, opt.Model, opt.Tier, s.sandboxPrefix)
	} else {
		cmd = launcher.LaunchCommand(env, opt.Brief, opt.Model, opt.Tier)
	}
	if cmd == "" {
		return ""
	}
	cmd += s.launchFlags()
	if s.sandboxed && !ownsPrefix {
		cmd = s.sandboxPrefix + " " + cmd
	}
	return accountLaunchCommand(cmd, s.account)
}

// launchFlags are the flags the spawn adds to the tool's own command.
func (s *agentSpawn) launchFlags() string {
	flags := ""
	if off, ok := s.adapter.(PromptsOffAdapter); ok && s.opt.Unattended {
		for _, arg := range off.PromptsOffArgs() {
			flags += " " + shellWord(arg)
		}
	}
	if granter, ok := s.adapter.(PathGrantingAdapter); ok && len(s.resources) > 0 {
		read, write := resourceGrants(s.resources)
		flags += granter.PathGrantFlags(read, write)
	}
	for _, arg := range s.opt.LaunchArgs {
		flags += " " + shellWord(arg)
	}
	return flags
}

// launchTool runs the agent tool's line, then sends its first messages.
func (s *agentSpawn) launchTool(ctx context.Context, line string, env map[string]string) error {
	if truster, ok := s.adapter.(WorkspaceTrustAdapter); ok {
		if err := truster.TrustWorkDir(env, s.workDir); err != nil {
			log.Printf("trusting %s for %s: %v", s.workDir, s.taskID, err)
		}
	}
	if err := s.runInPane(ctx, line); err != nil {
		return err
	}
	if messages := s.firstMessages(); len(messages) > 0 {
		s.a.launchWith(ctx, s.executionID, s.taskID, s.slot, s.sessionName, s.agentKind, s.adapter, messages, s.env["LEGATO_PROMPT_FILE"])
	}
	return nil
}

// firstMessages are sent once the AI tool can take a message: over its native
// endpoint, else typed. The brief kickoff comes first, unless the launch
// command already was the first turn.
func (s *agentSpawn) firstMessages() []string {
	var messages []string
	if _, hasBrief := s.env["LEGATO_BRIEF_FILE"]; hasBrief && !s.nativeResume && !s.selfKickoff() {
		messages = append(messages, briefKickoffMessage)
	}
	if s.firstMessage != "" {
		messages = append(messages, s.firstMessage)
	}
	return messages
}

// launchShell runs a shell agent: the person's shell, in the sandbox when it
// has one. Outside it the pane already is their shell.
func (s *agentSpawn) launchShell(ctx context.Context, setup string) error {
	line := setup
	if s.sandboxed {
		line = joinShellLines(setup, s.sandboxPrefix+" ${SHELL:-/bin/bash}")
	}
	if line == "" {
		return nil
	}
	return s.runInPane(ctx, line)
}

func (s *agentSpawn) runInPane(ctx context.Context, line string) error {
	if err := s.a.runLaunch(ctx, s.sessionName, paneLaunch(operatorShell(s.env), line), s.sandboxSockets, s.envVars); err != nil {
		return fmt.Errorf("launching the agent: %w", err)
	}
	return nil
}
