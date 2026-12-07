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
}

// RunACPBridge runs one ACP agent session for a Legato agent until ctx ends
// (the agent's tmux session is killed) or the agent exits. It is the agent
// pane's foreground process: the agent is its child, so both outlive any
// restart of Legato, and Legato finds the bridge again from its lockfile.
func RunACPBridge(ctx context.Context, s *store.Store, opts ACPBridgeOptions) (runErr error) {
	tool, ok := ACPTools[opts.Tool]
	if !ok {
		return fmt.Errorf("unknown ACP agent tool %q", opts.Tool)
	}
	if opts.TaskID == "" {
		return fmt.Errorf("task ID is required")
	}
	if len(opts.Command) == 0 {
		return fmt.Errorf("the agent's command is required")
	}
	runtimeDir := opts.RuntimeDir
	if runtimeDir == "" {
		runtimeDir = ipc.SocketDir()
	}
	host := opts.Host
	if host == nil {
		host = StoreBridgeHost(s)
	}
	session, err := host.Session(ctx, opts.TaskID, opts.ExecutionID)
	if err != nil {
		return err
	}
	if session.Endpoint != "" && endpointAlive(ctx, session.Endpoint) {
		return fmt.Errorf("task %s is already bridged by a live session", opts.TaskID)
	}
	cwd := opts.CWD
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	label := tool.Profile.Label
	out := newTranscript(opts.Transcript, label)
	defer out.close()

	start := opts.StartAgent
	if start == nil {
		start = startACPAgent
	}
	logPath := acpbridge.StatePath(runtimeDir, opts.TaskID, ".log")
	agent, err := start(ctx, opts.Command, append(os.Environ(), tool.Env...), logPath)
	if err != nil {
		return fmt.Errorf("starting %s: %w", label, err)
	}
	defer agent.Kill()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listening for the bridge: %w", err)
	}
	defer listener.Close()
	token, err := bridgeToken()
	if err != nil {
		return err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/%s", port, token)

	report := func(what string, call func(context.Context) error) {
		reportCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stop()
		if err := call(reportCtx); err != nil {
			log.Printf("%s bridge: %s was not reported: %v", opts.Tool, what, err)
		}
	}
	var servers []acpbridge.MCPServer
	if opts.LegatoBin != "" {
		servers = []acpbridge.MCPServer{legatoMCPServer(opts.LegatoBin)}
	}
	bridge := acpbridge.New(acpbridge.Options{
		TaskID: opts.TaskID, Token: token, CWD: cwd, Profile: tool.Profile,
		AgentInput: agent.Stdin, AgentOutput: agent.Stdout,
		SystemPrompt: opts.SystemPrompt, ResumeSessionID: opts.ResumeSessionID,
		Model: opts.Model, Mode: opts.Mode, MCPServers: servers,
		OnIdentity: nativeIdentityRecorder(ctx, host, opts.TaskID, session, opts.Tool, ""),
		OnActivity: func(activity string) {
			if activity == acpbridge.ActivityIdle {
				// Legato's word for an agent between turns is no activity.
				activity = ""
			}
			report("activity", func(ctx context.Context) error { return host.Activity(ctx, activity, cwd) })
		},
		OnTurnEnded: func(reason string) {
			report("the end of a turn", func(ctx context.Context) error { return host.TurnEnded(ctx, reason) })
		},
		OnUserMessage: func(text string) {
			report("a user message", func(ctx context.Context) error { return host.OperatorTurn(ctx, text) })
		},
		OnTools: reportToolCalls(ctx, host, opts.Tool),
		OnEvent: out.event,
	})
	defer bridge.Close()

	server := &http.Server{Handler: bridge.Handler()}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	defer func() {
		shutdownCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = server.Shutdown(shutdownCtx)
	}()

	if err := acpbridge.WriteLockfile(runtimeDir, opts.TaskID, acpbridge.Lockfile{
		PID: os.Getpid(), Port: port, CWD: cwd, SessionID: opts.TaskID, URL: endpoint,
		StartedAt: time.Now().UnixMilli(), Version: acpbridge.Version,
	}); err != nil {
		return err
	}
	defer acpbridge.RemoveLockfile(runtimeDir, opts.TaskID, endpoint)

	// Bound before the session opens: the panel shows the agent starting,
	// and the bridge holds a message sent meanwhile until it can send it.
	if err := host.Bind(ctx, endpoint); err != nil {
		return err
	}
	defer func() { _ = host.Unbind(context.Background(), endpoint) }()

	out.line(fmt.Sprintf("%s for task %s. The conversation is in Legato's panel; type a line here and press Enter to send it.", label, opts.TaskID))
	startErr := bridge.Start(ctx)
	var signIn *acpbridge.SignInError
	switch {
	case errors.As(startErr, &signIn):
		// The agent stays up, so the panel and this terminal keep saying why
		// it cannot work until someone stops it.
		report("the error", func(ctx context.Context) error { return host.Activity(ctx, store.ActivityError, cwd) })
	case startErr != nil:
		var identity *acpbridge.IdentityError
		if errors.As(startErr, &identity) {
			return startErr
		}
		report("the error", func(ctx context.Context) error { return host.Activity(ctx, store.ActivityError, cwd) })
	}
	if opts.In != nil && startErr == nil {
		go readLines(ctx, opts.In, bridge.Send)
	}

	defer func() {
		// The tmux session going away (SIGHUP) or a stop (SIGTERM): the turn
		// cancelled, the session closed, and the agent given time to save.
		grace := opts.ShutdownGrace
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
	}()

	select {
	case <-ctx.Done():
		return nil
	case <-agent.Exited:
		if err := agent.Err(); err != nil {
			return fmt.Errorf("%s exited: %w (see %s)", label, err, logPath)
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
