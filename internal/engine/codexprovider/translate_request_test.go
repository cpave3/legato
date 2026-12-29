package codexprovider

import (
	"encoding/json"
	"strings"
	"testing"
)

// A request Codex sends on the Responses API: built-in tools are plain
// functions, each MCP server one namespace tool holding its functions. This
// is the shape captured from Codex 0.179.0 against a dummy provider.
const requestWithNamespaceTools = `{
  "model": "qwen4-35b-a3b",
  "stream": true,
  "instructions": "You are a helpful agent.",
  "tools": [
    {"type": "function", "name": "exec_command", "description": "Run a command", "strict": false,
     "parameters": {"type": "object", "properties": {"command": {"type": "string"}}, "required": ["command"]}},
    {"type": "function", "name": "view_image", "description": "View an image", "strict": false, "parameters": {"type": "object"}},
    {"type": "namespace", "name": "mcp__legato", "description": "Legato's tools for this session",
     "tools": [
       {"type": "function", "name": "show_components", "description": "Show a card", "strict": false,
        "parameters": {"type": "object", "properties": {"components": {"type": "array"}}}, "defer_loading": true},
       {"type": "custom", "name": "freeform_note", "description": "A freeform tool", "input_schema": {"type": "object"}}
     ]}
  ],
  "input": [
    {"type": "message", "role": "user", "content": [{"type": "input_text", "text": "Show me a stat."}]}
  ],
  "parallel_tool_calls": false,
  "reasoning": {"effort": "medium", "summary": "auto"}
}`

func TestNamespaceToolsFlattenIntoPlainFunctions(t *testing.T) {
	t.Parallel()
	translator := New()
	body, counts := translator.TranslateRequest([]byte(requestWithNamespaceTools))

	if counts.Flattened != 2 || counts.History != 0 {
		t.Fatalf("counts = %+v, want 2 flattened tools and no history rewrites", counts)
	}

	var request struct {
		Model  string           `json:"model"`
		Stream bool             `json:"stream"`
		Tools  []map[string]any `json:"tools"`
		Input  []map[string]any `json:"input"`
		Reason map[string]any   `json:"reasoning"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		t.Fatalf("translated request is not JSON: %v\n%s", err, body)
	}
	if request.Model != "qwen4-35b-a3b" || !request.Stream {
		t.Fatalf("model/stream changed: %q %v", request.Model, request.Stream)
	}
	if len(request.Input) != 1 || request.Input[0]["role"] != "user" {
		t.Fatalf("input changed: %#v", request.Input)
	}
	if _, ok := request.Reason["effort"]; !ok {
		t.Fatalf("reasoning changed: %#v", request.Reason)
	}

	// The plain tools keep their place and shape; the namespace tool is
	// replaced, where it stood, by one plain tool per nested function.
	wantTools := []struct {
		index int
		kind  string
		name  string
		extra map[string]any
	}{
		{0, "function", "exec_command", nil},
		{1, "function", "view_image", nil},
		{2, "function", "mcp__legato__show_components", map[string]any{"defer_loading": true}},
		{3, "custom", "mcp__legato__freeform_note", nil},
	}
	if len(request.Tools) != len(wantTools) {
		t.Fatalf("tools = %#v", request.Tools)
	}
	for _, want := range wantTools {
		tool := request.Tools[want.index]
		if tool["type"] != want.kind || tool["name"] != want.name {
			t.Fatalf("tool %d = %#v, want %s %s", want.index, tool, want.kind, want.name)
		}
		if tool["namespace"] != nil {
			t.Fatalf("tool %d kept a namespace field: %#v", want.index, tool)
		}
		for key, value := range want.extra {
			if tool[key] != value {
				t.Fatalf("tool %s lost %s: %#v", want.name, key, tool)
			}
		}
	}
	if got := request.Tools[2]["description"]; got != "Show a card" {
		t.Fatalf("flattened tool description = %#v", got)
	}
	parameters, ok := request.Tools[2]["parameters"].(map[string]any)
	if !ok || parameters["type"] != "object" {
		t.Fatalf("flattened tool parameters = %#v", request.Tools[2]["parameters"])
	}
}

func TestARequestWithoutNamespaceToolsPassesThroughByteForByte(t *testing.T) {
	t.Parallel()
	translator := New()
	body := []byte(`{"model":"gpt-6","stream":true,"tools":[{"type":"function","name":"exec_command","parameters":{"type":"object"}}],"input":[]}`)
	got, counts := translator.TranslateRequest(body)
	if string(got) != string(body) {
		t.Fatalf("body changed:\n got %s\nwant %s", got, body)
	}
	if counts != (Counts{}) {
		t.Fatalf("counts = %+v, want none", counts)
	}

	// A body that is not JSON at all is passed through unchanged too.
	plain := []byte("not json at all")
	if got, _ := translator.TranslateRequest(plain); string(got) != string(plain) {
		t.Fatalf("non-JSON body changed: %s", got)
	}
}

func TestNamespacedHistoryItemsFlattenForTheNextRequest(t *testing.T) {
	t.Parallel()
	translator := New()
	translator.TranslateRequest([]byte(requestWithNamespaceTools))

	// What Codex replays after a turn: the model's calls and their outputs,
	// in Codex's namespaced shape.
	history := `{"model":"qwen4-35b-a3b","stream":true,
 "tools":[{"type":"namespace","name":"mcp__legato","tools":[{"type":"function","name":"show_components","parameters":{"type":"object"}}]}],
 "input":[
   {"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]},
   {"type":"function_call","name":"show_components","namespace":"mcp__legato","call_id":"call_1","arguments":"{\"components\":[]}"},
   {"type":"function_call_output","call_id":"call_1","output":"[]"},
   {"type":"function_call","name":"exec_command","call_id":"call_2","arguments":"{\"command\":\"ls\"}"},
   {"type":"custom_tool_call","name":"freeform_note","namespace":"mcp__legato","call_id":"call_3","input":"a note"},
   {"type":"custom_tool_call_output","name":"freeform_note","namespace":"mcp__legato","call_id":"call_3","output":"ok"}
 ]}`
	body, counts := translator.TranslateRequest([]byte(history))

	var request struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(body, &request); err != nil {
		t.Fatalf("translated request is not JSON: %v\n%s", err, body)
	}
	if counts.History != 3 {
		t.Fatalf("history rewrites = %d, want 3 (both calls and the custom output that names its tool)", counts.History)
	}
	byCall := map[string]map[string]any{}
	for _, item := range request.Input {
		kind, _ := item["type"].(string)
		id, _ := item["call_id"].(string)
		byCall[kind+"/"+id] = item
	}
	if item := byCall["function_call/call_1"]; item["name"] != "mcp__legato__show_components" || item["namespace"] != nil {
		t.Fatalf("function_call history = %#v", item)
	}
	if item := byCall["function_call/call_2"]; item["name"] != "exec_command" || item["namespace"] != nil {
		t.Fatalf("a plain tool call was rewritten: %#v", item)
	}
	if item := byCall["custom_tool_call/call_3"]; item["name"] != "mcp__legato__freeform_note" || item["namespace"] != nil {
		t.Fatalf("custom_tool_call history = %#v", item)
	}
	if item := byCall["custom_tool_call_output/call_3"]; item["name"] != "mcp__legato__freeform_note" || item["namespace"] != nil {
		t.Fatalf("custom_tool_call_output history = %#v", item)
	}
	// The output that matched only by call_id is untouched.
	if item := byCall["function_call_output/call_1"]; item["name"] != nil || item["namespace"] != nil {
		t.Fatalf("an output without a name was rewritten: %#v", item)
	}

	// The same history translated again is stable: the flat names map to
	// themselves and nothing is rewritten twice.
	again, _ := translator.TranslateRequest(body)
	if string(again) != string(body) {
		t.Fatalf("history rewrite is not stable:\n%s\n%s", body, again)
	}
}

func TestAwkwardToolNamesRoundTripThroughSanitisedFlatNames(t *testing.T) {
	t.Parallel()
	translator := New()
	long := strings.Repeat("tool", 22) // 88 chars: mcp__x__ + this exceeds the 64-char limit
	body := []byte(`{"tools":[{"type":"namespace","name":"mcp__x","tools":[
		{"type":"function","name":"a.b","parameters":{"type":"object"}},
		{"type":"function","name":"` + long + `","parameters":{"type":"object"}},
		{"type":"function","name":"a_b","parameters":{"type":"object"}}
	]}],"input":[]}`)
	got, _ := translator.TranslateRequest(body)

	var request struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(got, &request); err != nil {
		t.Fatalf("translated request is not JSON: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range request.Tools {
		name, ok := tool["name"].(string)
		if !ok {
			t.Fatalf("tool without a name: %#v", tool)
		}
		if len(name) > 64 {
			t.Fatalf("flat name %q is %d chars, over the limit", name, len(name))
		}
		for _, r := range name {
			if !('a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' || r == '_' || r == '-') {
				t.Fatalf("flat name %q holds a character outside [A-Za-z0-9_-]", name)
			}
		}
		if names[name] {
			t.Fatalf("flat name %q is not unique", name)
		}
		names[name] = true
	}
	if !names["mcp__x__a_b"] {
		t.Fatalf("the dotted name did not sanitise to mcp__x__a_b: %#v", names)
	}
	// The map keeps the tool's real spelling, so a call is restored to the
	// name the MCP server actually has.
	if pair, ok := translator.Namespaced("mcp__x__a_b"); !ok || pair.Namespace != "mcp__x" || pair.Name != "a.b" {
		t.Fatalf("flat name mcp__x__a_b maps to %#v", pair)
	}
	// The a_b tool, whose candidate name the dotted one took, got a suffix of
	// its own and kept its own spelling.
	foundSuffixed := false
	for name := range names {
		if name == "mcp__x__a_b" {
			continue
		}
		if pair, ok := translator.Namespaced(name); ok && pair.Name == "a_b" && strings.HasPrefix(name, "mcp__x__a_b") {
			foundSuffixed = true
		}
		if pair, ok := translator.Namespaced(name); ok && len(pair.Name) == len(long) && pair.Name != long {
			t.Fatalf("the truncated name's pair lost the original spelling: %#v", pair)
		}
	}
	if !foundSuffixed {
		t.Fatalf("the colliding a_b tool was not given its own flat name: %#v", names)
	}
	// Every flattened tool maps back for the response direction: the map is
	// the authority, whatever the spelling came out as.
	for name := range names {
		if _, ok := translator.Namespaced(name); !ok {
			t.Fatalf("flat name %q has no namespaced pair", name)
		}
	}
}

func TestCollidingFlatNamesGetASuffix(t *testing.T) {
	t.Parallel()
	translator := New()
	// Two servers whose tools sanitise to the same flat name.
	body := []byte(`{"tools":[
		{"type":"namespace","name":"mcp__a","tools":[{"type":"function","name":"tool","parameters":{"type":"object"}}]},
		{"type":"namespace","name":"mcp__b","tools":[{"type":"function","name":"tool","parameters":{"type":"object"}}]}
	],"input":[]}`)
	got, counts := translator.TranslateRequest(body)
	if counts.Flattened != 2 {
		t.Fatalf("counts = %+v", counts)
	}
	var request struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(got, &request); err != nil {
		t.Fatalf("translated request is not JSON: %v", err)
	}
	seen := map[string]string{}
	for _, tool := range request.Tools {
		name := tool["name"].(string)
		if first, ok := seen[name]; ok {
			t.Fatalf("flat name %q used by both %s and its collision", name, first)
		}
		seen[name] = name
		pair, ok := translator.Namespaced(name)
		if !ok {
			t.Fatalf("flat name %q has no pair", name)
		}
		if pair.Name != "tool" {
			t.Fatalf("flat name %q maps to tool name %q", name, pair.Name)
		}
	}
}
