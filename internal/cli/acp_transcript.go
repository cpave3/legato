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
	write, known := renderers[str(event, "type")]
	if !known {
		return ""
	}
	return write(t, event)
}

// renderers write each kind of event the transcript shows.
var renderers = map[string]func(t *transcript, event map[string]any) string{
	"transcript_line": func(t *transcript, e map[string]any) string { return t.block(str(e, "text")) },
	"user_message": func(t *transcript, e map[string]any) string {
		return t.block("\n> " + strings.ReplaceAll(str(e, "content"), "\n", "\n> "))
	},
	"assistant_text_delta": (*transcript).delta,
	"assistant_text_done":  (*transcript).replyDone,
	"reasoning_text_done": func(t *transcript, e map[string]any) string {
		return t.block("(thinking) " + firstLineOf(str(e, "text")))
	},
	"tool_call_start":  (*transcript).toolStart,
	"tool_call_result": (*transcript).toolResult,
	"permission_request": func(t *transcript, e map[string]any) string {
		return t.block("Waiting for you in Legato: allow " + str(e, "tool") + ": " + firstLineOf(str(e, "command")) + "?")
	},
	"question_request": func(t *transcript, e map[string]any) string {
		return t.block("Waiting for you in Legato: " + firstLineOf(firstQuestion(e)))
	},
	"permission_resolved": func(t *transcript, e map[string]any) string { return t.block("  " + str(e, "decision") + " in Legato") },
	"question_resolved": func(t *transcript, e map[string]any) string {
		if dismissed, _ := e["dismissed"].(bool); dismissed {
			return t.block("  dismissed in Legato")
		}
		return t.block("  answered in Legato")
	},
	"permission_timeout": func(t *transcript, _ map[string]any) string { return t.block("  no longer waiting") },
	"question_timeout":   func(t *transcript, _ map[string]any) string { return t.block("  no longer waiting") },
	"run_finished":       (*transcript).runFinished,
	"error":              func(t *transcript, e map[string]any) string { return t.block("! " + str(e, "error")) },
	"compaction_started": func(t *transcript, _ map[string]any) string { return t.block("Compacting the conversation…") },
}

func str(event map[string]any, name string) string {
	value, _ := event[name].(string)
	return value
}

// block opens text on a line of its own, after any reply being streamed.
func (t *transcript) block(text string) string {
	prefix := ""
	if t.streaming {
		prefix = "\n"
		t.streaming = false
	}
	return prefix + text + "\n"
}

func (t *transcript) delta(event map[string]any) string {
	delta := str(event, "delta")
	if delta == "" {
		return ""
	}
	prefix := ""
	if !t.streaming {
		prefix = "\n"
	}
	t.streaming = true
	return prefix + delta
}

func (t *transcript) replyDone(map[string]any) string {
	if !t.streaming {
		return ""
	}
	t.streaming = false
	return "\n"
}

func (t *transcript) toolStart(event map[string]any) string {
	summary := ""
	if display, ok := event["display"].(map[string]any); ok {
		summary, _ = display["summary"].(string)
	}
	if summary == "" {
		return t.block("[" + str(event, "name") + "]")
	}
	return t.block("[" + str(event, "name") + "] " + firstLineOf(summary))
}

func (t *transcript) toolResult(event map[string]any) string {
	result, _ := event["result"].(map[string]any)
	if failure, _ := result["error"].(string); failure != "" {
		return t.block("  failed: " + firstLineOf(failure))
	}
	if code, ok := result["exit_code"].(float64); ok && code != 0 {
		return t.block(fmt.Sprintf("  exit %d", int(code)))
	}
	return ""
}

func (t *transcript) runFinished(event map[string]any) string {
	switch reason := str(event, "reason"); reason {
	case "stop", "":
		return t.block("— " + t.label + " is done; it waits for a message.")
	case "reset":
		return ""
	default:
		return t.block("— the turn ended: " + reason)
	}
}

// firstQuestion is the first question a question request asks.
func firstQuestion(event map[string]any) string {
	questions, _ := event["questions"].([]any)
	if len(questions) == 0 {
		return "a question"
	}
	first, _ := questions[0].(map[string]any)
	if asked, _ := first["question"].(string); asked != "" {
		return asked
	}
	return "a question"
}

func firstLineOf(text string) string {
	text = strings.TrimSpace(text)
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		return text[:index] + " …"
	}
	return text
}
