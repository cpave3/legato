package tmux

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

// Options configures the tmux Manager.
type Options struct {
	// EscapeKey is the tmux key binding used to detach. Default: "C-]".
	EscapeKey string
	// LookPath overrides exec.LookPath for testing. If nil, uses exec.LookPath.
	LookPath func(name string) (string, error)
}

// Manager wraps tmux CLI operations.
type Manager struct {
	tmuxPath      string
	escapeKey     string
	guardMu       sync.RWMutex
	deliveryGuard func(string, string) error
	// answerGuard checks AnswerPrompt's deliveries: the owner's
	// foreground/lifecycle check for answering a prompt on screen.
	answerGuard func(string, string) error
}

// New creates a Manager, verifying tmux is available.
func New(opts Options) (*Manager, error) {
	lookup := opts.LookPath
	if lookup == nil {
		lookup = exec.LookPath
	}

	path, err := lookup("tmux")
	if err != nil {
		return nil, fmt.Errorf("tmux not found: %w", err)
	}

	escapeKey := opts.EscapeKey
	if escapeKey == "" {
		escapeKey = "C-]"
	}

	return &Manager{
		tmuxPath:  path,
		escapeKey: escapeKey,
	}, nil
}

// Spawn creates a new detached tmux session with the given name and working directory.
// Width and height set the initial pane geometry via -x/-y flags; zero values omit the flags.
// Optional env vars are injected via -e flags so the initial shell inherits them.
func (m *Manager) Spawn(name, workDir string, width, height int, envVars ...string) error {
	args := []string{"new-session", "-d", "-s", name, "-c", workDir}
	if width > 0 && height > 0 {
		args = append(args, "-x", fmt.Sprintf("%d", width), "-y", fmt.Sprintf("%d", height))
	}
	cmd := m.withEnv(args, envVars)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tmux new-session: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// RunInPane replaces the process of the session's pane with argv, which tmux
// runs without a shell of its own (it follows --). This is how an agent is
// launched: the launch is the pane's process, never a line typed into the
// shell the session started with, which may still be starting up (its rc
// files and first prompt run other programs in the foreground, LEG-689).
// Env vars are given again with -e, and PATH as this command's own, since
// tmux gives a pane the PATH of the client that made it.
func (m *Manager) RunInPane(name string, argv []string, envVars ...string) error {
	if len(argv) == 0 {
		return fmt.Errorf("tmux respawn-pane: no command")
	}
	args := []string{"respawn-pane", "-k", "-t", name}
	cmd := m.withEnv(args, envVars, append([]string{"--"}, argv...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tmux respawn-pane: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// withEnv adds envVars to a tmux command as -e flags, then tail, and gives
// the command itself the PATH among them.
func (m *Manager) withEnv(args, envVars []string, tail ...string) *exec.Cmd {
	path, hasPath := "", false
	for _, e := range envVars {
		args = append(args, "-e", e)
		if v, ok := strings.CutPrefix(e, "PATH="); ok {
			path, hasPath = v, true
		}
	}
	args = append(args, tail...)
	cmd := exec.Command(m.tmuxPath, args...)
	if hasPath {
		// tmux gives the pane the PATH of this command, not the one in -e.
		cmd.Env = append(os.Environ(), "PATH="+path)
	}
	return cmd
}

// Kill destroys a tmux session. Returns nil if the session doesn't exist.
func (m *Manager) Kill(name string) error {
	cmd := exec.Command(m.tmuxPath, "kill-session", "-t", name)
	if err := cmd.Run(); err != nil {
		// If session doesn't exist, that's fine
		if m.isNotFoundError(name) {
			return nil
		}
		return fmt.Errorf("tmux kill-session: %w", err)
	}
	return nil
}

// Capture returns the current visible content of the session's pane.
func (m *Manager) Capture(name string) (string, error) {
	cmd := exec.Command(m.tmuxPath, "capture-pane", "-t", name, "-p")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("tmux capture-pane: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return string(out), nil
}

// CaptureWithEscapes returns the pane content including ANSI escape sequences
// and the full scrollback history (not just the visible viewport). Suitable
// for feeding into a terminal emulator (e.g. xterm.js) but not for text
// processing (use Capture for that).
func (m *Manager) CaptureWithEscapes(name string) (string, error) {
	cmd := exec.Command(m.tmuxPath, "capture-pane", "-t", name, "-p", "-e", "-S", "-")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("tmux capture-pane: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return string(out), nil
}

// Attach returns an exec.Cmd that attaches to the named tmux session.
// The escape key is set as the detach binding for this session.
// Use with tea.ExecProcess to suspend Bubbletea.
func (m *Manager) Attach(name string) *exec.Cmd {
	// We run a shell that first sets the escape key binding, then attaches.
	// This avoids modifying the user's global tmux config.
	script := fmt.Sprintf(
		`%s set-option -t %s -g prefix None \; bind-key -n %s detach-client \; attach-session -t %s`,
		m.tmuxPath, name, m.escapeKey, name,
	)
	return exec.Command("sh", "-c", script)
}

// ListSessions returns the names of all legato-prefixed tmux sessions.
func (m *Manager) ListSessions() ([]string, error) {
	cmd := exec.Command(m.tmuxPath, "list-sessions", "-F", "#{session_name}")
	out, err := cmd.CombinedOutput()
	if err != nil {
		// No server running = no sessions. With no socket at all (after
		// the machine restarts) tmux cannot connect: no server either.
		if noServer(string(out)) {
			return nil, nil
		}
		return nil, fmt.Errorf("tmux list-sessions: %s: %w", strings.TrimSpace(string(out)), err)
	}

	var sessions []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "legato-") {
			sessions = append(sessions, line)
		}
	}
	return sessions, nil
}

// noServer says whether tmux's output means there is no server to ask.
func noServer(out string) bool {
	return strings.Contains(out, "no server running") ||
		strings.Contains(out, "no sessions") ||
		(strings.Contains(out, "error connecting to") && strings.Contains(out, "No such file or directory"))
}

// IsAlive checks whether a tmux session with the given name exists.
func (m *Manager) IsAlive(name string) (bool, error) {
	cmd := exec.Command(m.tmuxPath, "has-session", "-t", name)
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	// Exit code 1 means session doesn't exist — not an error for our purposes.
	if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("tmux has-session: %w", err)
}

// SetDeliveryGuard installs the agent owner's foreground/lifecycle check. All
// agent input fails closed until an owner supplies it, including raw UI keys.
func (m *Manager) SetDeliveryGuard(guard func(string, string) error) {
	m.guardMu.Lock()
	defer m.guardMu.Unlock()
	m.deliveryGuard = guard
}

// SetAnswerGuard installs the check AnswerPrompt makes before it presses a
// prompt's answer. Answers fail closed until an owner supplies it.
func (m *Manager) SetAnswerGuard(guard func(string, string) error) {
	m.guardMu.Lock()
	defer m.guardMu.Unlock()
	m.answerGuard = guard
}

// AnswerPrompt answers a prompt the session's screen shows: it presses keys
// (named keys, such as "Down"), types text literally if there is any, and
// presses Enter after it when submit is set. Its caller has read these keys
// off the screen as one of the prompt's answers; the answer guard decides
// whether the pane may take them. The pane is pinned for the whole answer.
func (m *Manager) AnswerPrompt(name string, keys []string, text string, submit bool) error {
	m.guardMu.RLock()
	guard := m.answerGuard
	m.guardMu.RUnlock()
	pane, err := m.checkDeliveryWith(name, guard)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := m.sendKeys(pane, key, false); err != nil {
			return err
		}
	}
	if text == "" {
		return nil
	}
	// -l types the text as it is: with only --, tmux still reads a text
	// such as "Enter" as the key of that name.
	if out, err := exec.Command(m.tmuxPath, "send-keys", "-t", pane, "-l", "--", text).CombinedOutput(); err != nil {
		return fmt.Errorf("tmux send-keys: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if !submit {
		return nil
	}
	time.Sleep(sendKeysInterCallGap)
	return m.sendKeys(pane, "Enter", false)
}

// TypeMessage types a message into the session's pane as a person would paste
// it, and presses Enter: one bracketed paste, so new lines and quotes arrive as
// they are and only the Enter submits. ready decides whether the pane may take
// it, given the command in its foreground and its screen: a shell would run the
// text, and a menu or a dialog take the Enter as its answer.
func (m *Manager) TypeMessage(name, text string, ready func(command, screen string) error) error {
	text = pasteable(text)
	if text == "" {
		return errors.New("there is no text to type")
	}
	// Pin the pane: a later focus change must not redirect the text.
	pane, command, err := m.foregroundPane(name)
	if err != nil {
		return fmt.Errorf("typing into %s: %w", name, err)
	}
	screen, err := m.Capture(pane)
	if err != nil {
		return err
	}
	if err := ready(command, screen); err != nil {
		return err
	}
	// Someone scrolling back in the pane is in copy mode, which would take
	// the Enter. Leaving it fails when the pane is in no mode.
	// codeeval-ignore lost-errors/ignored-error: a pane in no mode is the usual case
	_ = exec.Command(m.tmuxPath, "send-keys", "-t", pane, "-X", "cancel").Run()
	buffer := "legato-" + strings.TrimPrefix(pane, "%")
	load := exec.Command(m.tmuxPath, "load-buffer", "-b", buffer, "-")
	load.Stdin = strings.NewReader(text)
	if out, err := load.CombinedOutput(); err != nil {
		return fmt.Errorf("tmux load-buffer: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command(m.tmuxPath, "paste-buffer", "-p", "-r", "-d", "-b", buffer, "-t", pane).CombinedOutput(); err != nil {
		return fmt.Errorf("tmux paste-buffer: %w: %s", err, strings.TrimSpace(string(out)))
	}
	time.Sleep(pasteSettleGap)
	return m.sendKeys(pane, "Enter", false)
}

// pasteSettleGap is the pause between a paste and its Enter: longer than
// between typed text and Enter, since a long paste takes the tool a moment.
const pasteSettleGap = 200 * time.Millisecond

// pasteable is text without the control characters that would end a bracketed
// paste early or act as keys; new lines and tabs stay.
func pasteable(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text))
}

func (m *Manager) checkDelivery(name string) (paneID string, err error) {
	m.guardMu.RLock()
	guard := m.deliveryGuard
	m.guardMu.RUnlock()
	return m.checkDeliveryWith(name, guard)
}

func (m *Manager) checkDeliveryWith(name string, guard func(string, string) error) (paneID string, err error) {
	defer func() {
		if err != nil {
			log.Printf("tmux agent input refused session=%s: %v", name, err)
		}
	}()
	if guard == nil {
		return "", fmt.Errorf("agent input to %s not delivered: no foreground verifier", name)
	}
	// Pin the active pane: a later focus change must not redirect these keys.
	pane, command, err := m.foregroundPane(name)
	if err != nil {
		return "", fmt.Errorf("agent input to %s not delivered: %w", name, err)
	}
	if err := guard(name, command); err != nil {
		return "", err
	}
	return pane, nil
}

func (m *Manager) foregroundPane(name string) (string, string, error) {
	out, err := exec.Command(m.tmuxPath, "display-message", "-p", "-t", name, "#{pane_id} #{pane_current_command}").Output()
	if err != nil {
		return "", "", fmt.Errorf("foreground probe: %w", err)
	}
	pane, command, ok := strings.Cut(strings.TrimSpace(string(out)), " ")
	if !ok || pane == "" || command == "" {
		return "", "", fmt.Errorf("missing foreground identity")
	}
	return pane, command, nil
}

// SendKeys sends literal text to the named tmux session's active pane.
// The payload follows -- to separate it from tmux options.
func (m *Manager) SendKeys(name, keys string) error {
	pane, err := m.checkDelivery(name)
	if err != nil {
		return err
	}
	return m.sendKeys(pane, keys, true)
}

func (m *Manager) sendKeys(name, keys string, literal bool) error {
	args := []string{"send-keys", "-t", name}
	if literal {
		args = append(args, "--")
	}
	args = append(args, keys)
	cmd := exec.Command(m.tmuxPath, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tmux send-keys: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// SendKey sends a named key (e.g. "Enter", "Escape") to the session.
// Unlike SendKeys, this does NOT use -- so tmux interprets key names.
func (m *Manager) SendKey(name, key string) error {
	pane, err := m.checkDelivery(name)
	if err != nil {
		return err
	}
	return m.sendKeys(pane, key, false)
}

// SendKeysLine sends a line of text followed by Enter as two separate
// `tmux send-keys` calls with a small delay between them.
//
// Why split + delay instead of one call: any TUI receiver with bracketed-paste
// mode enabled (bash, Chimera, anything using a modern input library) treats
// text+Enter delivered in one tmux invocation as a paste — and the Enter
// inside a paste is interpreted as a literal newline rather than a submit.
// The split, with a brief gap, prevents the receiver from coalescing the
// keys into a paste envelope. Confirmed broken with single-call delivery
// against Chimera's input handler.
//
// Use this for any send-keys that should result in an executed/submitted
// input to an agent — prompts and conductor wake-ups. An agent's launch is
// never typed: it is the pane's process (RunInPane).
//
// Higher-level callers that fire multiple SendKeysLine calls in rapid
// succession to the same target should serialize them (e.g. SwarmService's
// per-conductor mutex) and add a small inter-message gap so the receiver
// can process each turn before the next arrives.
func (m *Manager) SendKeysLine(name, line string) error {
	if err := m.SendKeys(name, line); err != nil {
		return err
	}
	time.Sleep(sendKeysInterCallGap)
	return m.SendKey(name, "Enter")
}

// IsShellCommand identifies shells, which can execute arbitrary message text.
func IsShellCommand(command string) bool {
	switch strings.TrimPrefix(filepath.Base(command), "-") {
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "nu", "csh", "tcsh":
		return true
	}
	return false
}

// sendKeysInterCallGap is the pause between the text and Enter halves of a
// SendKeysLine. Long enough that any bracketed-paste accumulator at the
// receiver clears between the two key events; short enough that humans don't
// notice latency on legato-driven input.
const sendKeysInterCallGap = 75 * time.Millisecond

// SendKeysMultiline delivers a payload that may contain newlines or quote
// characters. When the payload is multi-line or contains characters that
// would otherwise need careful escaping when sent through tmux, the message
// is base64-encoded and wrapped: `[swarm event b64:<encoded>]\n`. Receiving
// agents are expected to decode `b64:` envelopes via their role prompt.
//
// For single-line payloads with no embedded quotes or newlines, this is
// equivalent to SendKeysLine.
func (m *Manager) SendKeysMultiline(name, payload string) error {
	if needsBase64(payload) {
		encoded := base64.StdEncoding.EncodeToString([]byte(payload))
		return m.SendKeysLine(name, "[swarm event b64:"+encoded+"]")
	}
	return m.SendKeysLine(name, payload)
}

// needsBase64 reports whether the payload contains characters that warrant
// base64 wrapping for safe send-keys delivery (newlines, embedded literal
// quotes, or carriage returns).
func needsBase64(s string) bool {
	return strings.ContainsAny(s, "\n\r\"")
}

// PipeOutput starts piping the pane's PTY output to a FIFO and returns
// a reader for that stream. Call the returned close func to stop piping
// and clean up the FIFO.
func (m *Manager) PipeOutput(name string) (io.Reader, func(), error) {
	dir, err := os.MkdirTemp("", "legato-pipe-*")
	if err != nil {
		return nil, nil, fmt.Errorf("creating pipe dir: %w", err)
	}

	fifoPath := filepath.Join(dir, "pane.fifo")
	if err := syscall.Mkfifo(fifoPath, 0600); err != nil {
		os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("mkfifo: %w", err)
	}

	// Clear any stale pipe-pane from a previous process before starting a new one.
	exec.Command(m.tmuxPath, "pipe-pane", "-t", name).Run()

	// Start pipe-pane — tmux writes pane output to cat which writes to the FIFO.
	cmd := exec.Command(m.tmuxPath, "pipe-pane", "-o", "-t", name,
		fmt.Sprintf("cat > %s", fifoPath))
	if out, err := cmd.CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("tmux pipe-pane: %s: %w", strings.TrimSpace(string(out)), err)
	}

	// Open FIFO for reading (this blocks until the writer opens it, which
	// pipe-pane's cat does immediately).
	f, err := os.Open(fifoPath)
	if err != nil {
		// Stop the pipe and clean up.
		exec.Command(m.tmuxPath, "pipe-pane", "-t", name).Run()
		os.RemoveAll(dir)
		return nil, nil, fmt.Errorf("opening fifo: %w", err)
	}

	cleanup := func() {
		// Stop pipe-pane (no shell-command arg = close existing pipe).
		exec.Command(m.tmuxPath, "pipe-pane", "-t", name).Run()
		f.Close()
		os.RemoveAll(dir)
	}

	return f, cleanup, nil
}

// SetEnv sets an environment variable in the given tmux session.
// The variable will be available to new processes started in the session.
func (m *Manager) SetEnv(sessionName, key, value string) error {
	cmd := exec.Command(m.tmuxPath, "set-environment", "-t", sessionName, key, value)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tmux set-environment: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// SessionEnvironment returns the environment stored on a tmux session.
func (m *Manager) SessionEnvironment(sessionName string) ([]string, error) {
	cmd := exec.Command(m.tmuxPath, "show-environment", "-t", sessionName)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("tmux show-environment: %s: %w", strings.TrimSpace(string(out)), err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	env := make([]string, 0, len(lines))
	for _, line := range lines {
		if line != "" && !strings.HasPrefix(line, "-") {
			env = append(env, line)
		}
	}
	return env, nil
}

// PaneCommands returns a map of legato-prefixed session names to their
// current foreground process name. Returns an empty map when no sessions match.
func (m *Manager) PaneCommands() (map[string]string, error) {
	cmd := exec.Command(m.tmuxPath, "list-panes", "-a",
		"-F", "#{session_name} #{pane_current_command}",
		"-f", "#{&&:#{m:legato-*,#{session_name}},#{&&:#{window_active},#{pane_active}}}")
	out, err := cmd.CombinedOutput()
	if err != nil {
		if noServer(string(out)) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("tmux list-panes: %s: %w", strings.TrimSpace(string(out)), err)
	}

	result := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 2)
		if len(parts) == 2 {
			result[parts[0]] = parts[1]
		}
	}
	return result, nil
}

// ShellReturned distinguishes an idle pane shell from a foreground shell
// wrapper waiting for an agent (for example sh -> bwrap -> chimera). A shell
// name alone is not evidence of exit. Probe failures never confirm a return.
func (m *Manager) ShellReturned(name string) (bool, error) {
	out, err := exec.Command(m.tmuxPath, "display-message", "-p", "-t", name, "#{pane_pid} #{pane_current_command}").Output()
	if err != nil {
		return false, fmt.Errorf("shell return pane probe: %w", err)
	}
	pid, command, ok := strings.Cut(strings.TrimSpace(string(out)), " ")
	if !ok || pid == "" {
		return false, fmt.Errorf("shell return probe: missing pane identity")
	}
	if !IsShellCommand(command) {
		return false, nil
	}
	// Both Linux and macOS ps provide these fields. Inspect the pane's root
	// shell, not tmux's chosen foreground process, and keep it while it has
	// children even when a non-job-control wrapper shares its process group.
	out, err = exec.Command("ps", "-ax", "-o", "pid=,ppid=,comm=").Output()
	if err != nil {
		return false, fmt.Errorf("shell return process probe: %w", err)
	}
	rootShell := false
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		if fields[1] == pid {
			return false, nil
		}
		if fields[0] == pid {
			rootShell = IsShellCommand(fields[2])
		}
	}
	return rootShell, nil
}

// SetOption sets a tmux option on the given session.
func (m *Manager) SetOption(sessionName, key, value string) error {
	cmd := exec.Command(m.tmuxPath, "set-option", "-t", sessionName, key, value)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("tmux set-option: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func (m *Manager) isNotFoundError(name string) bool {
	alive, _ := m.IsAlive(name)
	return !alive
}
