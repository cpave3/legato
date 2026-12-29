// Package codexprovider adapts a Codex session's model traffic to a provider
// that drops the Responses API's namespace tool type (LM Studio, llama.cpp):
// on the way out it flattens every namespace tool into plain function tools
// with unambiguous names, and on the way back it restores the model's calls to
// the namespaced shape Codex's tool router dispatches. It is a per-session
// loopback proxy: it holds no credentials, forwards the headers it is given
// untouched and logs nothing of the bodies it carries.
//
// Wire shapes (Codex 0.179.0, codex-rs/tools/src/responses_api.rs and
// protocol/src/models.rs): each MCP server's tools travel as one
// {"type":"namespace","name":<server>,"tools":[…]} entry among the request's
// tools; the model's calls come back as {"type":"function_call","name":<tool>,
// "namespace":<server>,"arguments":…,"call_id":…} items (custom tools as
// custom_tool_call with the same optional namespace), and Codex replays those
// items in later requests' input history.
package codexprovider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"sync"
)

// ToolRef names one tool the way Codex does: the bare name the MCP server
// knows it by, and the namespace (the server's mcp__-prefixed name) it lives
// in.
type ToolRef struct {
	Namespace string
	Name      string
}

// maxFlatName is the length limit of a flattened tool name: Codex accepts
// long names, but a local model's vocabulary of tool names does not.
const maxFlatName = 64

// Counts name what one translation pass changed, for the adapter's log line.
type Counts struct {
	// Flattened is how many nested tools became plain function tools.
	Flattened int
	// History is how many replayed history items were rewritten to their
	// flat name.
	History int
	// Restored is how many of the model's calls were given back their
	// namespace.
	Restored int
}

// Translator holds one session's bidirectional map between flattened tool
// names and the {namespace, name} pairs Codex uses. It is safe for use from
// concurrent requests.
type Translator struct {
	mu sync.Mutex
	// flat maps a flat name to its namespaced pair.
	flat map[string]ToolRef
	// pair maps a namespaced pair to its flat name.
	pair map[ToolRef]string
	// bare holds, per bare tool name, the pairs that have it: a call the
	// model made by the bare name alone resolves when exactly one does.
	bare map[string][]ToolRef
	// plainTool names the tools the request carried outside any namespace,
	// so a bare call is never restored onto a built-in tool's name.
	plainTool map[string]bool
}

// New returns an empty session translator.
func New() *Translator {
	return &Translator{
		flat:      map[string]ToolRef{},
		pair:      map[ToolRef]string{},
		bare:      map[string][]ToolRef{},
		plainTool: map[string]bool{},
	}
}

// TranslateRequest flattens the namespace tools in a Responses API request
// body and rewrites the namespaced call items in its input history to the
// flat names the flattened tools carry. A body with nothing to translate —
// no namespace tools, no known namespaced history — comes back unchanged,
// byte for byte; so does a body that is not JSON.
func (t *Translator) TranslateRequest(body []byte) ([]byte, Counts) {
	var counts Counts
	value, err := decodeJSON(body)
	if err != nil {
		return body, counts
	}
	request, ok := value.(map[string]any)
	if !ok {
		return body, counts
	}
	changed := false

	if tools, ok := request["tools"].([]any); ok {
		flat, flattened, toolChanged := t.flattenTools(tools)
		if toolChanged {
			request["tools"] = flat
			counts.Flattened += flattened
			changed = true
		}
	}
	if input, ok := request["input"].([]any); ok {
		for index, item := range input {
			entry, ok := item.(map[string]any)
			if !ok || !t.flattenHistoryItem(entry) {
				continue
			}
			input[index] = entry
			counts.History++
			changed = true
		}
	}
	if !changed {
		return body, counts
	}
	translated, err := json.Marshal(request)
	if err != nil {
		return body, counts
	}
	return translated, counts
}

// flattenTools returns the request's tool list with every namespace tool
// replaced, where it stood, by one plain tool per nested function (the
// namespace's own description is dropped with it: the flat names carry the
// server), and how many nested tools that made. toolChanged reports whether
// anything moved.
func (t *Translator) flattenTools(tools []any) (flat []any, flattened int, toolChanged bool) {
	flat = make([]any, 0, len(tools))
	for _, tool := range tools {
		entry, ok := tool.(map[string]any)
		if !ok || entry["type"] != "namespace" {
			if ok {
				if name, _ := entry["name"].(string); name != "" {
					t.notePlainTool(name)
				}
			}
			flat = append(flat, tool)
			continue
		}
		toolChanged = true // the envelope itself is gone, empty or not
		namespace, _ := entry["name"].(string)
		nested, _ := entry["tools"].([]any)
		for _, inner := range nested {
			function, ok := inner.(map[string]any)
			if !ok {
				continue
			}
			name, _ := function["name"].(string)
			if namespace == "" || name == "" {
				// Nothing to map the call back onto: send the tool as it is
				// rather than lose it entirely.
				flat = append(flat, inner)
				continue
			}
			functionFlat := maps.Clone(function)
			functionFlat["name"] = t.record(ToolRef{Namespace: namespace, Name: name})
			flat = append(flat, functionFlat)
			flattened++
		}
	}
	return flat, flattened, toolChanged
}

// historyItemTypes are the input-history items that name the tool they
// belong to. Outputs are matched by call_id, so one that names no tool is
// left alone; one that does is flattened with its call for consistency.
var historyItemTypes = map[string]bool{
	"function_call":           true,
	"custom_tool_call":        true,
	"function_call_output":    true,
	"custom_tool_call_output": true,
}

// flattenHistoryItem rewrites one history item to its flat name. It reports
// false for items that need no rewrite.
func (t *Translator) flattenHistoryItem(item map[string]any) bool {
	kind, _ := item["type"].(string)
	if !historyItemTypes[kind] {
		return false
	}
	name, _ := item["name"].(string)
	namespace, _ := item["namespace"].(string)
	if name == "" || namespace == "" {
		return false
	}
	flat, ok := t.flatFor(ToolRef{Namespace: namespace, Name: name})
	if !ok {
		return false
	}
	item["name"] = flat
	delete(item, "namespace")
	return true
}

// record maps ref to a flat name, reusing the one an earlier request gave it,
// and returns that name.
func (t *Translator) record(ref ToolRef) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if flat, ok := t.pair[ref]; ok {
		return flat
	}
	flat := t.uniqueFlatName(ref)
	t.pair[ref] = flat
	t.flat[flat] = ref
	t.bare[ref.Name] = append(t.bare[ref.Name], ref)
	return flat
}

// uniqueFlatName builds ref's flat name: namespace and name joined as
// Codex's legacy flat naming joins them (mcp__<server>__<tool>), sanitised
// to the characters a tool name may carry and cut to maxFlatName, with a
// numeric suffix when the result is already another tool's.
func (t *Translator) uniqueFlatName(ref ToolRef) string {
	base := sanitizeName(ref.Namespace + "__" + ref.Name)
	if len(base) > maxFlatName {
		base = base[:maxFlatName]
	}
	if _, taken := t.flat[base]; !taken {
		return base
	}
	stem := base
	if len(stem) > maxFlatName-2 {
		stem = stem[:maxFlatName-2]
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d", stem, n)
		if _, taken := t.flat[candidate]; !taken {
			return candidate
		}
	}
}

// sanitizeName replaces every character a tool name may not carry with an
// underscore. Codex's own flat naming does the same.
func sanitizeName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch {
		case 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z', '0' <= r && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// notePlainTool remembers a tool the request carried outside any namespace.
func (t *Translator) notePlainTool(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.plainTool[name] = true
}

// Namespaced returns the namespaced pair a flat name stands for.
func (t *Translator) Namespaced(flat string) (ToolRef, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	ref, ok := t.flat[flat]
	return ref, ok
}

// flatFor returns the flat name a namespaced pair is already mapped to.
func (t *Translator) flatFor(ref ToolRef) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	flat, ok := t.pair[ref]
	return flat, ok
}

// decodeJSON decodes one JSON value, keeping numbers as they were written.
func decodeJSON(body []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}
