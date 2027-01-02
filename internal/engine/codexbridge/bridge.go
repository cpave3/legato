// Package codexbridge adapts one Codex session to the native agent protocol
// Legato already speaks to Chimera.
//
// Codex serves its own protocol: `codex app-server` holds the conversation,
// and the Codex terminal UI is one client of it (`codex --remote`). The
// bridge is another client of the same server. It follows the thread the
// terminal UI is on, turns what that thread does into the native events
// Legato's panel reads, and turns Legato's messages, interrupts and decisions
// into requests on that thread. The terminal UI and the panel therefore show
// one conversation, and either can drive it.
package codexbridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	// TaskID is the Legato task the Codex session runs for. It names the
	// session Legato sees, so a binding survives the person starting a new
	// Codex thread in the terminal.
	TaskID string
	// Token, when set, is a secret first path segment every request must carry.
	Token string
	// AppServerURL is the Codex app server's WebSocket address, and
	// AppServerToken the bearer token it expects.
	AppServerURL   string
	AppServerToken string
	// CWD is the directory the session was launched in. It is the session's
	// working directory until the terminal has opened a thread, which then
	// says where it works.
	CWD string
	// ResumeThreadID selects the saved conversation. Nil lets the terminal
	// open a new one.
	ResumeThreadID *string
	// ResumeTimeout bounds the initial join. Zero means ten seconds.
	ResumeTimeout time.Duration
	// OnIdentity records the selected top-level provider conversation in event
	// order, off the RPC reader. A failure is returned by Run as IdentityError.
	OnIdentity func(sessionID, cwd string) error
	// OnTurnEnded is told the status of a turn of the session's thread that
	// did not complete ("interrupted", "failed"). It runs off the RPC
	// reader, TurnEndedDelay after the turn ended, and not at all when
	// another turn has started by then: that turn's own hooks report it.
	OnTurnEnded func(status string)
	// OnUserMessage is told the text of each user message that reaches the
	// session's thread while the bridge follows it, whoever sent it, off
	// the RPC reader. The history the bridge loads when it joins a thread
	// is not reported.
	OnUserMessage func(text string)
	// OnTools is told when the agent last called a tool, and since when a
	// call runs, at most every 30 seconds. It must not block; nil for nobody.
	OnTools func(toolclock.Report)
	// TurnEndedDelay is that wait; zero means DefaultTurnEndedDelay.
	TurnEndedDelay time.Duration
	// RejoinEvery is how often joining a thread is retried while its first
	// turn is starting. Zero means a sensible default.
	RejoinEvery time.Duration
	// Now overrides the clock in tests.
	Now func() time.Time
}

// DefaultTurnEndedDelay is how long the bridge waits after a turn ended
// without completing before it says so, to see whether another has begun.
const DefaultTurnEndedDelay = 1500 * time.Millisecond

// Bridge holds one Codex session's conversation state and serves it.
type Bridge struct {
	taskID          string
	token           string
	appURL          string
	appToken        string
	rejoinEvery     time.Duration
	now             func() time.Time
	onIdentity      func(string, string) error
	onTurnEnded     func(string)
	onUserMessage   func(string)
	turnEndedDelay  time.Duration
	tools           *toolclock.Clock
	identityID      string
	identityCWD     string
	identityErr     chan error
	identityWake    chan struct{}
	identityDone    chan struct{}
	identityQueue   []providerIdentity
	identityFailure error

	client *rpcClient
	// ended is closed when the app server connection is over; endErr says why.
	ended  chan struct{}
	endErr error

	closeOnce      sync.Once
	closed         chan struct{}
	resumeThreadID string
	resumeTimeout  time.Duration
	// On resume, the first delivery waits for the explicit join. Each
	// subsequent request waits for its predecessor to finish sending.
	resumeDelivery chan struct{}
	attachOnce     sync.Once
	attached       chan struct{}

	mu      sync.Mutex
	session *session
	// stream numbers, keeps and fans out the native events. Its IDs start
	// with a prefix of this bridge's own, so a cursor from an earlier bridge
	// for the same task is never mistaken for one of ours.
	stream *replaystream.Stream
	// joining is the thread a join is in flight for, so only one runs.
	// joinWanted is the attempts a join asked for while it ran wants: the
	// one in flight makes them when its own run out.
	joining    string
	joinWanted int
	models     []modelInfo
}

// errNoThread is a request made before the Codex terminal UI opened a thread.
var errNoThread = errors.New("the Codex session has not opened a thread yet")

// IdentityError means the host could not durably record a provider identity.
// Unlike a provider disconnect, it must be reported as a bridge failure.
type IdentityError struct{ Err error }

func (e *IdentityError) Error() string { return e.Err.Error() }
func (e *IdentityError) Unwrap() error { return e.Err }

type providerIdentity struct{ id, cwd string }

const (
	defaultRejoinEvery = 150 * time.Millisecond
	// rejoinAttempts bounds the retries of one join: about three seconds.
	rejoinAttempts = 20
	callTimeout    = 30 * time.Second
)

// New creates a Bridge with an empty session. Connect attaches it to the app
// server.
func New(opts Options) *Bridge {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	rejoinEvery := opts.RejoinEvery
	if rejoinEvery <= 0 {
		rejoinEvery = defaultRejoinEvery
	}
	session := newSession()
	session.cwd = opts.CWD
	b := &Bridge{
		taskID:        opts.TaskID,
		token:         opts.Token,
		appURL:        opts.AppServerURL,
		appToken:      opts.AppServerToken,
		rejoinEvery:   rejoinEvery,
		now:           now,
		onIdentity:    opts.OnIdentity,
		onTurnEnded:   opts.OnTurnEnded,
		tools:         toolclock.New(toolclock.Every, opts.OnTools),
		onUserMessage: opts.OnUserMessage,
		turnEndedDelay: func() time.Duration {
			if opts.TurnEndedDelay > 0 {
				return opts.TurnEndedDelay
			}
			return DefaultTurnEndedDelay
		}(),
		identityErr:  make(chan error, 1),
		identityWake: make(chan struct{}, 1),
		identityDone: make(chan struct{}),
		ended:        make(chan struct{}),
		closed:       make(chan struct{}),
		attached:     make(chan struct{}),
		session:      session,
		stream:       replaystream.New(randomHex(4), replayLimit, subscriberBuffer),
	}
	if opts.ResumeThreadID != nil {
		b.resumeThreadID = *opts.ResumeThreadID
		b.resumeTimeout = opts.ResumeTimeout
		if b.resumeTimeout <= 0 {
			b.resumeTimeout = 10 * time.Second
		}
		b.resumeDelivery = make(chan struct{}, 1)
	}
	return b
}

// Connect joins the app server as a client and introduces the bridge.
func (b *Bridge) Connect(ctx context.Context) error {
	client, err := dialAppServer(ctx, b.appURL, b.appToken)
	if err != nil {
		return err
	}
	b.client = client
	go b.captureIdentities()
	go b.pump()

	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	initialize := map[string]any{
		"clientInfo": map[string]any{"name": "legato", "title": "Legato", "version": protocolVersion},
		// The thread and approval methods the bridge uses are experimental.
		"capabilities": map[string]any{"experimentalApi": true},
	}
	if err := client.call(callCtx, "initialize", initialize, nil); err != nil {
		client.close()
		return err
	}
	if err := client.notify(callCtx, "initialized"); err != nil {
		client.close()
		return err
	}
	if b.resumeDelivery != nil {
		go b.resume(b.resumeThreadID)
	}
	go func() {
		listCtx, stop := context.WithTimeout(context.Background(), callTimeout)
		defer stop()
		b.loadModels(listCtx)
	}()
	return nil
}

// Run serves until ctx ends or the app server connection does.
func (b *Bridge) Run(ctx context.Context) (runErr error) {
	defer func() {
		b.Close()
		<-b.ended
		<-b.identityDone
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.identityFailure != nil {
			runErr = b.identityFailure
		}
	}()
	select {
	case <-ctx.Done():
		return nil
	case <-b.ended:
		return b.endErr
	case err := <-b.identityErr:
		return err
	case <-b.closed:
		return nil
	}
}

// Identity writes run in notification order without holding up RPC replies.
// On disconnect, drain the identities already observed before reporting exit.
func (b *Bridge) captureIdentities() {
	defer close(b.identityDone)
	for {
		stopping := false
		select {
		case <-b.identityWake:
		case <-b.ended:
			stopping = true
		case <-b.closed:
			<-b.ended
			stopping = true
		}
		for {
			b.mu.Lock()
			if len(b.identityQueue) == 0 {
				b.mu.Unlock()
				break
			}
			identity := b.identityQueue[0]
			b.identityQueue[0] = providerIdentity{}
			b.identityQueue = b.identityQueue[1:]
			b.mu.Unlock()
			if identity.id == b.identityID && identity.cwd == b.identityCWD {
				continue
			}
			if err := b.onIdentity(identity.id, identity.cwd); err != nil {
				failure := &IdentityError{Err: fmt.Errorf("saving Codex thread %s for resume: %w", identity.id, err)}
				b.mu.Lock()
				b.identityFailure = failure
				b.mu.Unlock()
				b.identityErr <- failure
				return
			}
			b.identityID, b.identityCWD = identity.id, identity.cwd
		}
		if stopping {
			return
		}
	}
}

// Attached is closed once the Codex terminal UI has opened a thread: from
// then on there is a conversation for Legato to show and drive.
func (b *Bridge) Attached() <-chan struct{} {
	return b.attached
}

// Close ends every open event stream and leaves the app server.
func (b *Bridge) Close() {
	b.closeOnce.Do(func() {
		close(b.closed)
		if b.client != nil {
			b.client.close()
		}
	})
}

func (b *Bridge) joined() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.session.joined
}

// pump reads the app server until the connection ends. Nothing it does may
// wait on a call's answer: this goroutine is what delivers them.
func (b *Bridge) pump() {
	for {
		incoming, err := b.client.read(context.Background())
		if err != nil {
			b.endErr = err
			close(b.ended)
			return
		}
		b.handle(incoming)
	}
}

func (b *Bridge) handle(incoming frame) {
	if len(incoming.ID) > 0 {
		// The app server asking its clients to decide something.
		b.raise(incoming)
		return
	}
	switch incoming.Method {
	case "thread/started":
		var params struct {
			Thread threadInfo `json:"thread"`
		}
		if json.Unmarshal(incoming.Params, &params) != nil || !params.Thread.isOwnConversation() {
			return
		}
		b.mu.Lock()
		// On reload only the resume reply can select the initial thread.
		// A duplicate announcement must not load or save it a second time.
		if b.resumeDelivery != nil && (b.session.threadID == "" || params.Thread.ID == b.resumeThreadID) {
			b.mu.Unlock()
			return
		}
		b.follow(params.Thread)
		b.mu.Unlock()
		b.attachOnce.Do(func() { close(b.attached) })
		go func() {
			// A thread resumed from history can be joined at once; a new one
			// cannot until its first turn starts, and says so.
			b.join(params.Thread.ID, 1)
			b.deliverHeld()
		}()
	case "thread/status/changed":
		var params struct {
			ThreadID string `json:"threadId"`
			Status   struct {
				Type string `json:"type"`
			} `json:"status"`
		}
		if json.Unmarshal(incoming.Params, &params) != nil {
			return
		}
		b.mu.Lock()
		if params.ThreadID != b.session.threadID {
			b.mu.Unlock()
			return
		}
		joined := b.session.joined
		switch {
		case params.Status.Type == "active":
			b.publish(b.session.startTurn(""))
		case params.Status.Type == "idle" && !joined && b.session.busy:
			// Unjoined, the bridge is never told the turn completed.
			b.publish(b.session.finishTurn("completed", ""))
		}
		b.mu.Unlock()
		if params.Status.Type == "active" && !joined {
			go b.join(params.ThreadID, rejoinAttempts)
		}
	case "turn/started":
		var params struct {
			ThreadID string   `json:"threadId"`
			Turn     turnInfo `json:"turn"`
		}
		if json.Unmarshal(incoming.Params, &params) != nil {
			return
		}
		b.onThread(params.ThreadID, func(s *session) []nativeEvent { return s.startTurn(params.Turn.ID) })
	case "turn/completed":
		var params struct {
			ThreadID string   `json:"threadId"`
			Turn     turnInfo `json:"turn"`
		}
		if json.Unmarshal(incoming.Params, &params) != nil {
			return
		}
		failure := ""
		if params.Turn.Error != nil {
			failure = params.Turn.Error.Message
		}
		ours := false
		b.onThread(params.ThreadID, func(s *session) []nativeEvent {
			ours = true
			return s.finishTurn(params.Turn.Status, failure)
		})
		if ours && b.onTurnEnded != nil && runFinishReason(params.Turn.Status) != "stop" {
			go b.reportTurnEnded(params.Turn.Status)
		}
	case "item/started", "item/completed":
		var params struct {
			ThreadID string     `json:"threadId"`
			Item     threadItem `json:"item"`
		}
		if json.Unmarshal(incoming.Params, &params) != nil {
			return
		}
		settled := incoming.Method == "item/completed"
		b.onThread(params.ThreadID, func(s *session) []nativeEvent {
			out := s.applyItem(params.Item, settled, b.now())
			if b.onUserMessage != nil {
				for _, event := range out {
					if text, ok := event["content"].(string); ok && event["type"] == "user_message" {
						go b.onUserMessage(text)
					}
				}
			}
			return out
		})
	case "item/agentMessage/delta", "item/plan/delta":
		var params struct {
			ThreadID string `json:"threadId"`
			ItemID   string `json:"itemId"`
			Delta    string `json:"delta"`
		}
		if json.Unmarshal(incoming.Params, &params) != nil {
			return
		}
		b.onThread(params.ThreadID, func(s *session) []nativeEvent { return s.applyDelta(params.ItemID, params.Delta) })
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta", "item/reasoning/summaryPartAdded":
		// A summary of the model's reasoning, or the reasoning itself from a
		// model that lets it be read. A summary comes in parts; each part
		// after the first begins a paragraph.
		var params struct {
			ThreadID     string `json:"threadId"`
			ItemID       string `json:"itemId"`
			Delta        string `json:"delta"`
			SummaryIndex int    `json:"summaryIndex"`
		}
		if json.Unmarshal(incoming.Params, &params) != nil {
			return
		}
		if incoming.Method == "item/reasoning/summaryPartAdded" {
			if params.SummaryIndex == 0 {
				return
			}
			params.Delta = "\n\n"
		}
		b.onThread(params.ThreadID, func(s *session) []nativeEvent { return s.applyReasoningDelta(params.ItemID, params.Delta) })
	case "thread/tokenUsage/updated":
		var params struct {
			ThreadID   string `json:"threadId"`
			TokenUsage struct {
				Last struct {
					TotalTokens int `json:"totalTokens"`
				} `json:"last"`
				ModelContextWindow *int `json:"modelContextWindow"`
			} `json:"tokenUsage"`
		}
		if json.Unmarshal(incoming.Params, &params) != nil || params.TokenUsage.ModelContextWindow == nil {
			return
		}
		b.onThread(params.ThreadID, func(s *session) []nativeEvent {
			return s.applyUsage(params.TokenUsage.Last.TotalTokens, *params.TokenUsage.ModelContextWindow)
		})
	case "thread/settings/updated":
		var params struct {
			ThreadID string `json:"threadId"`
			Settings struct {
				Model  string  `json:"model"`
				Effort *string `json:"effort"`
				CWD    string  `json:"cwd"`
			} `json:"threadSettings"`
		}
		if json.Unmarshal(incoming.Params, &params) != nil {
			return
		}
		effort := ""
		if params.Settings.Effort != nil {
			effort = *params.Settings.Effort
		}
		b.onThread(params.ThreadID, func(*session) []nativeEvent {
			return b.applySettings(params.Settings.Model, effort, params.Settings.CWD)
		})
	case "serverRequest/resolved":
		var params struct {
			ThreadID  string          `json:"threadId"`
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(incoming.Params, &params) != nil {
			return
		}
		// Still open here means another client, the terminal, answered it.
		b.onThread(params.ThreadID, func(s *session) []nativeEvent { return s.expireRequestAnswered(params.RequestID) })
	}
}

// onThread applies something that happened on the followed thread and
// publishes what it changed. Other threads on the server are not this
// session's conversation.
func (b *Bridge) onThread(threadID string, apply func(*session) []nativeEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if threadID == "" || threadID != b.session.threadID {
		return
	}
	b.publish(toolclock.Follow(b.tools, apply(b.session), b.now()))
}

// follow selects the conversation and records its identity under b.mu.
func (b *Bridge) follow(thread threadInfo) {
	b.publish(b.session.follow(thread))
	if b.onIdentity != nil {
		b.identityQueue = append(b.identityQueue, providerIdentity{thread.ID, b.session.cwd})
		select {
		case b.identityWake <- struct{}{}:
		default:
		}
	}
}

// A remote terminal can resume without ever announcing thread/started.
// Join the saved thread independently, keeping the endpoint bound even on
// failure so pending sends get a definite refusal.
func (b *Bridge) resume(id string) {
	defer func() { b.resumeDelivery <- struct{}{} }()
	if id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), b.resumeTimeout)
	defer cancel()
	thread, err := b.resumeThread(ctx, id)
	if err != nil || thread.ID != id || !thread.isOwnConversation() {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.follow(thread)
	b.publish(b.session.load(thread, b.now()))
	b.attachOnce.Do(func() { close(b.attached) })
}

func (b *Bridge) resumeThread(ctx context.Context, threadID string) (threadInfo, error) {
	var joined struct {
		Thread          threadInfo `json:"thread"`
		Model           string     `json:"model"`
		ReasoningEffort *string    `json:"reasoningEffort"`
	}
	err := b.client.call(ctx, "thread/resume", map[string]any{"threadId": threadID}, &joined)
	if err != nil {
		return threadInfo{}, err
	}
	if joined.Model != "" {
		joined.Thread.Model = &joined.Model
	}
	if joined.ReasoningEffort != nil {
		joined.Thread.ReasoningEffort = joined.ReasoningEffort
	}

	return joined.Thread, nil
}

// join subscribes the bridge to a thread's events and loads its history. A
// thread has none until its first turn starts, so a join made as that turn
// starts is retried for a moment.
func (b *Bridge) join(threadID string, attempts int) {
	b.mu.Lock()
	if b.session.threadID != threadID || b.session.joined {
		b.mu.Unlock()
		return
	}
	if b.joining == threadID {
		b.joinWanted = max(b.joinWanted, attempts)
		b.mu.Unlock()
		return
	}
	b.joining, b.joinWanted = threadID, 0
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		if b.joining == threadID {
			b.joining, b.joinWanted = "", 0
		}
		b.mu.Unlock()
	}()

	for attempt := 0; ; attempt++ {
		if attempt >= attempts {
			// A join asked for meanwhile (a turn started, say) takes over.
			b.mu.Lock()
			more := b.joinWanted
			b.joinWanted = 0
			b.mu.Unlock()
			if more == 0 {
				return
			}
			attempts = attempt + more
		}
		if attempt > 0 {
			select {
			case <-b.closed:
				return
			case <-time.After(b.rejoinEvery):
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		thread, err := b.resumeThread(ctx, threadID)
		cancel()
		if err != nil {
			continue
		}
		b.mu.Lock()
		if b.session.threadID == threadID && !b.session.joined {
			b.publish(b.session.load(thread, b.now()))
		}
		b.mu.Unlock()
		return
	}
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
	if b.token == "" {
		return mux
	}
	prefix := "/" + b.token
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
	snap := b.session.snapshot(b.taskID, b.models)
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

// reportTurnEnded tells OnTurnEnded that a turn did not complete, once
// TurnEndedDelay has passed with no other turn begun.
func (b *Bridge) reportTurnEnded(status string) {
	select {
	case <-time.After(b.turnEndedDelay):
	case <-b.closed:
		return
	}
	b.mu.Lock()
	busy := b.session.busy
	b.mu.Unlock()
	if !busy {
		b.onTurnEnded(status)
	}
}
