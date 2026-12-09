package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/plugins"
	"github.com/cpave3/legato/internal/engine/sandbox"
)

// A plugin's action (LEG-759) runs in a sandbox of its own, never the
// agent's: the work tree, its git folder, the plugin's folder and the paths
// it requires, all read-only; an empty home and /tmp that go when it ends;
// no network, no broker, no SSH agent, no Docker, no credential, and none of
// the operator's environment. Without the sandbox it does not run.

// What an action may write out, and how many run at once.
const (
	PluginMaxStdout = 4 << 20
	PluginMaxStderr = 64 << 10
	pluginMaxRuns   = 2
	// pluginMount is where an action's sandbox shows the plugin's folder.
	pluginMount = "/legato/plugin"
	// pluginScratchPrefix starts the name of an action's scratch folder.
	pluginScratchPrefix = "plugin-"
	// pluginScratchAge is when a scratch folder a crash left is removed:
	// well past the longest action.
	pluginScratchAge = time.Hour
)

// PluginSandbox is what actions run in. Base names the host's folders (home,
// data, runtime, scratch and configuration); nothing else of it is used.
type PluginSandbox struct {
	Backend sandbox.Backend
	Base    SandboxPlanInput
	// AgentState are the agent tools' state folders beyond the usual ones
	// in the home folder: configured accounts, CLAUDE_CONFIG_DIR, CODEX_HOME.
	AgentState []string
}

// PluginRun is how an action went.
type PluginRun struct {
	Action   string `json:"action"`
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	// Truncated says the output was cut at its limit.
	Truncated  bool  `json:"truncated"`
	TimedOut   bool  `json:"timed_out"`
	DurationMS int64 `json:"duration_ms"`
}

// pluginInput is what an action reads on stdin.
type pluginInput struct {
	Version int    `json:"version"`
	Plugin  string `json:"plugin"`
	Action  string `json:"action"`
	// Tool is the tool an agent called, when one did: Args is then the
	// call's input.
	Tool    string         `json:"tool,omitempty"`
	Args    any            `json:"args"`
	Context *PluginContext `json:"context"`
}

// pluginRuns are the actions running now: one for a plugin and task, and
// pluginMaxRuns in all.
type pluginRuns struct {
	mu   sync.Mutex
	keys map[string]bool
}

func (r *pluginRuns) start(key string) (done func(), ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.keys[key] || len(r.keys) >= pluginMaxRuns {
		return nil, false
	}
	if r.keys == nil {
		r.keys = map[string]bool{}
	}
	r.keys[key] = true
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.keys, key)
	}, true
}

// Run runs a plugin's action in an agent's work tree and waits for it; it
// stops when ctx ends.
func (s *PluginService) Run(ctx context.Context, name, taskID, actionName string, args map[string]json.RawMessage) (*PluginRun, error) {
	p, values, err := s.checkRun(ctx, name, actionName, args)
	if err != nil {
		return nil, err
	}
	done, ok := s.running.start(name + "\x00" + taskID)
	if !ok {
		return nil, ErrPluginBusy
	}
	defer done()
	pluginContext, err := s.context(ctx, name, taskID, ChangesFromBase)
	if err != nil {
		return nil, err
	}
	if pluginContext.WorkTree == "" {
		return nil, ErrPluginNoWorkTree
	}
	input, err := json.Marshal(pluginInput{Version: PluginContextVersion, Plugin: name, Action: actionName, Args: values, Context: pluginContext})
	if err != nil {
		return nil, err
	}
	return s.runIn(ctx, pluginContext.WorkTree, p, actionName, input)
}

// checkRun checks that an action can run with args, and returns their
// values.
func (s *PluginService) checkRun(ctx context.Context, name, actionName string, args map[string]json.RawMessage) (plugins.Plugin, map[string]any, error) {
	p, err := s.usable(ctx, name)
	if err != nil {
		return plugins.Plugin{}, nil, err
	}
	action, ok := p.plugin.Actions[actionName]
	if !ok {
		return plugins.Plugin{}, nil, ErrPluginAction
	}
	values, err := action.Check(args)
	if err != nil {
		return plugins.Plugin{}, nil, err
	}
	if missing := p.missing(); len(missing) > 0 {
		return plugins.Plugin{}, nil, fmt.Errorf("%w: %s", ErrPluginRequires, strings.Join(missing, ", "))
	}
	return p.plugin, values, s.sandbox.available()
}

// agentState is every agent tool's state, where it really is: a dotfiles
// manager links ~/.claude elsewhere.
func (s PluginSandbox) agentState() []string {
	var paths []string
	for _, state := range agentState {
		for _, rel := range state {
			paths = append(paths, HostFS{}.Real(filepath.Join(s.Base.Home, rel)))
		}
	}
	for _, path := range s.AgentState {
		paths = append(paths, HostFS{}.Real(path))
	}
	return paths
}

// available says why actions cannot run, nil when they can.
func (s PluginSandbox) available() error {
	if s.Backend == nil {
		return ErrPluginSandbox
	}
	if err := s.Backend.Available(); err != nil {
		return fmt.Errorf("%w: %w", ErrPluginSandbox, err)
	}
	return nil
}

// runIn runs an action in its sandbox over a work tree.
func (s *PluginService) runIn(ctx context.Context, workTree string, p plugins.Plugin, actionName string, input []byte) (*PluginRun, error) {
	in, err := s.actionInput(ctx, workTree)
	if err != nil {
		return nil, err
	}
	scratch, err := makePluginScratch(in)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := scratch.Remove(in.ExecutionID); err != nil {
			log.Printf("plugins: removing the scratch folder of %s: %v", p.Name, err)
		}
	}()
	plan, err := actionPlan(in, p)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPluginPaths, err)
	}
	action := p.Actions[actionName]
	argv, err := s.sandbox.Backend.Wrap(plan, actionCommand(action))
	if err != nil {
		return nil, err
	}
	return runAction(ctx, actionName, argv, input, time.Duration(action.Timeout)*time.Second)
}

// actionCommand is an action's command as its sandbox runs it.
func actionCommand(a plugins.Action) []string {
	command := append([]string{}, a.Command...)
	if local, ok := strings.CutPrefix(command[0], "./"); ok {
		command[0] = path.Join(pluginMount, local)
	}
	return command
}

// actionInput is the plan's input for an action in a work tree.
func (s *PluginService) actionInput(ctx context.Context, workTree string) (SandboxPlanInput, error) {
	place, err := gitrepo.PlaceOf(workTree)
	if err != nil {
		return SandboxPlanInput{}, fmt.Errorf("%w: %w", ErrPluginNoWorkTree, err)
	}
	base := s.sandbox.Base
	id, err := pluginScratchID()
	if err != nil {
		return SandboxPlanInput{}, err
	}
	in := SandboxPlanInput{
		Home: base.Home, DataDir: base.DataDir, ConfigPath: base.ConfigPath, XDGConfigHome: base.XDGConfigHome, RuntimeDir: base.RuntimeDir, ScratchDir: base.ScratchDir,
		SkillsDir: base.SkillsDir, ManagedHooksDir: base.ManagedHooksDir, PluginsDir: s.dir,
		AgentState: s.sandbox.agentState(), FS: base.FS,
		ExecutionID: id, WorkDir: place.Checkout, GitCommonDir: place.GitDir, ReadOnlyCheckout: true, Action: true,
	}
	clone, err := s.jobClone(ctx, place.Checkout)
	if err != nil {
		return SandboxPlanInput{}, err
	}
	if clone != nil {
		in.JobDir = clone.Path
		if base.DataDir != "" {
			in.RepoCache = RepositoryCachePath(base.DataDir, clone.Repo)
		}
	}
	return in, nil
}

// actionPlan is an action's sandbox.
func actionPlan(in SandboxPlanInput, p plugins.Plugin) (sandbox.Plan, error) {
	home := HostFS{}.Real(in.Home)
	shown := []string{in.WorkDir, in.GitCommonDir, p.Path}
	for _, required := range p.Requires.Paths {
		in.Extra = append(in.Extra, SandboxPath{Path: HostFS{}.Real(required.Path), Access: "read"})
		shown = append(shown, required.Path)
	}
	// A folder that holds the home folder holds every secret in it.
	for _, path := range shown {
		if path != "" && within(home, HostFS{}.Real(path)) {
			return sandbox.Plan{}, fmt.Errorf("%s holds the home folder", path)
		}
	}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		return sandbox.Plan{}, err
	}
	plan.Mounts = append(plan.Mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: HostFS{}.Real(p.Path), Dest: pluginMount})
	plan.Setenv["HOME"], plan.Setenv["GIT_OPTIONAL_LOCKS"] = in.Home, "0"
	plan.Setenv["LEGATO_PLUGIN_DIR"], plan.Setenv["LEGATO_PLUGIN_WORK_TREE"] = pluginMount, in.WorkDir
	for _, required := range p.Requires.Paths {
		plan.Setenv[plugins.PathVariable+required.As] = HostFS{}.Real(required.Path)
	}
	return plan, nil
}

func pluginScratchID() (string, error) {
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	return pluginScratchPrefix + hex.EncodeToString(id), nil
}

// makePluginScratch makes an action's empty home and /tmp, and removes what
// a crash left of earlier ones.
func makePluginScratch(in SandboxPlanInput) (SandboxScratch, error) {
	scratch := scratchFor(in)
	if scratch.Root == "" {
		return scratch, errors.New("there is no folder to keep an action's scratch in")
	}
	sweepPluginScratch(scratch)
	for _, dir := range []string{scratch.Tmp(in.ExecutionID), scratch.Home(in.ExecutionID)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return scratch, err
		}
	}
	return scratch, nil
}

func sweepPluginScratch(scratch SandboxScratch) {
	entries, err := os.ReadDir(scratch.Root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err == nil && entry.IsDir() && strings.HasPrefix(entry.Name(), pluginScratchPrefix) && time.Since(info.ModTime()) > pluginScratchAge {
			_ = scratch.Remove(filepath.Base(entry.Name()))
		}
	}
}

// runAction runs a wrapped action with nothing of Legato's environment.
func runAction(ctx context.Context, name string, argv []string, input []byte, limit time.Duration) (*PluginRun, error) {
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Env = []string{"PATH=" + pluginPath, "LANG=C.UTF-8"}
	cmd.Stdin = bytes.NewReader(input)
	stdout, stderr := &cutWriter{limit: PluginMaxStdout}, &cutWriter{limit: PluginMaxStderr}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	start := time.Now()
	// The sandbox ends with the thread that started it (--die-with-parent).
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := cmd.Run()
	run := &PluginRun{Action: name, Stdout: stdout.text(), Stderr: stderr.text(), Truncated: stdout.cut || stderr.cut, DurationMS: time.Since(start).Milliseconds()}
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case runCtx.Err() != nil:
		run.TimedOut, run.ExitCode = true, -1
	case errors.As(err, &exit):
		run.ExitCode = exit.ExitCode()
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return nil, fmt.Errorf("running the action: %w", err)
	}
	return run, nil
}

// cutWriter keeps the first limit bytes and drops the rest, so what writes
// to it never waits.
type cutWriter struct {
	buf   bytes.Buffer
	limit int
	cut   bool
}

func (w *cutWriter) Write(p []byte) (int, error) {
	room := w.limit - w.buf.Len()
	if room < len(p) {
		w.cut = true
	}
	w.buf.Write(p[:min(max(room, 0), len(p))])
	return len(p), nil
}

func (w *cutWriter) text() string { return strings.ToValidUTF8(w.buf.String(), "�") }
