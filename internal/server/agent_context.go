package server

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/store"
)

// How many times in a row a native endpoint may refuse its event stream
// before the watcher stops asking. The next agent list starts it again if
// the agent is still running.
const contextWatchAttempts = 3

// agentContextReading is how full a native agent's context window is.
type agentContextReading struct {
	Used   int
	Window int
}

// contextWatcher follows how full the context window of each running native
// agent is, and tells every web client when it changes (agent_context). It
// holds one event stream per agent, read from the agent's native endpoint,
// and takes a first reading from the endpoint's /context.
type contextWatcher struct {
	broadcast func(WSMessage)

	// What the watcher asks of the world; replaced in tests.
	sessions        func(ctx context.Context, taskID string) (*store.AgentSession, error)
	read            func(ctx context.Context, endpoint, sessionID string) (*chimera.SessionContext, error)
	subscribeEvents chimeraSubscribeFunc
	retryDelay      time.Duration
	// reconcileInterval bounds how often Reconcile may re-read an
	// existing watch, so refreshing the agents list is not hot polling.
	reconcileInterval time.Duration
	// external: the agents' events arrive through Observe, from a watcher
	// that already holds each agent's stream, so none is opened here.
	external bool

	mu       sync.Mutex
	watches  map[string]*contextWatch
	readings map[string]agentContextReading
}

type contextWatch struct {
	endpoint  string
	sessionID string
	cancel    context.CancelFunc
	// refreshing says a fresh /context read for this watch is in flight,
	// so a second trigger waits for it instead of asking again.
	refreshing bool
	// seq moves on every reading recorded for this watch. A refresh that
	// started before a newer event reading landed sees seq change and
	// drops its (older) answer, so a slow read never overwrites newer data.
	seq int
	// lastRefresh is when a refresh last started for this watch.
	lastRefresh time.Time
}

func newContextWatcher(broadcast func(WSMessage)) *contextWatcher {
	return &contextWatcher{
		broadcast: broadcast,
		read: func(ctx context.Context, endpoint, sessionID string) (*chimera.SessionContext, error) {
			return chimera.NewClient(endpoint).GetSessionContext(ctx, sessionID)
		},
		subscribeEvents: func(ctx context.Context, endpoint, sessionID, since string, onEvent func(chimera.EventEnvelope)) error {
			return chimera.NewClient(endpoint).Subscribe(ctx, sessionID, since, onEvent)
		},
		retryDelay:        time.Second,
		reconcileInterval: 30 * time.Second,
		watches:           make(map[string]*contextWatch),
		readings:          make(map[string]agentContextReading),
	}
}

// Reconcile watches exactly the given agents: the running agents that have a
// native endpoint. A watch whose agent is gone, or whose endpoint changed, is
// stopped.
func (w *contextWatcher) Reconcile(taskIDs []string) {
	if w == nil || w.sessions == nil {
		return
	}
	wanted := make(map[string]bool, len(taskIDs))
	for _, taskID := range taskIDs {
		wanted[taskID] = true
	}

	w.mu.Lock()
	for taskID, watch := range w.watches {
		if !wanted[taskID] {
			watch.cancel()
			delete(w.watches, taskID)
			delete(w.readings, taskID)
		}
	}
	w.mu.Unlock()

	for taskID := range wanted {
		session, err := w.sessions(context.Background(), taskID)
		if err != nil || session.ChimeraEndpoint == nil || session.ChimeraSessionID == nil {
			continue
		}
		w.ensure(taskID, *session.ChimeraEndpoint, *session.ChimeraSessionID)
	}
}

func (w *contextWatcher) ensure(taskID, endpoint, sessionID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if watch, ok := w.watches[taskID]; ok {
		if watch.endpoint == endpoint && watch.sessionID == sessionID {
			// Still watching the same session: re-read at most once per
			// reconcileInterval, so a list refresh recovers a reading a
			// failed refresh left stale without hot polling.
			if time.Since(watch.lastRefresh) > w.reconcileInterval {
				go w.refresh(taskID, watch)
			}
			return
		}
		watch.cancel()
		delete(w.readings, taskID)
	}
	ctx, cancel := context.WithCancel(context.Background())
	watch := &contextWatch{endpoint: endpoint, sessionID: sessionID, cancel: cancel}
	w.watches[taskID] = watch
	go w.follow(ctx, taskID, watch)
}

// UseExternalEvents stops the watcher opening event streams of its own: the
// events are passed to Observe instead.
func (w *contextWatcher) UseExternalEvents() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.external = true
}

// Observe takes one event of a watched agent's stream.
func (w *contextWatcher) Observe(taskID string, event chimera.EventEnvelope) {
	w.mu.Lock()
	watch := w.watches[taskID]
	w.mu.Unlock()
	if watch != nil {
		w.handleEvent(taskID, watch, event)
	}
}

// handleEvent folds one event into a watch's reading: a usage_updated (or
// a compaction_finished that says its size) records at once; a turn that
// ended, or a compaction that said nothing about its size, may have moved
// the fill without an update event, so the session is re-read instead.
func (w *contextWatcher) handleEvent(taskID string, watch *contextWatch, event chimera.EventEnvelope) {
	if reading, ok := w.readingFrom(taskID, event); ok {
		w.record(taskID, watch, reading, -1)
		return
	}
	if event.Type == "run_finished" || event.Type == "compaction_finished" {
		go w.refresh(taskID, watch)
	}
}

func (w *contextWatcher) follow(ctx context.Context, taskID string, watch *contextWatch) {
	if reading, err := w.read(ctx, watch.endpoint, watch.sessionID); err == nil && reading.LastPromptTokens != nil && reading.ContextWindow > 0 {
		w.record(taskID, watch, agentContextReading{Used: *reading.LastPromptTokens, Window: reading.ContextWindow}, -1)
	}
	w.mu.Lock()
	external := w.external
	w.mu.Unlock()
	if external {
		return
	}

	failures := 0
	for ctx.Err() == nil {
		received := false
		err := w.subscribeEvents(ctx, watch.endpoint, watch.sessionID, "", func(event chimera.EventEnvelope) {
			received = true
			// Without an external watcher this is the server's only stream
			// that follows the agent whether or not a page is open on it.
			logDeliveryFailure(taskID, event)
			w.handleEvent(taskID, watch, event)
		})
		if ctx.Err() != nil {
			return
		}
		// The stream dropped: what changed while it was down arrived
		// nowhere, so re-read the session before subscribing again.
		go w.refresh(taskID, watch)
		if received {
			failures = 0
		} else if failures++; failures >= contextWatchAttempts {
			// codeeval-ignore lost-errors/log-and-continue: after contextWatchAttempts failures the watch is dropped (forget), and the next reconcile of native agents follows it again
			if err != nil {
				log.Printf("agent context for %s: %v", taskID, err)
			}
			w.forget(taskID, watch)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.retryDelay):
		}
	}
}

// contextFromEvent reads a usage_updated event, which every native endpoint
// sends when the context fill changes.
func contextFromEvent(event chimera.EventEnvelope) (agentContextReading, bool) {
	if event.Type != "usage_updated" {
		return agentContextReading{}, false
	}
	var data struct {
		Used   *int `json:"usedContextTokens"`
		Window int  `json:"contextWindow"`
	}
	if err := json.Unmarshal(event.Data, &data); err != nil || data.Used == nil || data.Window <= 0 {
		return agentContextReading{}, false
	}
	return agentContextReading{Used: *data.Used, Window: data.Window}, true
}

// readingFrom reads an agent's event for its context fill: a usage_updated,
// or a compaction_finished that says how full the context is after it, in
// the window of the agent's last reading. Chimera reports a compaction's
// size that way without a usage_updated.
func (w *contextWatcher) readingFrom(taskID string, event chimera.EventEnvelope) (agentContextReading, bool) {
	if event.Type != "compaction_finished" {
		return contextFromEvent(event)
	}
	var data struct {
		After *int `json:"tokensAfter"`
	}
	if err := json.Unmarshal(event.Data, &data); err != nil || data.After == nil {
		return agentContextReading{}, false
	}
	w.mu.Lock()
	last, known := w.readings[taskID]
	w.mu.Unlock()
	if !known || last.Window <= 0 {
		return agentContextReading{}, false
	}
	return agentContextReading{Used: *data.After, Window: last.Window}, true
}

// record keeps a reading of the watch that is still current, and tells the
// clients when it differs from the last. A seq >= 0 names the watch's
// generation when the reading was taken: a newer event reading that
// landed since (bumping seq) makes it stale, and it is dropped here,
// under the lock, rather than overwriting it. -1 takes unconditionally.
func (w *contextWatcher) record(taskID string, watch *contextWatch, reading agentContextReading, seq int) {
	w.mu.Lock()
	if w.watches[taskID] != watch || (seq >= 0 && watch.seq != seq) || w.readings[taskID] == reading {
		w.mu.Unlock()
		return
	}
	w.readings[taskID] = reading
	watch.seq++
	w.mu.Unlock()
	w.broadcast(WSMessage{Type: MsgAgentContext, AgentID: taskID, ContextUsed: reading.Used, ContextWindow: reading.Window})
}

// refresh re-reads a watch's session, recovering a reading the event
// stream missed: at a turn's end, after a compaction that said nothing
// about its size, or when the stream reconnects. At most one read is in
// flight per watch, and a read whose answer lands after a newer event
// reading (or a replacement session) is dropped rather than overwriting it.
// A read that reports no last prompt token clears a stale reading instead
// of keeping it; a failed read keeps the last reading.
func (w *contextWatcher) refresh(taskID string, watch *contextWatch) {
	w.mu.Lock()
	if w.watches[taskID] != watch || watch.refreshing {
		w.mu.Unlock()
		return
	}
	watch.refreshing = true
	watch.lastRefresh = time.Now()
	seq := watch.seq
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		watch.refreshing = false
		w.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	reading, err := w.read(ctx, watch.endpoint, watch.sessionID)
	if err != nil || reading.ContextWindow <= 0 {
		return
	}
	if reading.LastPromptTokens == nil {
		w.clearReading(taskID, watch, reading.ContextWindow, seq)
		return
	}
	// record re-checks the generation under the lock, so a newer event
	// reading that landed while the read was in flight wins.
	w.record(taskID, watch, agentContextReading{Used: *reading.LastPromptTokens, Window: reading.ContextWindow}, seq)
}

// clearReading drops a stale reading when the session reports no current
// fill, telling clients the window without a used count so they show no
// fill instead of the pre-compaction one. As with record, a seq >= 0 is
// re-checked under the lock, so a newer event reading that landed since
// the read started is not deleted.
func (w *contextWatcher) clearReading(taskID string, watch *contextWatch, window int, seq int) {
	w.mu.Lock()
	if w.watches[taskID] != watch || (seq >= 0 && watch.seq != seq) {
		w.mu.Unlock()
		return
	}
	if _, known := w.readings[taskID]; !known {
		w.mu.Unlock()
		return
	}
	delete(w.readings, taskID)
	watch.seq++
	w.mu.Unlock()
	w.broadcast(WSMessage{Type: MsgAgentContext, AgentID: taskID, ContextWindow: window})
}

func (w *contextWatcher) forget(taskID string, watch *contextWatch) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.watches[taskID] == watch {
		watch.cancel()
		delete(w.watches, taskID)
	}
}

// Context is the last reading of an agent's context fill.
func (w *contextWatcher) Context(taskID string) (agentContextReading, bool) {
	if w == nil {
		return agentContextReading{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	reading, ok := w.readings[taskID]
	return reading, ok
}

func (w *contextWatcher) watching(taskID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.watches[taskID]
	return ok
}

// Stop ends every watch.
func (w *contextWatcher) Stop() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for taskID, watch := range w.watches {
		watch.cancel()
		delete(w.watches, taskID)
	}
}
