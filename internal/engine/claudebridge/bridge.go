// Package claudebridge adapts one Claude Code session to the native agent
// protocol Legato already speaks to Chimera.
//
// A Claude Code session cannot listen for connections: its Legato mod can only
// dial out and spawn a child. The bridge is that child. The mod posts the
// engine's events to it and reads commands from its stdout; Legato reads a
// session snapshot and an SSE event stream from it and posts messages,
// interrupts and permission decisions, exactly as it does for a Chimera
// endpoint. The bridge keeps the conversation state between the two.
package claudebridge

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/leaf/jsonreply"
	"github.com/cpave3/legato/internal/leaf/replaystream"
	"github.com/cpave3/legato/internal/leaf/toolclock"
)

// Options configures a Bridge.
type Options struct {
	// TaskID is the Legato task the Claude session runs for. It names the
	// session Legato sees, so a binding survives Claude's own session changes
	// (a /clear continues under a new Claude session ID).
	TaskID string
	// Token, when set, is a secret first path segment every request must carry.
	Token string
	// DecisionKey belongs to the host, never to the mod or its relay.
	DecisionKey string
	// OnUnauthorized records a rejected native call, without caller-supplied text.
	OnUnauthorized func(category string)
	// Commands receives newline-delimited JSON commands for the mod.
	Commands io.Writer
	// Models are the model IDs the panel offers beside the session's own.
	Models []string
	// OnDisconnect is called once when the session is gone: a command can no
	// longer be written because the mod stopped reading, or the mod said its
	// session ended.
	OnDisconnect func()
	// OnIdentity records the provider conversation, independently of TaskID.
	// It is called in event order when a nonempty identity or its cwd changes.
	OnIdentity func(sessionID, cwd string) error
	// OnTurnEnded is told when a main turn ends without an answer (an
	// interrupt, an error), with the reason: Claude Code fires no hook for
	// an interrupted turn. It is called TurnEndedDelay after the turn ended,
	// off the request, and not at all when another turn has started by then:
	// that turn's own prompt reaches Legato on another path, and the end of
	// the one before must not undo it.
	OnTurnEnded func(reason string)
	// TypeOperatorMessage types a message the operator wrote into the
	// session's terminal; nil for a bridge that cannot, whose session then
	// waits for someone to type there.
	TypeOperatorMessage func(text string) error
	// OnHeld is told how many messages the session holds after a stop, each
	// time that changes, in order. It must not block for long. When it fails
	// it is told again with the mod's next events.
	OnHeld func(held int) error
	// OnTools is told when the agent last called a tool, and since when a
	// call runs, at most every 30 seconds. It must not block; nil for nobody.
	OnTools func(toolclock.Report)
	// TurnEndedDelay is that wait; zero means DefaultTurnEndedDelay.
	TurnEndedDelay time.Duration
	// ShellPoll is how often a background shell's output file is read;
	// zero means DefaultShellPoll.
	ShellPoll time.Duration
	// ShellRoot maps the sandbox /tmp onto host storage without following escaping links.
	ShellRoot string
	// Now overrides the clock in tests.
	Now func() time.Time
}

// DefaultTurnEndedDelay is how long the bridge waits after a turn ended
// without an answer before it says so, to see whether another has begun.
const DefaultTurnEndedDelay = 1500 * time.Millisecond

// Bridge holds one Claude Code session's conversation state and serves it.
type Bridge struct {
	taskID         string
	token          string
	decisionKey    string
	onUnauthorized func(string)
	models         []string
	now            func() time.Time

	commandMu      sync.Mutex
	commands       io.Writer
	onDisconnect   func()
	disconnectOnce sync.Once

	// eventMu orders whole mod batches and identity saves with Close. Panel
	// reads use only mu, which is never held during an identity callback.
	eventMu        sync.Mutex
	onIdentity     func(string, string) error
	onTurnEnded    func(string)
	turnEndedDelay time.Duration
	tools          *toolclock.Clock
	identityID     string
	identityCWD    string
	// appliedSeq is the number of the newest mod event applied, so a batch
	// sent again is not applied twice. Held under mu.
	appliedSeq int64

	closeOnce sync.Once
	closed    chan struct{}
	shellPoll time.Duration
	shellRoot string

	typeOperatorMessage func(text string) error
	onHeld              func(held int) error
	// heldReported is what OnHeld was last told, -1 before the first time.
	// Held under eventMu.
	heldReported int

	mu      sync.Mutex
	session *session
	// operatorMessages are the operator's latest messages, by the ID the mod
	// was given with each (keepOperatorMessage).
	operatorMessages map[string]operatorMessage
	// stream numbers, keeps and fans out the native events. Its IDs start
	// with a prefix of this bridge's own, so a cursor from an earlier bridge
	// for the same task is never mistaken for one of ours.
	stream *replaystream.Stream
	// waiters are the mod's held permission requests, by request ID.
	waiters       map[string]chan permissionAnswer
	requestInputs map[string][32]byte
	// detached are held requests whose call ended without a decision: Claude
	// Code ends a mod's HTTP call after 30 seconds, and the mod then asks
	// again with the same ID. Each expires unless asked again within grace.
	detached map[string]*time.Timer
	// parked are decisions made while their request was detached, kept for
	// the mod's next call.
	parked map[string]permissionAnswer
	grace  time.Duration
	// holdFor is how long one call is held before it is answered "wait",
	// inside the 30 seconds Claude Code gives a mod's HTTP call.
	holdFor time.Duration
	// described is closed once the mod has said what the session is.
	described     chan struct{}
	describedOnce sync.Once
	// viewerGrace is how long held requests wait after the last viewer
	// left before they go back to the terminal. At a Legato restart its
	// own viewer stops a moment before the bridge does; the hook must hear
	// that the bridge is going, not that nobody watches.
	viewerGrace time.Duration
	// resumedViewerWait is how long a request asked again after a restart
	// waits for a viewer before it goes back to the terminal: Legato's
	// viewers find a new bridge only some seconds after it starts.
	resumedViewerWait time.Duration
}

// permissionHold is how long the bridge holds one call of the mod.
const permissionHold = 25 * time.Second

// permissionGrace is how long a held request waits for the mod to ask again
// after its call ended.
const permissionGrace = 10 * time.Second

// viewerLeftGrace is viewerGrace's default.
const viewerLeftGrace = time.Second

// resumedRequestViewerWait is resumedViewerWait's default: longer than the
// 15 seconds between the ApprovalWatcher's reconciles.
const resumedRequestViewerWait = 30 * time.Second

// New creates a Bridge with an empty session.
func New(opts Options) *Bridge {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	commands := opts.Commands
	if commands == nil {
		commands = io.Discard
	}
	return &Bridge{
		shellRoot:      opts.ShellRoot,
		taskID:         opts.TaskID,
		token:          opts.Token,
		decisionKey:    opts.DecisionKey,
		onUnauthorized: opts.OnUnauthorized,
		models:         opts.Models,
		now:            now,
		commands:       commands,
		onDisconnect:   opts.OnDisconnect,
		onIdentity:     opts.OnIdentity,
		onTurnEnded:    opts.OnTurnEnded,
		tools:          toolclock.New(toolclock.Every, opts.OnTools),

		typeOperatorMessage: opts.TypeOperatorMessage,
		onHeld:              opts.OnHeld,
		heldReported:        -1,
		operatorMessages:    map[string]operatorMessage{},
		turnEndedDelay: func() time.Duration {
			if opts.TurnEndedDelay > 0 {
				return opts.TurnEndedDelay
			}
			return DefaultTurnEndedDelay
		}(),
		closed: make(chan struct{}),
		shellPoll: func() time.Duration {
			if opts.ShellPoll > 0 {
				return opts.ShellPoll
			}
			return DefaultShellPoll
		}(),
		session:       newSession(),
		stream:        replaystream.New(randomHex(4), replayLimit, subscriberBuffer),
		waiters:       map[string]chan permissionAnswer{},
		requestInputs: map[string][32]byte{},
		detached:      map[string]*time.Timer{},
		parked:        map[string]permissionAnswer{},
		grace:         permissionGrace,
		holdFor:       permissionHold,
		described:     make(chan struct{}),

		viewerGrace:       viewerLeftGrace,
		resumedViewerWait: resumedRequestViewerWait,
	}
}

// Close waits for an in-flight identity save and ends every open event stream.
func (b *Bridge) Close() {
	b.eventMu.Lock()
	defer b.eventMu.Unlock()
	b.closeOnce.Do(func() { close(b.closed) })
}

// Handler serves both peers: the mod under /mod and Legato under /v1.
func (b *Bridge) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /mod/events", b.handleModEvents)
	mux.HandleFunc("POST /mod/permissions", b.handleModPermission)
	mux.HandleFunc("GET /v1/sessions/{id}", b.handleSnapshot)
	mux.HandleFunc("GET /v1/sessions/{id}/events", b.handleEvents)
	mux.HandleFunc("POST /v1/sessions/{id}/messages", b.handleMessage)
	mux.HandleFunc("POST /v1/sessions/{id}/interrupt", b.handleInterrupt)
	mux.HandleFunc("POST /v1/sessions/{id}/compact", b.handleCompact)
	mux.HandleFunc("POST /v1/sessions/{id}/permissions/{requestId}", b.handlePermission)
	mux.HandleFunc("POST /v1/sessions/{id}/questions/{requestId}", b.handleQuestion)
	b.registerDescriptionRoutes(mux)
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A viewer changes terminal fallback, so reads need host authority too.
		agentRoute := r.Method == http.MethodPost && (r.URL.Path == "/mod/events" || r.URL.Path == "/mod/permissions")
		if !agentRoute {
			user, password, ok := r.BasicAuth()
			expected, supplied := sha256.Sum256([]byte(b.decisionKey)), sha256.Sum256([]byte(password))
			if b.decisionKey == "" || !ok || user != "legato" || subtle.ConstantTimeCompare(expected[:], supplied[:]) != 1 {
				if b.onUnauthorized != nil {
					b.onUnauthorized(controlCategory(r.URL.Path))
				}
				w.Header().Set("WWW-Authenticate", `Basic realm="Legato native control"`)
				http.Error(w, "native control authentication required", http.StatusUnauthorized)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
	if b.token == "" {
		return protected
	}
	prefix := "/" + b.token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != prefix && !strings.HasPrefix(r.URL.Path, prefix+"/") {
			http.NotFound(w, r)
			return
		}
		http.StripPrefix(prefix, protected).ServeHTTP(w, r)
	})
}

func (b *Bridge) handleModEvents(w http.ResponseWriter, r *http.Request) {
	var batch struct {
		Events []modEvent `json:"events"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&batch); err != nil {
		http.Error(w, "invalid events JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	ended := false
	var identityErr error
	var turnsEnded []string
	b.eventMu.Lock()
	b.mu.Lock()
	select {
	case <-b.closed:
		b.mu.Unlock()
		b.eventMu.Unlock()
		http.Error(w, "the Claude bridge has closed", http.StatusServiceUnavailable)
		return
	default:
	}
	for _, event := range batch.Events {
		if event.Seq > 0 && event.Seq <= b.appliedSeq {
			continue
		}
		if event.Type == "ended" {
			ended = true
			continue
		}
		b.typeMessage(event)
		b.publish(toolclock.Follow(b.tools, b.session.apply(event, b.now()), b.now()))
		if event.Type == "turn_complete" && event.AgentID == "" {
			if reason := runFinishReason(event.Reason); reason != "stop" {
				turnsEnded = append(turnsEnded, reason)
			}
		}
		if (event.Type == "hello" || event.Type == "reset" || event.Type == "identity") && event.SessionID != "" && b.onIdentity != nil {
			cwd := b.session.cwd
			if event.SessionID != b.identityID || cwd != b.identityCWD {
				b.mu.Unlock()
				err := b.onIdentity(event.SessionID, cwd)
				b.mu.Lock()
				if err != nil {
					// Not counted as applied: sent again, it is applied
					// again (which these three bear) and saved again.
					identityErr = fmt.Errorf("saving Claude session %s for resume: %w", event.SessionID, err)
					break
				}
				b.identityID, b.identityCWD = event.SessionID, cwd
			}
		}
		if event.Seq > 0 {
			b.appliedSeq = event.Seq
		}
	}
	b.releaseSettledWaiters()
	b.watchShells()
	b.noteDescribed()
	b.mu.Unlock()
	b.reportHeld()
	b.eventMu.Unlock()
	if b.onTurnEnded != nil {
		for _, reason := range turnsEnded {
			go b.reportTurnEnded(reason)
		}
	}
	if identityErr != nil {
		http.Error(w, identityErr.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
	// The session ended in this Claude process. When it was sent to the
	// background it goes on in another, whose bridge is waiting for this one
	// to let go of the task.
	if ended {
		b.disconnect()
	}
}

// noteDescribed lets the requests waiting for the mod's hello go on once
// the session is described. The caller holds b.mu.
func (b *Bridge) noteDescribed() {
	if b.session.described {
		b.describedOnce.Do(func() { close(b.described) })
	}
}

func (b *Bridge) disconnect() {
	if b.onDisconnect != nil {
		b.disconnectOnce.Do(b.onDisconnect)
	}
}

func (b *Bridge) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	snap := b.session.snapshot(b.taskID)
	snap.LastEventID = b.stream.LastID()
	b.mu.Unlock()
	jsonreply.Write(w, http.StatusOK, snap)
}

func randomHex(bytes int) string {
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		return "0"
	}
	return hex.EncodeToString(buf)
}

// reportTurnEnded tells OnTurnEnded that a turn ended without an answer,
// once TurnEndedDelay has passed with no other turn begun.
func (b *Bridge) reportTurnEnded(reason string) {
	select {
	case <-time.After(b.turnEndedDelay):
	case <-b.closed:
		return
	}
	b.mu.Lock()
	busy := b.session.busy
	b.mu.Unlock()
	if !busy {
		b.onTurnEnded(reason)
	}
}

func controlCategory(path string) string {
	parts := strings.Split(path, "/")
	if len(parts) >= 5 && parts[1] == "v1" && parts[2] == "sessions" {
		switch parts[4] {
		case "permissions", "questions", "messages", "interrupt", "compact", "model", "mode", "paths", "events":
			return parts[4]
		}
	}
	return "native"
}
