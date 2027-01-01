package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/pibridge"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/leaf/evalsession"
	"github.com/cpave3/legato/internal/service"
)

// PiBridgeOptions configures one run of Pi (`pi --mode rpc`) with its bridge.
type PiBridgeOptions struct {
	TaskID           string
	ExecutionID      string
	RuntimeDir       string
	Command          []string
	CWD              string
	SystemPromptFile string
	ResumeSessionID  string
	ExtensionPath    string
	LegatoBin        string
	Host             BridgeHost
	Transcript       io.Writer
	In               io.Reader
	StartAgent       func(ctx context.Context, command, env []string, logPath string) (ACPAgentProcess, error)
	ShutdownGrace    time.Duration
	HooksBundle      string
	HooksStateRoot   string
}

// RunPiBridge runs one Pi RPC session for a Legato agent until ctx ends (the
// agent's tmux session is killed) or Pi exits.
func RunPiBridge(ctx context.Context, s *store.Store, opts PiBridgeOptions) error {
	run, err := preparePiRun(ctx, s, opts)
	if err != nil {
		return err
	}
	defer run.out.close()
	agent, err := run.start(ctx, run.command, run.env, run.logPath)
	if err != nil {
		return fmt.Errorf("starting Pi: %w", err)
	}
	defer agent.Kill()
	endpoint, err := run.listen()
	if err != nil {
		return err
	}
	defer run.listener.Close()
	bridge := pibridge.New(run.bridgeOptions(ctx, agent))
	defer bridge.Close()
	serveErr, stopServing := serve(bridge.Handler(), run.listener)
	defer stopServing()
	unpublish, err := run.publish(ctx, endpoint)
	if err != nil {
		return err
	}
	defer unpublish()

	run.out.line(fmt.Sprintf("Pi for task %s. The conversation is in Legato's panel; type a line here and press Enter to send it.", run.opts.TaskID))
	if err := run.open(ctx, bridge, agent); err != nil {
		return err
	}
	defer run.stop(bridge, agent)
	return run.wait(ctx, agent, serveErr)
}

type piRun struct {
	opts       PiBridgeOptions
	host       BridgeHost
	session    BridgeSession
	runtimeDir string
	cwd        string
	command    []string
	env        []string
	logPath    string
	start      func(ctx context.Context, command, env []string, logPath string) (ACPAgentProcess, error)
	out        *transcript
	listener   net.Listener
	port       int
	token      string
}

func preparePiRun(ctx context.Context, s *store.Store, opts PiBridgeOptions) (*piRun, error) {
	switch {
	case opts.TaskID == "":
		return nil, fmt.Errorf("task ID is required")
	case len(opts.Command) == 0:
		return nil, fmt.Errorf("the agent's command is required")
	}
	run := &piRun{opts: opts, host: opts.Host, runtimeDir: opts.RuntimeDir, cwd: opts.CWD, start: opts.StartAgent}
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
	cmd := append([]string(nil), opts.Command...)
	if opts.ResumeSessionID != "" {
		cmd = append(cmd, "--session", opts.ResumeSessionID)
	} else if opts.SystemPromptFile != "" {
		// Pi takes the file itself; a missing or unreadable one would be
		// handed to it as a dangling path. Start without the role prompt
		// instead of risking the literal path in the system prompt.
		if info, err := os.Stat(opts.SystemPromptFile); err != nil || info.IsDir() {
			log.Printf("pi bridge: role prompt file %q is not readable; starting without it", opts.SystemPromptFile)
		} else {
			cmd = append(cmd, "--append-system-prompt", opts.SystemPromptFile)
		}
	}
	if opts.ExtensionPath != "" {
		cmd = append(cmd, "-e", opts.ExtensionPath)
	}
	run.command = cmd

	var env []string
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "LEGATO_PI_EVAL_WINDOW=") {
			env = append(env, item)
		}
	}
	if opts.LegatoBin != "" {
		env = append(env, "LEGATO_PI_MCP=1", "LEGATO_BIN="+opts.LegatoBin)
	}
	run.env = env
	run.logPath = pibridge.StatePath(run.runtimeDir, opts.TaskID, ".log")

	session, err := run.host.Session(ctx, opts.TaskID, opts.ExecutionID)
	if err != nil {
		return nil, err
	}
	if session.Endpoint != "" && endpointAlive(ctx, session.Endpoint) {
		return nil, fmt.Errorf("task %s is already bridged by a live session", opts.TaskID)
	}
	if session.AgentKind == "quaver" {
		// Prevent stock Pi's --continue and history discovery from opening
		// a session whose checkpoints require the Quaver extension.
		root, err := nativeSessionStorageDir(session.AgentKind)
		if err != nil {
			return nil, err
		}
		run.command = append(run.command, "--session-dir", filepath.Join(root, "quaver-sessions"))
	}
	if session.Eval != nil {
		if _, ok := run.host.(evalHost); !ok || opts.ExtensionPath == "" {
			return nil, errors.New("controlled session requires the Legato extension and eval host")
		}
		window := 0
		if session.Eval.ContextWindow != nil {
			window = *session.Eval.ContextWindow
		}
		run.env = append(run.env, fmt.Sprintf("LEGATO_PI_EVAL_WINDOW=%d", window))
	}
	run.session = session
	run.out = newTranscript(opts.Transcript, "Pi")
	return run, nil
}

func (r *piRun) listen() (string, error) {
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

func (r *piRun) report(ctx context.Context, what string, call func(context.Context) error) {
	reportCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if err := call(reportCtx); err != nil {
		log.Printf("pi bridge: %s was not reported: %v", what, err)
	}
}

func (r *piRun) bridgeOptions(ctx context.Context, agent ACPAgentProcess) pibridge.Options {
	host := r.host
	kind := "pi"
	if r.session.AgentKind == "quaver" {
		kind = "quaver"
	}
	opts := pibridge.Options{
		Quaver:      kind == "quaver",
		TaskID:      r.opts.TaskID,
		Token:       r.token,
		CWD:         r.cwd,
		AgentInput:  agent.Stdin,
		AgentOutput: agent.Stdout,
		Resumed:     r.opts.ResumeSessionID != "",
		OnIdentity:  nativeIdentityRecorder(ctx, host, r.opts.TaskID, r.session, kind, ""),
		OnActivity: func(activity string) {
			if activity == pibridge.ActivityIdle {
				activity = ""
			}
			r.report(ctx, "activity", func(ctx context.Context) error { return host.Activity(ctx, activity, r.cwd) })
		},
		OnTurnEnded: func(reason string) {
			r.report(ctx, "the end of a turn", func(ctx context.Context) error { return host.TurnEnded(ctx, reason) })
		},
		OnUserMessage: func(text string) {
			r.report(ctx, "a user message", func(ctx context.Context) error { return host.OperatorTurn(ctx, text) })
		},
		OnTools: reportToolCalls(ctx, host, kind),
		OnEvent: r.out.event,
	}
	if r.session.Eval != nil {
		h := host.(evalHost)
		opts.Eval = r.session.Eval
		opts.OnEval = func(report evalsession.Report) error { return h.ObserveEval(ctx, &report) }
		if r.session.Verify {
			opts.OnToolResult = func() error { return h.ObserveEval(ctx, nil) }
		}
	}
	if uh, ok := host.(chimeraUsageHost); ok {
		opts.OnUsage = func(u pibridge.UsageReport) {
			usage := service.ChimeraUsage{
				RequestID:         u.RequestID,
				At:                u.At,
				Model:             u.Model,
				InputTokens:       u.InputTokens,
				OutputTokens:      u.OutputTokens,
				CachedInputTokens: u.CachedInputTokens,
				Compaction:        u.Compaction,
			}
			r.report(ctx, "token usage", func(ctx context.Context) error {
				return uh.recordUsage(ctx, []service.ChimeraUsage{usage})
			})
		}
	}
	if mh := loadManagedHooks(kind, r.opts.HooksBundle, r.opts.HooksStateRoot, host); mh != nil {
		opts.OnSessionOpen = mh.openPi
		opts.OnTurnStart = mh.turnStart
		opts.StopGate = mh.stopPi
	}
	return opts
}

func (r *piRun) publish(ctx context.Context, endpoint string) (func(), error) {
	if err := pibridge.WriteLockfile(r.runtimeDir, r.opts.TaskID, pibridge.Lockfile{
		PID: os.Getpid(), Port: r.port, CWD: r.cwd, SessionID: r.opts.TaskID, URL: endpoint,
		StartedAt: time.Now().UnixMilli(), Version: pibridge.ProtocolVersion,
	}); err != nil {
		return nil, err
	}
	if err := r.host.Bind(ctx, endpoint); err != nil {
		pibridge.RemoveLockfile(r.runtimeDir, r.opts.TaskID, endpoint)
		return nil, err
	}
	return func() {
		_ = r.host.Unbind(context.Background(), endpoint)
		pibridge.RemoveLockfile(r.runtimeDir, r.opts.TaskID, endpoint)
	}, nil
}

func (r *piRun) open(ctx context.Context, bridge *pibridge.Bridge, agent ACPAgentProcess) error {
	err := bridge.Start(ctx)
	var identity *pibridge.IdentityError
	switch {
	case errors.As(err, &identity):
		return err
	case err != nil:
		r.report(ctx, "the error", func(ctx context.Context) error { return r.host.Activity(ctx, store.ActivityError, r.cwd) })
		detail := piLogSummary(r.logPath)
		if detail != "" {
			r.out.line("Pi error: " + detail)
		} else {
			r.out.line("Pi error: " + err.Error())
		}
		if r.session.AgentKind == "quaver" || r.session.Eval != nil {
			return err
		}
		// If Pi already exited (e.g. missing resume session, invalid flag),
		// surface the error immediately instead of waiting silently.
		select {
		case <-agent.Exited:
			if detail != "" {
				return fmt.Errorf("Pi failed to start: %s (%w; see %s)", detail, err, r.logPath)
			}
			return fmt.Errorf("Pi failed to start: %w (see %s)", err, r.logPath)
		default:
		}
	case r.opts.In != nil:
		go readLines(ctx, r.opts.In, bridge.Send)
	}
	return nil
}

func (r *piRun) stop(bridge *pibridge.Bridge, agent ACPAgentProcess) {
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

func (r *piRun) wait(ctx context.Context, agent ACPAgentProcess, serveErr <-chan error) error {
	select {
	case <-ctx.Done():
		return nil
	case <-agent.Exited:
		if err := agent.Err(); err != nil {
			if detail := piLogSummary(r.logPath); detail != "" {
				return fmt.Errorf("Pi exited: %s (%w; see %s)", detail, err, r.logPath)
			}
			return fmt.Errorf("Pi exited: %w (see %s)", err, r.logPath)
		}
		return nil
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serving the bridge: %w", err)
	}
}

func piLogSummary(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	if len(lines) > 4 {
		lines = lines[len(lines)-4:]
	}
	summary := strings.TrimSpace(strings.Join(lines, " | "))
	if len(summary) > 400 {
		summary = summary[len(summary)-400:]
	}
	return summary
}
