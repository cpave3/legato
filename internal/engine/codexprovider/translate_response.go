package codexprovider

import (
	"bufio"
	"encoding/json"
	"io"
	"slices"
	"strings"
)

// TranslateJSONBody restores the namespaced shape of every call in a
// non-streaming Responses API body. A body with no flattened call in it comes
// back unchanged, byte for byte; so does a body that is not JSON.
func (t *Translator) TranslateJSONBody(body []byte) ([]byte, Counts) {
	var counts Counts
	value, err := decodeJSON(body)
	if err != nil {
		return body, counts
	}
	if !t.restoreValue(value, &counts) {
		return body, counts
	}
	translated, err := json.Marshal(value)
	if err != nil {
		return body, counts
	}
	return translated, counts
}

// TranslateSSE copies a streamed Responses API answer to w, restoring the
// namespaced shape of every call in its events as they arrive; flush, when
// not nil, is called after each event so the stream reaches the client event
// by event. Events the model's calls do not appear in are copied unchanged,
// byte for byte.
func (t *Translator) TranslateSSE(w io.Writer, r io.Reader, flush func()) (Counts, error) {
	var counts Counts
	reader := bufio.NewReader(r)
	var lines []string
	deliver := func() error {
		if len(lines) == 0 {
			return nil
		}
		translated, restored := t.translateEvent(lines)
		counts.Restored += restored
		for _, line := range translated {
			if _, err := io.WriteString(w, line+"\n"); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(w, "\n"); err != nil {
			return err
		}
		lines = lines[:0]
		if flush != nil {
			flush()
		}
		return nil
	}
	for {
		line, readErr := reader.ReadString('\n')
		if trimmed := strings.TrimSuffix(line, "\n"); trimmed != "" || line == "\n" {
			// A blank line ends the event; anything else (comments included)
			// is part of it.
			if trimmed == "" && line == "\n" || trimmed == "\r" && line == "\r\n" {
				if err := deliver(); err != nil {
					return counts, err
				}
			} else {
				lines = append(lines, strings.TrimSuffix(trimmed, "\r"))
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				// A stream that ends mid-event still delivers it.
				if err := deliver(); err != nil {
					return counts, err
				}
				return counts, nil
			}
			return counts, readErr
		}
	}
}

// translateEvent restores the calls in one parsed SSE event, whose lines
// carry no line ends. The event's own lines come back when nothing in it
// moved; restored counts the calls it names.
func (t *Translator) translateEvent(lines []string) ([]string, int) {
	var dataIndexes []int
	var payload strings.Builder
	for index, line := range lines {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		dataIndexes = append(dataIndexes, index)
		if payload.Len() > 0 {
			payload.WriteByte('\n')
		}
		payload.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
	}
	if len(dataIndexes) == 0 {
		return lines, 0
	}
	var counts Counts
	value, err := decodeJSON([]byte(payload.String()))
	if err != nil || !t.restoreValue(value, &counts) {
		return lines, 0
	}
	translated, err := json.Marshal(value)
	if err != nil {
		return lines, 0
	}
	out := make([]string, 0, len(lines))
	for index, line := range lines {
		switch {
		case index == dataIndexes[0]:
			out = append(out, "data: "+string(translated))
		case slices.Contains(dataIndexes, index):
			// The payload is one data line now.
		default:
			out = append(out, line)
		}
	}
	return out, counts.Restored
}

// restoreValue walks a decoded JSON value and restores every function-call
// shaped object in it, wherever it sits (an output item, a completed
// response's output, anything a provider wraps one in). It reports whether
// anything moved.
func (t *Translator) restoreValue(value any, counts *Counts) bool {
	switch typed := value.(type) {
	case map[string]any:
		changed := t.restoreItem(typed, counts)
		for _, child := range typed {
			if t.restoreValue(child, counts) {
				changed = true
			}
		}
		return changed
	case []any:
		changed := false
		for _, child := range typed {
			if t.restoreValue(child, counts) {
				changed = true
			}
		}
		return changed
	}
	return false
}

// restoreItem restores one function-call shaped object. A call by a flat
// name gets the bare tool name and the namespace string the request carried,
// which is the shape Codex's tool router dispatches; a call by a bare name
// alone resolves when exactly one mapped server has a tool of that name and
// no plain tool of the request holds it. arguments, call_id, id and status
// are never touched.
func (t *Translator) restoreItem(item map[string]any, counts *Counts) bool {
	switch kind, _ := item["type"].(string); kind {
	case "function_call", "custom_tool_call":
	default:
		return false
	}
	name, _ := item["name"].(string)
	if name == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if ref, ok := t.flat[name]; ok {
		item["name"] = ref.Name
		item["namespace"] = ref.Namespace
		counts.Restored++
		return true
	}
	if !t.plainTool[name] && len(t.bare[name]) == 1 {
		item["namespace"] = t.bare[name][0].Namespace
		counts.Restored++
		return true
	}
	return false
}
