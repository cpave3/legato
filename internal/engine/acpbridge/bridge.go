// Package acpbridge serves one Agent Client Protocol (ACP) session to Legato
// in the native agent protocol Legato already speaks to Chimera, Claude Code
// and Codex.
//
// An ACP agent (`agy acp`, say) is a child process that speaks JSON-RPC 2.0
// over its stdin and stdout, one message per line. The bridge is its client:
// it opens a session (session/new, or session/load to resume one), sends
// prompts, and turns what the agent reports (session/update) into the native
// events the panel reads. The agent's requests (session/request_permission,
// elicitation/create) become the panel's permission and question cards, and
// Legato's messages, interrupts and answers go back as ACP calls.
//
// The package knows nothing of Legato or of any one agent: what differs
// between agents (how a system prompt is given, whether a message may steer
// a running turn) is in a Profile.
package acpbridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/leaf/jsonreply"
	"github.com/cpave3/legato/internal/leaf/replaystream"
	"github.com/cpave3/legato/internal/leaf/toolclock"
)

// ProtocolVersion names the bridge to Legato in GET /v1/instance and in its
// lockfile.
const ProtocolVersion = "legato-acp-bridge/1"

// acpVersion is the ACP protocol version the bridge speaks.
const acpVersion = 1

// Profile is what one ACP agent needs that the protocol does not say.
type Profile struct {
	// Kind is Legato's name for the agent tool ("antigravity").
	Kind string
	// Label names it to people ("Antigravity").
	Label string
	// ModelProvider names its models to the panel, which shows provider/model.
	ModelProvider string
	// SystemPromptMeta, when set, is the session/new _meta that carries a
	// system prompt; nil means the agent takes none, and a system prompt is
	// sent ahead of the first prompt instead.
	SystemPromptMeta func(prompt string) map[string]any
	// SteerWhileBusy says a session/prompt sent during a turn joins that
	// turn. Without it a message waits for the turn to end.
	SteerWhileBusy bool
	// SignInHint is what the person is told when the agent says it needs a
	// login (ACP error -32000).
	SignInHint string
	// CompactCommand, when set, is the prompt that makes the agent compact
	// its conversation (a slash command it expands); "" means it cannot be
	// compacted from Legato.
	CompactCommand string
}

// MCPServer is a stdio MCP server the agent is to start for the session.
type MCPServer struct {
	Name    string        `json:"name"`
	Command string        `json:"command"`
	Args    []string      `json:"args"`
	Env     []EnvVariable `json:"env"`
}

// EnvVariable is one variable of an MCP server's environment.
type EnvVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Options configures a Bridge.
type Options struct {
	// TaskID is the Legato task the session runs for. It names the session
	// Legato sees.
	TaskID string
	// Token, when set, is a secret first path segment every request must carry.
	Token string
	// CWD is the directory the session works in.
	CWD     string
	Profile Profile
	// AgentInput is the agent's stdin and AgentOutput its stdout.
	AgentInput  io.WriteCloser
	AgentOutput io.Reader
	// SystemPrompt is Legato's role prompt for the session.
	SystemPrompt string
	// Prompt is the first message: the brief, or the kickoff. Empty sends
	// none. A resumed session is not sent it.
	Prompt string
	// ResumeSessionID, when set, is the agent's session to resume with
	// session/load. A session the agent no longer has is started anew.
	ResumeSessionID string
	// NewSessionPrompt, when set, is asked for the system prompt of the new
	// session that replaces a resumed one the agent no longer has: a resume
	// launches with no system prompt, so the host gives what a fresh session
	// needs (an engram's boot packet). Its error is shown, and the session
	// opens with none.
	NewSessionPrompt func(ctx context.Context) (string, error)
	// MCPServers are given to the session: Legato's own tools among them.
	MCPServers []MCPServer
	// AdditionalDirectories are folders besides CWD the session may use.
	AdditionalDirectories []string
	// Model and Mode, when set, are chosen for the session as it opens.
	Model string
	Mode  string
	// OnIdentity records the agent's session ID and where it works, to
	// resume it later. A failure ends Start with an *IdentityError.
	OnIdentity func(sessionID, cwd string) error
	// OnActivity is told what the agent does: ActivityWorking,
	// ActivityWaiting or ActivityIdle, in order, each change once.
	OnActivity func(activity string)
	// OnSubagents is told the subagents that run each time that list
	// changes, in order with OnActivity: a turn that ends reports its
	// subagents gone before it reports idle.
	OnSubagents func([]Subagent)
	// OnTurnEnded is told how a turn ended that did not end cleanly
	// ("interrupted", "failed"), after OnActivity is told it is idle.
	OnTurnEnded func(reason string)
	// OnUserMessage is told the text of each message Legato or the person
	// sent the agent, not the launch prompt and not a replayed one.
	OnUserMessage func(text string)
	// OnTools is told when the agent last called a tool, and since when a
	// call runs, at most every 30 seconds. It must not block.
	OnTools func(toolclock.Report)
	// OnEvent is told each native event as it is published, decoded from its
	// JSON, for a plain transcript. It is called with the bridge's lock
	// held: it must not block or call the bridge.
	OnEvent func(map[string]any)
	// StopGate, when set, is asked at each turn that ended cleanly
	// (stopReason end_turn, not a compaction) whether it may end. While it
	// runs the turn stays open: the session is busy, its activity working,
	// and a message sent meanwhile waits. A block's Reason is sent as the
	// next session/prompt of the same turn, after which the gate is asked
	// again; anything else ends the turn. ctx is cancelled by Interrupt,
	// Shutdown and Close, and a cancelled gate ends the turn interrupted.
	StopGate func(ctx context.Context, stop Stop) StopDecision
	// OnSessionOpen, when set, is told once the session is open, new or
	// resumed, before the first prompt. What it returns, when not empty,
	// goes ahead of the next message as context.
	OnSessionOpen func(ctx context.Context, opened Opened) string
	// OnTurnStart, when set, is told when a turn starts: not when a
	// steering prompt or a stop gate's continuation joins one.
	OnTurnStart func()
	// Now overrides the clock in tests.
	Now func() time.Time
}

// Opened is the session as it opened.
type Opened struct {
	SessionID string
	CWD       string
	// Resumed says it was loaded from the agent's history.
	Resumed bool
}

// Stop is a turn that ended cleanly, as the StopGate is asked about it.
type Stop struct {
	SessionID string
	CWD       string
	// Seq counts the stops this bridge has gated, from 1, so no two are
	// alike.
	Seq int
	// ContinuationActive says the turn goes on from a block of the gate.
	ContinuationActive bool
	// LastAssistantMessage is the text of the turn's last reply.
	LastAssistantMessage string
}

// StopDecision is what a StopGate decided: Block with the Reason to send the
// agent, or let the turn end.
type StopDecision struct {
	Block  bool
	Reason string
}

// The activities a bridge reports.
const (
	ActivityWorking = "working"
	ActivityWaiting = "waiting"
	ActivityIdle    = "idle"
)

// SignInError is an agent that needs a login before it opens a session.
type SignInError struct {
	Hint string
	Err  error
}

func (e *SignInError) Error() string {
	if e.Hint == "" {
		return "the agent is not signed in: " + e.Err.Error()
	}
	return "the agent is not signed in: " + e.Hint
}
func (e *SignInError) Unwrap() error { return e.Err }

// IdentityError means the host could not record the agent's session ID.
type IdentityError struct{ Err error }

func (e *IdentityError) Error() string { return e.Err.Error() }
func (e *IdentityError) Unwrap() error { return e.Err }

// agentCapabilities is what the agent says it can do, as far as the bridge
// cares.
type agentCapabilities struct {
	LoadSession         bool `json:"loadSession"`
	SessionCapabilities struct {
		Close *struct{} `json:"close"`
	} `json:"sessionCapabilities"`
}

// Bridge holds one ACP session's conversation state and serves it.
type Bridge struct {
	opts    Options
	profile Profile
	conn    *conn
	now     func() time.Time
	tools   *toolclock.Clock

	// ctx lives as long as the bridge: a turn's session/prompt waits on it.
	ctx    context.Context
	cancel context.CancelFunc

	closeOnce sync.Once
	closed    chan struct{}
	// ended is closed when the agent's output has ended; endErr says why.
	ended  chan struct{}
	endErr error

	activities chan hostReport
	activityWG sync.WaitGroup

	mu           sync.Mutex
	session      *session
	stream       *replaystream.Stream
	capabilities agentCapabilities
	// resumed says the session was loaded rather than started.
	resumed bool
	// activity is the last activity reported.
	activity string
	// subagentsReported are the subagents last reported running.
	subagentsReported []Subagent
	commands          []commandInfo
	// compacting is set while a turn Legato started to compact runs.
	compacting bool
	// gateCancel is set while the stop gate runs, and cancels it.
	gateCancel context.CancelFunc
	// stops counts the gated stops; continuing says the turn goes on from
	// a block.
	stops      int
	continuing bool
}

// New creates a Bridge for an agent whose stdin and stdout are in opts.
// Start opens the session.
func New(opts Options) *Bridge {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	if opts.Profile.ModelProvider == "" {
		opts.Profile.ModelProvider = opts.Profile.Kind
	}
	ctx, cancel := context.WithCancel(context.Background())
	serverNames := make([]string, 0, len(opts.MCPServers))
	for _, srv := range opts.MCPServers {
		if srv.Name != "" {
			serverNames = append(serverNames, srv.Name)
		}
	}
	b := &Bridge{
		opts:       opts,
		profile:    opts.Profile,
		conn:       newConn(opts.AgentInput),
		now:        now,
		tools:      toolclock.New(toolclock.Every, opts.OnTools),
		ctx:        ctx,
		cancel:     cancel,
		closed:     make(chan struct{}),
		ended:      make(chan struct{}),
		activities: make(chan hostReport, 64),
		session:    newSession(opts.CWD, serverNames...),
		stream:     replaystream.New(randomHex(4), replayLimit, subscriberBuffer),
	}
	b.activityWG.Add(1)
	go b.reportActivities()
	go b.read()
	return b
}

// callTimeout bounds a call that is not a turn. The agent may start a
// language server before it answers initialize.
const callTimeout = 60 * time.Second

// Start introduces the bridge, opens the session (or resumes it) and sends
// the first prompt. It returns once the session is open; the prompt's turn
// runs on.
func (b *Bridge) Start(ctx context.Context) error {
	callCtx, stop := context.WithTimeout(ctx, callTimeout)
	defer stop()
	var initialized struct {
		ProtocolVersion   int               `json:"protocolVersion"`
		AgentCapabilities agentCapabilities `json:"agentCapabilities"`
	}
	initialize := map[string]any{
		"protocolVersion": acpVersion,
		// No fs or terminal: the agent reads, writes and runs commands itself,
		// inside Legato's sandbox. Forms are how it asks the person things.
		"clientCapabilities": map[string]any{"elicitation": map[string]any{"form": map[string]any{}}},
		"clientInfo":         map[string]any{"name": "legato", "title": "Legato", "version": ProtocolVersion},
	}
	if err := b.conn.call(callCtx, "initialize", initialize, &initialized); err != nil {
		return b.failed(fmt.Errorf("starting %s: %w", b.label(), err))
	}
	b.mu.Lock()
	b.capabilities = initialized.AgentCapabilities
	b.mu.Unlock()

	if err := b.open(callCtx); err != nil {
		return err
	}
	b.mu.Lock()
	id, cwd, resumed := b.session.id, b.session.cwd, b.resumed
	b.mu.Unlock()
	if b.opts.OnIdentity != nil {
		if err := b.opts.OnIdentity(id, cwd); err != nil {
			return &IdentityError{Err: fmt.Errorf("saving %s session %s for resume: %w", b.label(), id, err)}
		}
	}
	b.choose(callCtx)
	if b.opts.OnSessionOpen != nil {
		if context := b.opts.OnSessionOpen(b.ctx, Opened{SessionID: id, CWD: cwd, Resumed: resumed}); context != "" {
			b.mu.Lock()
			b.session.appended = append([]string{context}, b.session.appended...)
			b.mu.Unlock()
		}
	}

	var first []string
	if b.opts.SystemPrompt != "" && b.profile.SystemPromptMeta == nil && !resumed {
		first = append(first, b.opts.SystemPrompt)
	}
	if b.opts.Prompt != "" && !resumed {
		b.mu.Lock()
		b.publish(b.session.userMessage(b.opts.Prompt))
		b.mu.Unlock()
		first = append(first, b.opts.Prompt)
	}
	b.mu.Lock()
	held := b.session.held
	b.session.held = nil
	b.mu.Unlock()
	if first = append(first, held...); len(first) > 0 {
		b.prompt(first)
	}
	return nil
}

// open starts the session, or loads the one to resume.
func (b *Bridge) open(ctx context.Context) error {
	servers := b.mcpServers()
	if resume := b.opts.ResumeSessionID; resume != "" {
		loaded, err := b.load(ctx, resume, servers)
		if loaded || err != nil {
			return err
		}
		b.notice(fmt.Sprintf("%s no longer has the conversation to resume (%s); this is a new session.", b.label(), resume))
		if b.opts.NewSessionPrompt != nil {
			prompt, err := b.opts.NewSessionPrompt(ctx)
			if err != nil {
				b.notice(fmt.Sprintf("The new session could not be readied: %v", err))
			} else if prompt != "" && b.opts.SystemPrompt != "" {
				b.opts.SystemPrompt = prompt + "\n\n" + b.opts.SystemPrompt
			} else if prompt != "" {
				b.opts.SystemPrompt = prompt
			}
		}
	}
	return b.openNew(ctx, servers)
}

// openedSession is what session/new and session/load answer.
type openedSession struct {
	SessionID     string         `json:"sessionId"`
	Modes         *modeSet       `json:"modes"`
	ConfigOptions []configOption `json:"configOptions"`
}

// mcpServers are the session's MCP servers, every list present: ACP wants
// args and env even when empty.
func (b *Bridge) mcpServers() []MCPServer {
	servers := append([]MCPServer{}, b.opts.MCPServers...)
	for index := range servers {
		if servers[index].Args == nil {
			servers[index].Args = []string{}
		}
		if servers[index].Env == nil {
			servers[index].Env = []EnvVariable{}
		}
	}
	return servers
}

// load resumes a session with session/load, which replays its history. It
// reports false, with no error, when the agent cannot load one or no
// longer has it: a new session is then opened.
func (b *Bridge) load(ctx context.Context, resume string, servers []MCPServer) (bool, error) {
	b.mu.Lock()
	canLoad := b.capabilities.LoadSession
	if canLoad {
		b.session.id, b.session.replaying = resume, true
	}
	b.mu.Unlock()
	if !canLoad {
		return false, nil
	}
	var opened openedSession
	err := b.conn.call(ctx, "session/load", map[string]any{"sessionId": resume, "cwd": b.opts.CWD, "mcpServers": servers}, &opened)
	b.mu.Lock()
	b.session.replaying = false
	b.publish(b.session.closeOpen())
	b.publish(b.session.settleReplayedUser())
	if err == nil {
		// The replayed turns are over, and agy held each open until its
		// subagents ended.
		b.publish(b.session.endSubagents("stop", b.now().UnixMilli()))
		b.resumed = true
		b.applyOpened(opened.Modes, opened.ConfigOptions)
		b.mu.Unlock()
		return true, nil
	}
	// What a failed load replayed is not this session's history.
	b.session = newSession(b.opts.CWD, b.session.mcpServers...)
	b.publish([]nativeEvent{{"type": "run_finished", "reason": "reset"}})
	b.mu.Unlock()
	switch {
	case IsCode(err, CodeAuthRequired):
		return false, b.signIn(err)
	case IsCode(err, CodeNotFound):
		return false, nil
	}
	return false, b.failed(fmt.Errorf("resuming %s session %s: %w", b.label(), resume, err))
}

// openNew opens a session with session/new.
func (b *Bridge) openNew(ctx context.Context, servers []MCPServer) error {
	params := map[string]any{"cwd": b.opts.CWD, "mcpServers": servers}
	if len(b.opts.AdditionalDirectories) > 0 {
		params["additionalDirectories"] = b.opts.AdditionalDirectories
	}
	if b.opts.SystemPrompt != "" && b.profile.SystemPromptMeta != nil {
		params["_meta"] = b.profile.SystemPromptMeta(b.opts.SystemPrompt)
	}
	var opened openedSession
	if err := b.conn.call(ctx, "session/new", params, &opened); err != nil {
		if IsCode(err, CodeAuthRequired) {
			return b.signIn(err)
		}
		return b.failed(fmt.Errorf("opening a %s session: %w", b.label(), err))
	}
	if opened.SessionID == "" {
		return b.failed(fmt.Errorf("%s opened a session with no ID", b.label()))
	}
	b.mu.Lock()
	b.session.id = opened.SessionID
	b.applyOpened(opened.Modes, opened.ConfigOptions)
	b.mu.Unlock()
	return nil
}

// applyOpened records the modes and config options a session opened or loaded
// with and announces them so a viewer that connected before open refreshes its
// pickers. The caller holds b.mu.
func (b *Bridge) applyOpened(modes *modeSet, options []configOption) {
	beforeMode, beforeAvailable := b.session.modes.current, len(b.session.modes.available)
	b.session.setModes(modes)
	if current := b.session.modes.current; current != "" && (current != beforeMode || len(b.session.modes.available) != beforeAvailable) {
		b.publish([]nativeEvent{{"type": "mode_changed", "mode": current}})
	}
	if options != nil {
		b.publish(b.applyOptions(options))
	}
}

// choose applies the model and mode Legato chose for the session. A choice
// the agent does not offer is reported, not fatal.
func (b *Bridge) choose(ctx context.Context) {
	if model := b.opts.Model; model != "" {
		if err := b.setModel(ctx, model); err != nil {
			b.notice(fmt.Sprintf("The model %s was not set: %v", model, err))
		}
	}
	if mode := b.opts.Mode; mode != "" {
		if err := b.setMode(ctx, mode); err != nil {
			b.notice(fmt.Sprintf("The mode %s was not set: %v", mode, err))
		}
	}
}

func (b *Bridge) label() string {
	if b.profile.Label != "" {
		return b.profile.Label
	}
	return "The ACP agent"
}

// signIn reports an agent that wants a login, in the panel and to the caller.
func (b *Bridge) signIn(err error) error {
	failure := &SignInError{Hint: b.profile.SignInHint, Err: err}
	b.mu.Lock()
	b.publish([]nativeEvent{{"type": "error", "error": failure.Error()}})
	b.mu.Unlock()
	return failure
}

// failed shows an error in the panel and returns it.
func (b *Bridge) failed(err error) error {
	b.mu.Lock()
	b.publish([]nativeEvent{{"type": "error", "error": err.Error()}})
	b.mu.Unlock()
	return err
}

// notice tells the person something about the session, as an error line the
// panel shows: it has no other way to show a note from the bridge.
func (b *Bridge) notice(text string) {
	b.mu.Lock()
	b.publish([]nativeEvent{{"type": "error", "error": text}})
	b.mu.Unlock()
}

// Resumed says the session was loaded from the agent's history.
func (b *Bridge) Resumed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.resumed
}

// SessionID is the agent's session ID, "" until the session is open.
func (b *Bridge) SessionID() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.session.id
}

// Ended is closed when the agent's output has ended: it exited.
func (b *Bridge) Ended() <-chan struct{} { return b.ended }

// Err is why the agent's output ended, nil for a clean end.
func (b *Bridge) Err() error {
	select {
	case <-b.ended:
		return b.endErr
	default:
		return nil
	}
}

// read serves the agent's output until it ends. Nothing it does may wait on
// a call's answer: this goroutine is what delivers them.
func (b *Bridge) read() {
	err := b.conn.serve(b.opts.AgentOutput, b.handle)
	b.endErr = err
	close(b.ended)
	select {
	case <-b.closed:
		return
	default:
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// A turn in progress ends with its prompt, which fails and says so.
	if !b.session.busy() {
		b.publish([]nativeEvent{{"type": "error", "error": b.label() + " exited."}})
	}
}

func (b *Bridge) handle(incoming message) {
	if len(incoming.ID) > 0 {
		b.request(incoming)
		return
	}
	if incoming.Method != "session/update" {
		return
	}
	var params struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if json.Unmarshal(incoming.Params, &params) != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session.id != "" && params.SessionID != "" && params.SessionID != b.session.id {
		return
	}
	b.publish(toolclock.Follow(b.tools, b.applyUpdate(params.Update), b.now()))
	b.reportSubagents()
}

// request takes a request the agent made of the bridge. Answers are written
// off the reading goroutine, so a full stdin pipe cannot stop it reading.
func (b *Bridge) request(incoming message) {
	reply := func(result any) { go func() { _ = b.conn.respond(incoming.ID, result) }() }
	switch incoming.Method {
	case "session/request_permission":
		var params permissionParams
		if json.Unmarshal(incoming.Params, &params) != nil {
			go func() { _ = b.conn.respondError(incoming.ID, -32602, "invalid params") }()
			return
		}
		b.mu.Lock()
		raised, ok := b.session.permissionRequest(incoming.ID, params)
		if !ok {
			b.mu.Unlock()
			reply(map[string]any{"outcome": map[string]any{"outcome": "cancelled"}})
			return
		}
		b.raise(raised)
		b.mu.Unlock()
	case "elicitation/create":
		var params elicitationParams
		if json.Unmarshal(incoming.Params, &params) != nil {
			go func() { _ = b.conn.respondError(incoming.ID, -32602, "invalid params") }()
			return
		}
		raised, ok := formRequest(incoming.ID, params)
		if params.Mode != "" && params.Mode != "form" || !ok {
			// Only forms are shown; a link to open is not.
			reply(map[string]any{"action": "decline"})
			return
		}
		b.mu.Lock()
		b.raise(raised)
		b.mu.Unlock()
	default:
		go func() {
			_ = b.conn.respondError(incoming.ID, codeMethodNotFound, "Legato does not offer "+incoming.Method)
		}()
	}
}

// raise puts a request to the person in Legato. The caller holds b.mu.
func (b *Bridge) raise(raised request) {
	if b.session.pendingIndex(raised.requestID) >= 0 {
		return
	}
	b.publish(b.session.closeOpen())
	b.session.pending = append(b.session.pending, raised)
	b.publish([]nativeEvent{raised.raisedEvent()})
	b.reportActivity()
}

// reportActivity reports the activity the session's state says, if it
// changed. The caller holds b.mu.
func (b *Bridge) reportActivity() {
	b.reportSubagents()
	activity := ActivityIdle
	switch {
	case len(b.session.pending) > 0:
		activity = ActivityWaiting
	case b.session.busy():
		activity = ActivityWorking
	}
	if activity == b.activity || b.opts.OnActivity == nil {
		b.activity = activity
		return
	}
	b.activity = activity
	b.toHost(hostReport{activity: activity})
}

// reportSubagents reports the subagents that run, if that changed. The
// caller holds b.mu.
func (b *Bridge) reportSubagents() {
	running := b.session.runningSubagents()
	if slices.Equal(running, b.subagentsReported) || b.opts.OnSubagents == nil {
		return
	}
	b.subagentsReported = running
	b.toHost(hostReport{subagents: running, listed: true})
}

// hostReport is one change the host is told of, in order: an activity, or
// the subagents that run.
type hostReport struct {
	activity  string
	subagents []Subagent
	listed    bool
}

func (b *Bridge) toHost(report hostReport) {
	select {
	case b.activities <- report:
	default:
		// codeeval-ignore silent-drop: 64 changes behind means the host is
		// gone; the next change reports the state as it is then.
	}
}

func (b *Bridge) reportActivities() {
	defer b.activityWG.Done()
	for {
		select {
		case report := <-b.activities:
			if report.listed {
				b.opts.OnSubagents(report.subagents)
			} else {
				b.opts.OnActivity(report.activity)
			}
		case <-b.closed:
			return
		}
	}
}

// deliver sends a message from Legato or the person. It is shown at once.
// Before the session is open, or while a turn runs on an agent that cannot
// take a message during one, it waits and goes with the next prompt.
func (b *Bridge) deliver(text string, launch bool) {
	b.mu.Lock()
	b.publish(b.session.userMessage(text))
	if b.session.id == "" || b.gateCancel != nil || (b.session.busy() && !b.profile.SteerWhileBusy) {
		b.session.held = append(b.session.held, text)
		b.mu.Unlock()
		b.operatorTurn(text, launch)
		return
	}
	b.mu.Unlock()
	b.operatorTurn(text, launch)
	b.prompt([]string{text})
}

func (b *Bridge) operatorTurn(text string, launch bool) {
	if !launch && b.opts.OnUserMessage != nil {
		go b.opts.OnUserMessage(text)
	}
}

// prompt sends one session/prompt. The turn starts at once; its answer, which
// ends the turn unless another prompt joined it meanwhile, is waited for in
// the background.
func (b *Bridge) prompt(texts []string) {
	b.mu.Lock()
	events := b.session.startTurn()
	b.mu.Unlock()
	if len(events) > 0 && b.opts.OnTurnStart != nil {
		b.opts.OnTurnStart()
	}
	b.mu.Lock()
	b.publish(toolclock.Follow(b.tools, events, b.now()))
	b.mu.Unlock()
	b.send(texts)
}

// send sends one session/prompt in the turn already started, with any
// context appended meanwhile, and waits for its answer in the background.
func (b *Bridge) send(texts []string) {
	b.mu.Lock()
	blocks := make([]map[string]any, 0, len(b.session.appended)+len(texts))
	for _, attached := range b.session.appended {
		blocks = append(blocks, map[string]any{"type": "text", "text": attached})
	}
	b.session.appended = nil
	for _, text := range texts {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	id := b.session.id
	b.reportActivity()
	b.mu.Unlock()
	go b.await(id, blocks)
}

func (b *Bridge) await(id string, blocks []map[string]any) {
	var answered struct {
		StopReason string `json:"stopReason"`
	}
	err := b.conn.call(b.ctx, "session/prompt", map[string]any{"sessionId": id, "prompt": blocks}, &answered)

	b.mu.Lock()
	if b.session.id != id || b.session.prompts == 0 {
		b.mu.Unlock()
		return
	}
	b.session.prompts--
	if b.session.prompts > 0 {
		// The turn goes on: a steering prompt joined it.
		b.mu.Unlock()
		return
	}
	reason, failure := turnEnd(answered.StopReason, err, b.label())
	if reason == "stop" && b.opts.StopGate != nil && !b.compacting {
		var goesOn bool
		if reason, goesOn = b.gateTurn(id); goesOn {
			return
		}
	}
	b.continuing = false
	b.publish(toolclock.Follow(b.tools, b.session.finishTurn(reason, failure, b.now().UnixMilli()), b.now()))
	b.turnDone()
	expired := b.session.expired
	b.session.expired = nil
	b.reportActivity()
	held := b.session.held
	b.session.held = nil
	b.mu.Unlock()

	for _, pending := range expired {
		_ = b.conn.respond(pending.rpcID, pending.cancelAnswer())
	}
	if reason != "stop" && b.opts.OnTurnEnded != nil {
		ended := "failed"
		if reason == "interrupted" {
			ended = "interrupted"
		}
		b.opts.OnTurnEnded(ended)
	}
	if len(held) > 0 && !errors.Is(err, errClosed) {
		b.prompt(held)
	}
}

// gateTurn runs the stop gate on a turn that ended cleanly, the turn kept
// open meanwhile. The caller holds b.mu. goesOn says the turn did not end
// (the gate blocked, or the session changed): b.mu is then let go of, and
// the caller returns. Otherwise reason is how the turn ends.
func (b *Bridge) gateTurn(id string) (reason string, goesOn bool) {
	b.session.prompts = 1
	b.publish(b.session.closeOpen())
	decision, cancelled := b.gate(id)
	switch {
	case b.session.id != id:
		b.mu.Unlock()
		return "", true
	case cancelled:
		b.session.prompts = 0
		return "interrupted", false
	case !decision.Block || strings.TrimSpace(decision.Reason) == "":
		b.session.prompts = 0
		return "stop", false
	}
	b.continuing = true
	b.publish(b.session.userMessage(decision.Reason))
	texts := append([]string{decision.Reason}, b.session.held...)
	b.session.held = nil
	b.mu.Unlock()
	b.send(texts)
	return "", true
}

// gate asks the stop gate about the turn that just ended. The caller holds
// b.mu, which gate lets go of while the gate runs and holds again after.
// cancelled says the gate was interrupted.
func (b *Bridge) gate(id string) (decision StopDecision, cancelled bool) {
	b.stops++
	stop := Stop{SessionID: id, CWD: b.session.cwd, Seq: b.stops, ContinuationActive: b.continuing, LastAssistantMessage: b.session.lastReply()}
	ctx, cancel := context.WithCancel(b.ctx)
	b.gateCancel = cancel
	b.mu.Unlock()
	decision = b.opts.StopGate(ctx, stop)
	b.mu.Lock()
	b.gateCancel = nil
	cancelled = ctx.Err() != nil
	cancel()
	return decision, cancelled
}

// turnDone reports what ends with a turn. The caller holds b.mu.
func (b *Bridge) turnDone() {
	if !b.compacting {
		return
	}
	b.compacting = false
	finished := nativeEvent{"type": "compaction_finished"}
	if b.session.context.tokens != nil {
		finished["tokensAfter"] = *b.session.context.tokens
	}
	b.publish([]nativeEvent{finished})
}

// turnEnd maps how a turn ended onto the native protocol's reason, and says
// what went wrong when something did.
func turnEnd(stopReason string, err error, label string) (reason, failure string) {
	switch {
	case errors.Is(err, errClosed):
		return "error", label + " exited."
	case errors.Is(err, context.Canceled):
		return "interrupted", ""
	case err != nil:
		return "error", err.Error()
	}
	switch stopReason {
	case "", "end_turn":
		return "stop", ""
	case "cancelled":
		return "interrupted", ""
	case "max_tokens":
		return stopReason, label + " stopped: the reply reached its token limit."
	case "max_turn_requests":
		return stopReason, label + " stopped: the turn reached its limit of model requests."
	case "refusal":
		return stopReason, label + " refused to go on."
	}
	return stopReason, label + " stopped: " + stopReason + "."
}

// Interrupt cancels the turn in progress: session/cancel, and every request
// still open answered cancelled, as ACP requires.
func (b *Bridge) Interrupt() error {
	b.mu.Lock()
	if b.session.id == "" || !b.session.busy() {
		b.mu.Unlock()
		return nil
	}
	if b.gateCancel != nil {
		// No prompt runs while the stop gate does: stopping the gate ends
		// the turn.
		b.gateCancel()
		b.mu.Unlock()
		return nil
	}
	id := b.session.id
	b.publish(b.session.expireRequests())
	expired := b.session.expired
	b.session.expired = nil
	b.reportActivity()
	b.mu.Unlock()
	for _, pending := range expired {
		_ = b.conn.respond(pending.rpcID, pending.cancelAnswer())
	}
	return b.conn.notify("session/cancel", map[string]any{"sessionId": id})
}

// Shutdown ends the session cleanly: the turn cancelled, the session closed
// when the agent can close one, and the agent's stdin closed, which tells it
// to save and exit. The caller then waits for the process.
func (b *Bridge) Shutdown(ctx context.Context) {
	_ = b.Interrupt()
	b.mu.Lock()
	id, canClose := b.session.id, b.capabilities.SessionCapabilities.Close != nil
	b.mu.Unlock()
	if id != "" && canClose {
		closeCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		_ = b.conn.call(closeCtx, "session/close", map[string]any{"sessionId": id}, nil)
		stop()
	}
	if b.opts.AgentInput != nil {
		_ = b.opts.AgentInput.Close()
	}
}

// Close ends every open event stream and the bridge's own goroutines. It
// does not stop the agent: Shutdown does.
func (b *Bridge) Close() {
	b.closeOnce.Do(func() {
		close(b.closed)
		b.cancel()
		b.activityWG.Wait()
	})
}

// Handler serves Legato the native agent protocol under /v1.
func (b *Bridge) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/sessions/{id}", b.handleSnapshot)
	mux.HandleFunc("GET /v1/sessions/{id}/events", b.handleEvents)
	mux.HandleFunc("POST /v1/sessions/{id}/messages", b.handleMessage)
	mux.HandleFunc("POST /v1/sessions/{id}/interrupt", b.handleInterrupt)
	mux.HandleFunc("POST /v1/sessions/{id}/compact", b.handleCompact)
	mux.HandleFunc("POST /v1/sessions/{id}/permissions/{requestId}", b.handlePermission)
	mux.HandleFunc("POST /v1/sessions/{id}/questions/{requestId}", b.handleQuestion)
	b.registerDescriptionRoutes(mux)
	if b.opts.Token == "" {
		return mux
	}
	prefix := "/" + b.opts.Token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != prefix && !strings.HasPrefix(r.URL.Path, prefix+"/") {
			http.NotFound(w, r)
			return
		}
		http.StripPrefix(prefix, mux).ServeHTTP(w, r)
	})
}

func (b *Bridge) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	snap := b.session.snapshot(b.opts.TaskID, b.profile.ModelProvider)
	b.mu.Unlock()
	jsonreply.Write(w, http.StatusOK, snap)
}

// handleMessage delivers a message from Legato. An explicit append holds
// context for the next message to carry, without starting a turn.
func (b *Bridge) handleMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if body.Content == "" {
		http.Error(w, "content required", http.StatusBadRequest)
		return
	}
	if r.URL.Query().Get("append") == "true" {
		b.mu.Lock()
		b.session.appended = append(b.session.appended, body.Content)
		b.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		return
	}
	select {
	case <-b.ended:
		http.Error(w, b.label()+" has exited", http.StatusConflict)
		return
	default:
	}
	b.deliver(body.Content, false)
	w.WriteHeader(http.StatusAccepted)
}

// Send delivers a message typed where the bridge runs (its terminal), as
// one sent from Legato is.
func (b *Bridge) Send(text string) {
	if strings.TrimSpace(text) != "" {
		b.deliver(text, false)
	}
}

func (b *Bridge) handleInterrupt(w http.ResponseWriter, r *http.Request) {
	if err := b.Interrupt(); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCompact asks the agent to compact its conversation with its own
// command, between turns only, as a Chimera session does.
func (b *Bridge) handleCompact(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Instructions string `json:"instructions"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	command := b.profile.CompactCommand
	if command == "" {
		jsonreply.Write(w, http.StatusNotImplemented, map[string]any{"error": b.label() + " cannot be compacted from Legato"})
		return
	}
	b.mu.Lock()
	id, busy := b.session.id, b.session.busy()
	b.mu.Unlock()
	if id == "" {
		jsonreply.Write(w, http.StatusBadRequest, map[string]any{"error": "the session has no conversation to compact yet"})
		return
	}
	if busy {
		jsonreply.Write(w, http.StatusConflict, map[string]any{"error": "run already in progress"})
		return
	}
	if focus := strings.TrimSpace(body.Instructions); focus != "" {
		command += " " + focus
	}
	b.mu.Lock()
	b.compacting = true
	b.publish([]nativeEvent{{"type": "compaction_started", "reason": "manual"}})
	b.mu.Unlock()
	b.prompt([]string{command})
	w.WriteHeader(http.StatusAccepted)
}

func randomHex(bytes int) string {
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		return "0"
	}
	return hex.EncodeToString(buf)
}
