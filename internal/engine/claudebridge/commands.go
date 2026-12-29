package claudebridge

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/leaf/jsonreply"
)

// send writes one command for the mod as a JSON line. The mod reads the
// bridge's stdout piece by piece, so a command is always a whole line.
func (b *Bridge) send(command map[string]any) error {
	line, err := json.Marshal(command)
	if err != nil {
		return err
	}
	b.commandMu.Lock()
	defer b.commandMu.Unlock()
	if _, err := b.commands.Write(append(line, '\n')); err != nil {
		b.disconnect()
		return fmt.Errorf("writing command for the Claude Code mod: %w", err)
	}
	return nil
}

// Ready tells the mod where to post its events. It is the first command a
// bridge writes, once it is listening.
func (b *Bridge) Ready(endpointURL string) error {
	return b.send(map[string]any{"type": "ready", "url": endpointURL})
}

func (b *Bridge) sendOrFail(w http.ResponseWriter, command map[string]any, status int) {
	if err := b.send(command); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(status)
}

// handleMessage delivers a message from Legato. To an idle session it is a
// prompt of its own. During a turn it is queued into that turn, which reads
// it at its next step: Claude Code can fold a message in, so the bridge never
// answers busy the way a Chimera session does. An explicit append adds
// context for the next request without starting a turn.
func (b *Bridge) handleMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Content string `json:"content"`
		// Operator says the operator wrote it (service.WithOperatorWords).
		Operator bool `json:"operator"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if body.Content == "" {
		http.Error(w, "content required", http.StatusBadRequest)
		return
	}
	kind, id := "submit", ""
	if r.URL.Query().Get("append") == "true" {
		kind = "append"
	} else {
		b.mu.Lock()
		if b.session.busy {
			kind = "queue"
		} else {
			b.session.submittedAt = b.now()
		}
		if body.Operator && b.typeOperatorMessage != nil {
			id = b.keepOperatorMessage(body.Content)
		}
		b.mu.Unlock()
	}
	command := map[string]any{"type": kind, "text": body.Content}
	if id != "" {
		command["id"] = id
	}
	if err := b.send(command); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if kind == "append" {
		b.mu.Lock()
		b.session.showAppended(body.Content)
		b.mu.Unlock()
	}
	w.WriteHeader(http.StatusAccepted)
}

// submitStartLimit is how long a submitted message may take to start its
// turn before a compaction no longer waits for it: some commands start none.
const submitStartLimit = 15 * time.Second

// handleCompact asks the session to compact its conversation, with the
// person's focus instructions when given: the mod calls the engine's own
// compaction, the one /compact makes. Claude Code compacts only between
// turns, so a busy session answers 409, as a Chimera session does; so does
// one already compacting, and one whose submitted message has yet to start
// its turn, which the mod would compact ahead of.
func (b *Bridge) handleCompact(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Instructions string `json:"instructions"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	starting := !b.session.submittedAt.IsZero() && b.now().Sub(b.session.submittedAt) < submitStartLimit
	busy := b.session.busy || b.session.compacting || starting
	b.mu.Unlock()
	if busy {
		jsonreply.Write(w, http.StatusConflict, map[string]any{"error": "run already in progress"})
		return
	}
	command := map[string]any{"type": "compact"}
	if instructions := strings.TrimSpace(body.Instructions); instructions != "" {
		command["instructions"] = instructions
	}
	b.sendOrFail(w, command, http.StatusAccepted)
}

func (b *Bridge) handleInterrupt(w http.ResponseWriter, r *http.Request) {
	b.sendOrFail(w, map[string]any{"type": "interrupt"}, http.StatusNoContent)
}

// permissionAnswer is what the mod's tool.check hook receives: allow or deny
// from Legato, or ask to hand the prompt back to Claude Code's own dialog.
type permissionAnswer struct {
	Decision string `json:"decision"`
	Feedback string `json:"feedback,omitempty"`
	// Message, when set, is the text the model reads for a deny.
	Message string `json:"message,omitempty"`
	// Answers are a question's answers, which the mod hands back to Claude
	// Code inside the tool's own input.
	Answers map[string]string `json:"answers,omitempty"`
	// ReturnInput has the mod hand the tool's input back with the allow.
	// Claude Code accepts a plan no other way.
	ReturnInput bool `json:"returnInput,omitempty"`
	// UpdatedPermissions are permission changes the allow applies, in the
	// engine's own form.
	UpdatedPermissions []json.RawMessage `json:"updatedPermissions,omitempty"`
}

var askInTerminal = permissionAnswer{Decision: "ask"}

// bridgeClosing tells the hook that this bridge is going away (Legato is
// stopping or restarting), not that nobody watches: the hook asks the next
// bridge. An older hook reads it as no decision, as it read "ask".
var bridgeClosing = permissionAnswer{Decision: "closed"}

// modPermission is the mod's (or its hook's) request for a decision.
type modPermission struct {
	RequestID string         `json:"requestId"`
	Tool      string         `json:"tool"`
	Input     map[string]any `json:"input"`
	Reason    string         `json:"reason"`
	// Suggestions are the permission changes the engine would make for
	// its own "don't ask again".
	Suggestions []json.RawMessage `json:"suggestions"`
	// Resumed marks a request asked again after the bridge that held it
	// went away: it was open in the terminal all along.
	Resumed bool `json:"resumed"`
}

// handleModPermission holds the mod's request open until a person decides.
//
// The mod waits here rather than in its hook because a hook's own waiting is
// bounded to seconds, while time inside an engine call is not. With no native
// viewer attached there is nobody to answer in Legato, so the prompt goes
// straight back to the terminal.
func (b *Bridge) handleModPermission(w http.ResponseWriter, r *http.Request) {
	var body modPermission
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&body); err != nil || body.RequestID == "" {
		http.Error(w, "requestId, tool and input are required", http.StatusBadRequest)
		return
	}
	if body.Resumed && !b.awaitDescribed(w, r) {
		return
	}
	immutable, _ := json.Marshal(struct {
		Tool        string
		Input       map[string]any
		Suggestions []json.RawMessage
	}{body.Tool, body.Input, body.Suggestions})
	fingerprint := sha256.Sum256(immutable)
	b.mu.Lock()
	answered := b.waiters[body.RequestID] == nil && b.parked[body.RequestID].Decision == ""
	if previous, seen := b.requestInputs[body.RequestID]; seen && (previous != fingerprint || answered) {
		b.mu.Unlock()
		http.Error(w, "request identity was already used", http.StatusConflict)
		return
	}
	// The mod asks again for a request whose call timed out: wait on as before.
	if answer, ok := b.parked[body.RequestID]; ok {
		delete(b.parked, body.RequestID)
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, answer)
		return
	}
	if waiter := b.waiters[body.RequestID]; waiter != nil {
		if timer := b.detached[body.RequestID]; timer != nil {
			timer.Stop()
			delete(b.detached, body.RequestID)
		}
		b.mu.Unlock()
		b.awaitPermission(w, r, body.RequestID, waiter)
		return
	}
	b.raisePermission(w, r, body, fingerprint)
}

// raisePermission raises a new request in Legato and holds the call until a
// decision comes, or hands it to the terminal when nobody can answer. The
// caller holds b.mu, which this releases.
func (b *Bridge) raisePermission(w http.ResponseWriter, r *http.Request, body modPermission, fingerprint [32]byte) {
	unwatched := b.stream.Viewers() == 0
	if unwatched && !body.Resumed {
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, askInTerminal)
		return
	}
	if len(b.requestInputs) >= 10000 {
		b.mu.Unlock()
		http.Error(w, "bridge request capacity reached", http.StatusTooManyRequests)
		return
	}
	events := b.session.requestPermission(body.RequestID, body.Tool, body.Input, body.Reason, body.Suggestions)
	if events == nil {
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, askInTerminal)
		return
	}
	b.requestInputs[body.RequestID] = fingerprint
	waiter := make(chan permissionAnswer, 1)
	b.waiters[body.RequestID] = waiter
	b.publish(events)
	if unwatched {
		b.awaitViewer(body.RequestID, waiter)
	}
	b.mu.Unlock()
	b.awaitPermission(w, r, body.RequestID, waiter)
}

// awaitPermission holds the mod's call until a decision comes. When the call
// ends first, the request stays open for b.grace, for the mod to ask again.
func (b *Bridge) awaitPermission(w http.ResponseWriter, r *http.Request, requestID string, waiter chan permissionAnswer) {
	hold := time.NewTimer(b.holdFor)
	defer hold.Stop()
	select {
	case answer := <-waiter:
		jsonreply.Write(w, http.StatusOK, answer)
	case <-b.closed:
		jsonreply.Write(w, http.StatusOK, bridgeClosing)
	case <-hold.C:
		// Answer before Claude Code ends the call; the mod asks again.
		b.mu.Lock()
		b.detach(requestID, waiter)
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, permissionAnswer{Decision: "wait"})
	case <-r.Context().Done():
		b.mu.Lock()
		defer b.mu.Unlock()
		b.detach(requestID, waiter)
	}
}

// awaitDescribed holds a request asked again after a restart until the mod
// has described the session to this bridge: its hello starts the
// conversation over and would drop a request raised before it. It answers
// the call itself, and returns false, when the bridge closes or the mod is
// slow ("wait": the hook asks again).
func (b *Bridge) awaitDescribed(w http.ResponseWriter, r *http.Request) bool {
	hold := time.NewTimer(b.holdFor)
	defer hold.Stop()
	select {
	case <-b.described:
		return true
	case <-b.closed:
		jsonreply.Write(w, http.StatusOK, bridgeClosing)
	case <-hold.C:
		jsonreply.Write(w, http.StatusOK, permissionAnswer{Decision: "wait"})
	case <-r.Context().Done():
	}
	return false
}

// awaitViewer gives a request asked again after a restart resumedViewerWait
// for a viewer to come: after a restart Legato's viewers find the new bridge
// some seconds after it starts. With still nobody watching, the request goes
// back to the terminal. The caller holds b.mu.
func (b *Bridge) awaitViewer(requestID string, waiter chan permissionAnswer) {
	time.AfterFunc(b.resumedViewerWait, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.stream.Viewers() > 0 || b.waiters[requestID] != waiter {
			return
		}
		b.publish(b.session.expirePermission(requestID))
		b.deliver(requestID, waiter, askInTerminal)
	})
}

// detach keeps a held request open for b.grace after its call ended, for the
// mod to ask again. The caller holds b.mu.
func (b *Bridge) detach(requestID string, waiter chan permissionAnswer) {
	if b.waiters[requestID] != waiter {
		return
	}
	b.detached[requestID] = time.AfterFunc(b.grace, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.waiters[requestID] != waiter || b.detached[requestID] == nil {
			return
		}
		// The mod did not come back: the turn was interrupted and the
		// tool call dropped.
		delete(b.detached, requestID)
		delete(b.waiters, requestID)
		b.publish(b.session.expirePermission(requestID))
	})
}

// deliver sends a decision to the mod's held call, or keeps it for the mod's
// next call when the held one has ended. The caller holds b.mu.
func (b *Bridge) deliver(requestID string, waiter chan permissionAnswer, answer permissionAnswer) {
	delete(b.waiters, requestID)
	if timer := b.detached[requestID]; timer != nil {
		timer.Stop()
		delete(b.detached, requestID)
		b.parked[requestID] = answer
		time.AfterFunc(b.grace, func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			delete(b.parked, requestID)
		})
		return
	}
	waiter <- answer
}

// handlePermission applies Legato's decision and releases the waiting mod.
func (b *Bridge) handlePermission(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Decision string `json:"decision"`
		Feedback string `json:"feedback"`
		// Option names which of the request's options an allow takes.
		Option string `json:"option"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if body.Decision != "allow" && body.Decision != "deny" {
		http.Error(w, "decision must be allow or deny", http.StatusBadRequest)
		return
	}
	requestID := r.PathValue("requestId")
	b.mu.Lock()
	defer b.mu.Unlock()
	events, request, option, err := b.session.resolvePermission(requestID, body.Decision, body.Option)
	switch {
	case errors.Is(err, errNoSuchRequest):
		http.Error(w, "no pending permission request "+requestID, http.StatusNotFound)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	b.publish(events)
	if waiter := b.waiters[requestID]; waiter != nil {
		answer := permissionAnswer{Decision: body.Decision, Feedback: body.Feedback}
		if body.Decision == "deny" {
			answer.Message = denialMessage(body.Feedback)
		} else {
			answer.ReturnInput = request.plan != ""
			answer.UpdatedPermissions = option.updates
		}
		b.deliver(requestID, waiter, answer)
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleQuestion applies the answers given in Legato, or the person's choice
// not to answer, and releases the waiting mod.
func (b *Bridge) handleQuestion(w http.ResponseWriter, r *http.Request) {
	var body struct {
		// Answers holds, per question ID, the options chosen and any answer
		// the person typed.
		Answers   map[string][]string `json:"answers"`
		Dismissed bool                `json:"dismissed"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	requestID := r.PathValue("requestId")
	b.mu.Lock()
	defer b.mu.Unlock()
	var (
		events []nativeEvent
		answer permissionAnswer
		err    error
	)
	if body.Dismissed {
		events, err = b.session.dismissQuestion(requestID)
		answer = permissionAnswer{Decision: "deny", Message: questionDismissedMessage}
	} else {
		var answers map[string]string
		events, answers, err = b.session.answerQuestion(requestID, body.Answers)
		answer = permissionAnswer{Decision: "allow", Answers: answers}
	}
	switch {
	case errors.Is(err, errNoSuchRequest):
		http.Error(w, "no pending question "+requestID, http.StatusNotFound)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	b.publish(events)
	if waiter := b.waiters[requestID]; waiter != nil {
		b.deliver(requestID, waiter, answer)
	}
	w.WriteHeader(http.StatusNoContent)
}

// releaseSettledWaiters hands back to the terminal every held request the
// session no longer lists as pending (its turn ended, the conversation was
// cleared). The caller holds b.mu.
func (b *Bridge) releaseSettledWaiters() {
	for requestID, waiter := range b.waiters {
		if b.session.pendingIndex(requestID) < 0 {
			b.deliver(requestID, waiter, askInTerminal)
		}
	}
}

// notifyViewers tells the mod how many native viewers are attached, so it
// knows whether a person is following the session from Legato.
func (b *Bridge) notifyViewers(count int) {
	_ = b.send(map[string]any{"type": "viewers", "count": count})
}
