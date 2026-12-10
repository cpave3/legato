package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cpave3/legato/internal/engine/acpbridge"
	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
)

// ACPTool is one agent tool Legato drives over ACP: the bridge's profile for
// it, what its process needs, and where it keeps its conversations.
type ACPTool struct {
	Profile acpbridge.Profile
	// Env is added to the agent's environment.
	Env []string
	// StorageDir is where the tool keeps the conversations a session resumes.
	StorageDir func() (string, error)
}

// AntigravityTokenEnv makes agy keep its Google login in a file under its
// state folders instead of the OS keyring, which Legato's sandbox hides.
const AntigravityTokenEnv = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1"

// AntigravitySignIn is the command that signs agy in so a sandboxed agent
// can use the login.
const AntigravitySignIn = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 agy acp --login"

// ACPTools are the agent tools Legato drives over ACP, by kind.
var ACPTools = map[string]ACPTool{
	"antigravity": {
		Profile: acpbridge.Profile{
			Kind: "antigravity", Label: "Antigravity", ModelProvider: "google",
			// agy reads a system prompt to add to its own from _meta, and
			// ignores one without an append key.
			SystemPromptMeta: func(prompt string) map[string]any {
				return map[string]any{"antigravity": map[string]any{"systemPrompt": map[string]any{"append": prompt}}}
			},
			// A prompt sent during a turn steers it (agy's changelog).
			SteerWhileBusy: true,
			SignInHint: "run `" + AntigravitySignIn + "` once on the host (Legato's sandbox hides the OS keyring, " +
				"so agy must keep its login in a file), then start the agent again",
			// agy expands slash commands in a prompt, /compact among them.
			CompactCommand: "/compact",
		},
		Env:        []string{AntigravityTokenEnv},
		StorageDir: func() (string, error) { return homeDir(".gemini", "antigravity-cli") },
	},
}

func homeDir(parts ...string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(append([]string{home}, parts...)...))
}

// ACPAgentProcess is a running ACP agent.
type ACPAgentProcess struct {
	Stdin  io.WriteCloser
	Stdout io.Reader
	// Exited is closed when the process has ended; Err then says how.
	Exited <-chan struct{}
	Err    func() error
	// Kill ends the process and everything it started.
	Kill func()
}

// ACPBridgeOptions configures one run of an ACP agent with its bridge.
type ACPBridgeOptions struct {
	// Tool names the agent tool in ACPTools.
	Tool string
	// TaskID is the Legato task whose running agent this is; ExecutionID,
	// when set, must own it.
	TaskID      string
	ExecutionID string
	// RuntimeDir holds the bridge's lockfile and the agent's log; empty
	// means Legato's runtime directory.
	RuntimeDir string
	// Command is the agent's command line (`agy acp …`).
	Command []string
	// CWD is where the session works; empty means the current directory.
	CWD string
	// SystemPrompt is the role prompt for the session.
	SystemPrompt string
	// ResumeSessionID, when set, is the tool's session to resume.
	ResumeSessionID string
	// Model and Mode are chosen for the session as it opens.
	Model string
	Mode  string
	// LegatoBin, when set, gives the session Legato's MCP server.
	LegatoBin string
	// Host is how the bridge reaches Legato. Nil means the store.
	Host BridgeHost
	// Transcript is where the plain transcript goes; In is read for lines
	// to send. Either may be nil.
	Transcript io.Writer
	In         io.Reader
	// StartAgent starts the agent. Nil runs Command.
	StartAgent func(ctx context.Context, command []string, env []string, logPath string) (ACPAgentProcess, error)
	// ShutdownGrace bounds the wait for the agent to save and exit.
	ShutdownGrace time.Duration
	// NewSessionPrompt, when set, gives the system prompt of a new session
	// that replaces a resumed one the agent no longer has
	// (ACPEngramNewSessionPrompt).
	NewSessionPrompt func(ctx context.Context) (string, error)
	// HooksBundle, when set, is the execution's managed-hooks bundle
	// (LEGATO_HOOKS_BUNDLE): the bridge runs its hooks (acpHooks).
	HooksBundle string
	// HooksStateRoot overrides where the runner keeps its state, in tests.
	HooksStateRoot string
}

// RunACPBridge runs one ACP agent session for a Legato agent until ctx ends
// (the agent's tmux session is killed) or the agent exits. It is the agent
// pane's foreground process: the agent is its child, so both outlive any
// restart of Legato, and Legato finds the bridge again from its lockfile.
func RunACPBridge(ctx context.Context, s *store.Store, opts ACPBridgeOptions) error {
	run, err := prepareACPRun(ctx, s, opts)
	if err != nil {
		return err
	}
	defer run.out.close()
	agent, err := run.start(ctx, run.command, append(os.Environ(), run.tool.Env...), run.logPath)
	if err != nil {
		return fmt.Errorf("starting %s: %w", run.label(), err)
	}
	defer agent.Kill()
	endpoint, err := run.listen()
	if err != nil {
		return err
	}
	defer run.listener.Close()
	bridge := acpbridge.New(run.bridgeOptions(ctx, agent))
	defer bridge.Close()
	serveErr, stopServing := serve(bridge.Handler(), run.listener)
	defer stopServing()
	unpublish, err := run.publish(ctx, endpoint)
	if err != nil {
		return err
	}
	defer unpublish()

	run.out.line(fmt.Sprintf("%s for task %s. The conversation is in Legato's panel; type a line here and press Enter to send it.", run.label(), run.opts.TaskID))
	if err := run.open(ctx, bridge); err != nil {
		return err
	}
	// The tmux session going away (SIGHUP) or a stop (SIGTERM): the turn
	// cancelled, the session closed, and the agent given time to save.
	defer run.stop(bridge, agent)
	return run.wait(ctx, agent, serveErr)
}

// acpRun is one run of an ACP agent with its bridge, as RunACPBridge does it.
type acpRun struct {
	opts       ACPBridgeOptions
	tool       ACPTool
	host       BridgeHost
	session    BridgeSession
	runtimeDir string
	cwd        string
	command    []string
	logPath    string
	start      func(ctx context.Context, command []string, env []string, logPath string) (ACPAgentProcess, error)
	out        *transcript
	listener   net.Listener
	port       int
	// token is the endpoint's secret path.
	token string
}

// prepareACPRun checks the options and that the task's agent is this run's
// to bridge.
func prepareACPRun(ctx context.Context, s *store.Store, opts ACPBridgeOptions) (*acpRun, error) {
	tool, ok := ACPTools[opts.Tool]
	switch {
	case !ok:
		return nil, fmt.Errorf("unknown ACP agent tool %q", opts.Tool)
	case opts.TaskID == "":
		return nil, fmt.Errorf("task ID is required")
	case len(opts.Command) == 0:
		return nil, fmt.Errorf("the agent's command is required")
	}
	run := &acpRun{opts: opts, tool: tool, host: opts.Host, runtimeDir: opts.RuntimeDir, cwd: opts.CWD, command: opts.Command, start: opts.StartAgent}
	if run.runtimeDir == "" {
		run.runtimeDir = ipc.SocketDir()
	}
	if run.host == nil {
		run.host = StoreBridgeHost(s)
	}
	if run.cwd == "" {
		run.cwd, _ = os.Getwd()
	}
	if run.start == nil {
		run.start = startACPAgent
	}
	run.logPath = acpbridge.StatePath(run.runtimeDir, opts.TaskID, ".log")
	session, err := run.host.Session(ctx, opts.TaskID, opts.ExecutionID)
	if err != nil {
		return nil, err
	}
	if session.Endpoint != "" && endpointAlive(ctx, session.Endpoint) {
		return nil, fmt.Errorf("task %s is already bridged by a live session", opts.TaskID)
	}
	run.session = session
	run.out = newTranscript(opts.Transcript, tool.Profile.Label)
	return run, nil
}

func (r *acpRun) label() string { return r.tool.Profile.Label }

// listen opens the bridge's loopback port, behind a secret path.
func (r *acpRun) listen() (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("listening for the bridge: %w", err)
	}
	token, err := bridgeToken()
	if err != nil {
		listener.Close()
		return "", err
	}
	r.listener, r.port, r.token = listener, listener.Addr().(*net.TCPAddr).Port, token
	return fmt.Sprintf("http://127.0.0.1:%d/%s", r.port, token), nil
}

// report tells the host something the bridge saw, without failing the run.
func (r *acpRun) report(ctx context.Context, what string, call func(context.Context) error) {
	reportCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if err := call(reportCtx); err != nil {
		log.Printf("%s bridge: %s was not reported: %v", r.opts.Tool, what, err)
	}
}

func (r *acpRun) bridgeOptions(ctx context.Context, agent ACPAgentProcess) acpbridge.Options {
	var servers []acpbridge.MCPServer
	if r.opts.LegatoBin != "" {
		servers = []acpbridge.MCPServer{legatoMCPServer(r.opts.LegatoBin)}
	}
	host := r.host
	opts := acpbridge.Options{
		TaskID: r.opts.TaskID, Token: r.token, CWD: r.cwd, Profile: r.tool.Profile,
		AgentInput: agent.Stdin, AgentOutput: agent.Stdout,
		SystemPrompt: r.opts.SystemPrompt, ResumeSessionID: r.opts.ResumeSessionID,
		NewSessionPrompt: r.opts.NewSessionPrompt,
		Model:            r.opts.Model, Mode: r.opts.Mode, MCPServers: servers,
		OnIdentity: nativeIdentityRecorder(ctx, host, r.opts.TaskID, r.session, r.opts.Tool, ""),
		OnActivity: func(activity string) {
			if activity == acpbridge.ActivityIdle {
				// Legato's word for an agent between turns is no activity.
				activity = ""
			}
			r.report(ctx, "activity", func(ctx context.Context) error { return host.Activity(ctx, activity, r.cwd) })
		},
		OnSubagents: func(running []acpbridge.Subagent) {
			jobs := subagentJobs(running)
			r.report(ctx, "the subagents that run", func(ctx context.Context) error { return host.Subagents(ctx, jobs) })
		},
		OnTurnEnded: func(reason string) {
			r.report(ctx, "the end of a turn", func(ctx context.Context) error { return host.TurnEnded(ctx, reason) })
		},
		OnUserMessage: func(text string) {
			r.report(ctx, "a user message", func(ctx context.Context) error { return host.OperatorTurn(ctx, text) })
		},
		OnTools: reportToolCalls(ctx, host, r.opts.Tool),
		OnEvent: r.out.event,
	}
	if hooks := r.hooks(); hooks != nil {
		opts.OnSessionOpen, opts.OnTurnStart, opts.StopGate = hooks.open, hooks.turnStart, hooks.stop
	}
	return opts
}

// subagentJobs are a bridge's running subagents as the agent's jobs.
func subagentJobs(running []acpbridge.Subagent) []store.BackgroundJob {
	jobs := make([]store.BackgroundJob, 0, len(running))
	for _, subagent := range running {
		state := store.ActivityWorking
		if subagent.State == acpbridge.ActivityWaiting {
			state = store.ActivityWaiting
		}
		jobs = append(jobs, store.BackgroundJob{Kind: store.JobSubagent, ID: subagent.ID, Label: subagent.Label, State: state})
	}
	return jobs
}

// serve serves the bridge until stop is called.
func serve(handler http.Handler, listener net.Listener) (<-chan error, func()) {
	server := &http.Server{Handler: handler}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	return served, func() {
		shutdownCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = server.Shutdown(shutdownCtx)
	}
}

// publish writes the lockfile and binds the agent to the endpoint. It is
// bound before the session opens: the panel shows the agent starting, and
// the bridge holds a message sent meanwhile until it can send it.
func (r *acpRun) publish(ctx context.Context, endpoint string) (func(), error) {
	if err := acpbridge.WriteLockfile(r.runtimeDir, r.opts.TaskID, acpbridge.Lockfile{
		PID: os.Getpid(), Port: r.port, CWD: r.cwd, SessionID: r.opts.TaskID, URL: endpoint,
		StartedAt: time.Now().UnixMilli(), Version: acpbridge.Version,
	}); err != nil {
		return nil, err
	}
	if err := r.host.Bind(ctx, endpoint); err != nil {
		acpbridge.RemoveLockfile(r.runtimeDir, r.opts.TaskID, endpoint)
		return nil, err
	}
	return func() {
		_ = r.host.Unbind(context.Background(), endpoint)
		acpbridge.RemoveLockfile(r.runtimeDir, r.opts.TaskID, endpoint)
	}, nil
}

// open starts the session. An agent that cannot open one (not signed in)
// stays up, so the panel and the terminal keep saying why until someone
// stops it; only a failure to save its identity ends the run.
func (r *acpRun) open(ctx context.Context, bridge *acpbridge.Bridge) error {
	err := bridge.Start(ctx)
	var identity *acpbridge.IdentityError
	switch {
	case errors.As(err, &identity):
		return err
	case err != nil:
		r.report(ctx, "the error", func(ctx context.Context) error { return r.host.Activity(ctx, store.ActivityError, r.cwd) })
	case r.opts.In != nil:
		go readLines(ctx, r.opts.In, bridge.Send)
	}
	return nil
}

// stop closes the session and gives the agent its grace to save and exit.
func (r *acpRun) stop(bridge *acpbridge.Bridge, agent ACPAgentProcess) {
	grace := r.opts.ShutdownGrace
	if grace <= 0 {
		grace = 10 * time.Second
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), grace)
	defer stop()
	bridge.Shutdown(shutdownCtx)
	select {
	case <-agent.Exited:
	case <-shutdownCtx.Done():
		agent.Kill()
		<-agent.Exited
	}
}

// wait runs until the tmux session ends, the agent exits or serving fails.
func (r *acpRun) wait(ctx context.Context, agent ACPAgentProcess, serveErr <-chan error) error {
	select {
	case <-ctx.Done():
		return nil
	case <-agent.Exited:
		if err := agent.Err(); err != nil {
			return fmt.Errorf("%s exited: %w (see %s)", r.label(), err, r.logPath)
		}
		return nil
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serving the bridge: %w", err)
	}
}

// legatoMCPServer is Legato's MCP server as an ACP session's mcpServers
// entry. ACP gives a server the environment it names, so the session's own
// variables that `legato mcp serve` finds its session and its Legato by go
// with it, and every LEGATO_ variable, the broker's among them.
func legatoMCPServer(legatoBin string) acpbridge.MCPServer {
	names := map[string]bool{}
	for _, name := range hooks.MCPServerEnv() {
		names[name] = true
	}
	for _, entry := range os.Environ() {
		if name, _, ok := strings.Cut(entry, "="); ok && strings.HasPrefix(name, "LEGATO_") {
			names[name] = true
		}
	}
	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	env := []acpbridge.EnvVariable{}
	for _, name := range sorted {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, acpbridge.EnvVariable{Name: name, Value: value})
		}
	}
	return acpbridge.MCPServer{Name: hooks.MCPServerName, Command: legatoBin, Args: hooks.MCPServerArgs(), Env: env}
}

// startACPAgent runs the agent in its own process group, its stdin and
// stdout the ACP connection and its stderr the log.
func startACPAgent(_ context.Context, command, env []string, logPath string) (ACPAgentProcess, error) {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return ACPAgentProcess{}, fmt.Errorf("creating the bridge state directory: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return ACPAgentProcess{}, fmt.Errorf("opening the agent's log: %w", err)
	}
	cmd.Stderr = logFile
	stdin, err := cmd.StdinPipe()
	if err != nil {
		logFile.Close()
		return ACPAgentProcess{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		logFile.Close()
		return ACPAgentProcess{}, err
	}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return ACPAgentProcess{}, err
	}
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		logFile.Close()
		close(exited)
	}()
	var once sync.Once
	kill := func() {
		once.Do(func() {
			select {
			case <-exited:
				return
			default:
			}
			// The whole group: agy starts a language server of its own.
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		})
	}
	return ACPAgentProcess{
		Stdin: stdin, Stdout: stdout, Exited: exited, Kill: kill,
		Err: func() error {
			<-exited
			return waitErr
		},
	}, nil
}

// readLines sends each line typed in the agent's terminal.
func readLines(ctx context.Context, in io.Reader, send func(string)) {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		if line := strings.TrimSpace(scanner.Text()); line != "" {
			send(line)
		}
	}
}
