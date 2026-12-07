package cli

import (
	"fmt"
	"io"
	"strings"
	"sync"
)

// transcript writes an ACP session to the agent's terminal as plain text:
// what was said, the tools called, and what waits for the person in Legato.
// The terminal is a log and a line input, not a second interface.
type transcript struct {
	out   io.Writer
	label string

	// mu guards closed: the bridge may still publish as the run ends.
	mu     sync.Mutex
	closed bool
	events chan map[string]any
	done   chan struct{}
	// streaming is set while a reply is being written on the current line.
	streaming bool
}

func newTranscript(out io.Writer, label string) *transcript {
	t := &transcript{out: out, label: label, events: make(chan map[string]any, 1024), done: make(chan struct{})}
	go t.write()
	return t
}

// event takes one native event. It never blocks: the bridge calls it with its
// lock held. A terminal that falls far behind loses lines, not the session.
func (t *transcript) event(event map[string]any) {
	if t.out == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	select {
	case t.events <- event:
	default:
		// codeeval-ignore silent-drop: the panel has the whole conversation; the terminal's copy is best effort
	}
}

func (t *transcript) line(text string) {
	t.event(map[string]any{"type": "transcript_line", "text": text})
}

func (t *transcript) close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	close(t.events)
	t.mu.Unlock()
	<-t.done
}

func (t *transcript) write() {
	defer close(t.done)
	for event := range t.events {
		if text := t.render(event); text != "" && t.out != nil {
			_, _ = io.WriteString(t.out, text)
		}
	}
}

// render is the text an event adds to the transcript.
func (t *transcript) render(event map[string]any) string {
	field := func(name string) string {
		value, _ := event[name].(string)
		return value
	}
	// A block opens on a line of its own, after any reply being streamed.
	block := func(text string) string {
		prefix := ""
		if t.streaming {
			prefix = "\n"
			t.streaming = false
		}
		return prefix + text + "\n"
	}
	switch event["type"] {
	case "transcript_line":
		return block(field("text"))
	case "user_message":
		return block("\n> " + strings.ReplaceAll(field("content"), "\n", "\n> "))
	case "assistant_text_delta":
		delta := field("delta")
		if delta == "" {
			return ""
		}
		prefix := ""
		if !t.streaming {
			prefix = "\n"
		}
		t.streaming = true
		return prefix + delta
	case "assistant_text_done":
		if t.streaming {
			t.streaming = false
			return "\n"
		}
		return ""
	case "reasoning_text_done":
		return block("(thinking) " + firstLineOf(field("text")))
	case "tool_call_start":
		name := field("name")
		summary := ""
		if display, ok := event["display"].(map[string]any); ok {
			summary, _ = display["summary"].(string)
		}
		if summary == "" {
			return block("[" + name + "]")
		}
		return block("[" + name + "] " + firstLineOf(summary))
	case "tool_call_result":
		result, _ := event["result"].(map[string]any)
		if failure, _ := result["error"].(string); failure != "" {
			return block("  failed: " + firstLineOf(failure))
		}
		if code, ok := result["exit_code"].(float64); ok && code != 0 {
			return block(fmt.Sprintf("  exit %d", int(code)))
		}
		return ""
	case "permission_request":
		return block("Waiting for you in Legato: allow " + field("tool") + ": " + firstLineOf(field("command")) + "?")
	case "question_request":
		text := "a question"
		if questions, ok := event["questions"].([]any); ok && len(questions) > 0 {
			if first, ok := questions[0].(map[string]any); ok {
				if asked, _ := first["question"].(string); asked != "" {
					text = asked
				}
			}
		}
		return block("Waiting for you in Legato: " + firstLineOf(text))
	case "permission_resolved":
		return block("  " + field("decision") + " in Legato")
	case "question_resolved":
		if dismissed, _ := event["dismissed"].(bool); dismissed {
			return block("  dismissed in Legato")
		}
		return block("  answered in Legato")
	case "permission_timeout", "question_timeout":
		return block("  no longer waiting")
	case "run_finished":
		reason := field("reason")
		switch reason {
		case "stop", "":
			return block("— " + t.label + " is done; it waits for a message.")
		case "reset":
			return ""
		}
		return block("— the turn ended: " + reason)
	case "error":
		return block("! " + field("error"))
	case "compaction_started":
		return block("Compacting the conversation…")
	}
	return ""
}

func firstLineOf(text string) string {
	text = strings.TrimSpace(text)
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		return text[:index] + " …"
	}
	return text
}
