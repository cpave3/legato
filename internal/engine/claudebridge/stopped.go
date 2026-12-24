package claudebridge

import (
	"errors"
	"log"
	"time"
)

// Claude Code refuses every message a plugin submits once its session was
// stopped from the terminal, until a person types there (LEG-1122). The mod
// then holds what it was sent, and reports it (messages_held); for a message
// the operator wrote it asks this bridge to have it typed (type_message), as it
// does for one that opens with a slash, which the engine takes from no plugin.
//
// Typed words are a person's to Claude Code, and end the stop. So the bridge
// types only its own copy of a message that came marked as the operator's
// through Legato's side of the endpoint, once, and soon after it came: the
// mod's side is reachable from inside the agent's sandbox, and gives an ID and
// nothing to type.

// typeWithin is how long after an operator's message came it may be typed: the
// mod asks within a moment of being sent it.
const typeWithin = time.Minute

// heldTextLimit is how much of a held message is shown.
const heldTextLimit = 500

var (
	errNotTyped = errors.New("the message could not be typed into the agent's terminal: send it again")
	errAtWork   = errors.New("the session is at work or asks something: send the message again")
)

type operatorMessage struct {
	text string
	at   time.Time
}

// keepOperatorMessage keeps a message for typing and names it for the mod.
// The caller holds b.mu.
func (b *Bridge) keepOperatorMessage(text string) string {
	now := b.now()
	for id, kept := range b.operatorMessages {
		if now.Sub(kept.at) > typeWithin {
			delete(b.operatorMessages, id)
		}
	}
	id := randomHex(8)
	b.operatorMessages[id] = operatorMessage{text: text, at: now}
	return id
}

// typeMessage answers the mod's type_message, and passes any other event over.
// The caller holds b.mu.
func (b *Bridge) typeMessage(event modEvent) {
	if event.Type != "type_message" {
		return
	}
	kept, ok := b.operatorMessages[event.ID]
	delete(b.operatorMessages, event.ID)
	switch {
	case !ok || b.now().Sub(kept.at) > typeWithin:
		b.failMessage(event.Text, errNotTyped)
	case b.session.busy || len(b.session.pending) > 0:
		b.failMessage(kept.text, errAtWork)
	default:
		go b.typeKept(event.ID, kept.text)
	}
}

func (b *Bridge) typeKept(id, text string) {
	if err := b.typeOperatorMessage(text); err != nil {
		log.Printf("claude bridge: the operator's message to %s was not typed: %v", b.taskID, err)
		b.mu.Lock()
		b.failMessage(text, err)
		b.mu.Unlock()
	}
	// The mod puts back the draft it took out of the message box, typed or not.
	// codeeval-ignore lost-errors/ignored-error: a mod that is gone ends the bridge (send), and has no box to restore
	_ = b.send(map[string]any{"type": "typed", "id": id})
}

// failMessage tells the panel a message was not sent. The caller holds b.mu.
func (b *Bridge) failMessage(text string, err error) {
	b.publish(b.session.apply(modEvent{Type: "message_failed", Text: text, Error: err.Error()}, b.now()))
}

// reportHeld tells OnHeld how many messages the session holds, when that
// changed, and once when the session is first described: what an earlier bridge
// said may be out of date. The caller holds b.eventMu, which keeps the reports
// in order, and not b.mu.
func (b *Bridge) reportHeld() {
	b.mu.Lock()
	held, described := len(b.session.held), b.session.described
	b.mu.Unlock()
	if b.onHeld == nil || !described || held == b.heldReported {
		return
	}
	if err := b.onHeld(held); err != nil {
		log.Printf("claude bridge: the held messages of %s were not recorded, trying again with its next events: %v", b.taskID, err)
		return
	}
	b.heldReported = held
}

func shownHeld(texts []string) []string {
	out := make([]string, 0, len(texts))
	for _, text := range texts {
		if runes := []rune(text); len(runes) > heldTextLimit {
			text = string(runes[:heldTextLimit]) + "…"
		}
		out = append(out, text)
	}
	return out
}
