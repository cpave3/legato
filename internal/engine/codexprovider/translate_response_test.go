package codexprovider

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// responseTranslator is a translator that has seen a session's tools, as it
// would have after one request.
func responseTranslator(t *testing.T) *Translator {
	t.Helper()
	translator := New()
	_, counts := translator.TranslateRequest([]byte(requestWithNamespaceTools))
	if counts.Flattened != 2 {
		t.Fatalf("setup flattened %d tools, want 2", counts.Flattened)
	}
	return translator
}

// A streamed Responses API answer whose model called a flattened MCP tool:
// the item appears in output_item.added (arguments still empty), its
// arguments stream in deltas that carry no name, and the finished item comes
// back in output_item.done and in the response.completed output.
const streamedAnswer = `event: response.created
data: {"type":"response.created","response":{"id":"resp_1","output":[]}}

event: response.output_item.added
data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","status":"in_progress","call_id":"call_1","name":"mcp__legato__show_components","arguments":""}}

event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"components\":"}

event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"[]}"}

event: response.function_call_arguments.done
data: {"type":"response.function_call_arguments.done","item_id":"fc_1","output_index":0,"arguments":"{\"components\":[]}"}

event: response.output_item.done
data: {"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","status":"completed","call_id":"call_1","name":"mcp__legato__show_components","arguments":"{\"components\":[]}", "token_usage":{"input":10}}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_1","output":[{"type":"function_call","id":"fc_1","status":"completed","call_id":"call_1","name":"mcp__legato__show_components","arguments":"{\"components\":[]}"},{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"Shown."}]}]}}

`

func TestStreamedCallsComeBackNamespaced(t *testing.T) {
	t.Parallel()
	translator := responseTranslator(t)

	var out bytes.Buffer
	counts, err := translator.TranslateSSE(&out, strings.NewReader(streamedAnswer), nil)
	if err != nil {
		t.Fatalf("TranslateSSE: %v", err)
	}
	if counts.Restored != 3 {
		t.Fatalf("restored %d calls, want 3 (added, done, completed)", counts.Restored)
	}
	got := out.String()

	// Every event is still an event, in order, and the ones the model's call
	// does not appear in are byte-identical.
	if !strings.HasPrefix(got, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"output\":[]}}\n\n") {
		t.Fatalf("the untouched leading event changed:\n%s", got)
	}
	for _, unchanged := range []string{
		"event: response.function_call_arguments.delta\ndata: {\"type\":\"response.function_call_arguments.delta\",\"item_id\":\"fc_1\",\"output_index\":0,\"delta\":\"{\\\"components\\\":\"}\n\n",
		"event: response.function_call_arguments.done\ndata: {\"type\":\"response.function_call_arguments.done\",\"item_id\":\"fc_1\",\"output_index\":0,\"arguments\":\"{\\\"components\\\":[]}\"}\n\n",
	} {
		if !strings.Contains(got, unchanged) {
			t.Fatalf("an argument event changed:\nwant %s\ngot  %s", unchanged, got)
		}
	}

	// The restored items carry the bare name plus the namespace string the
	// request carried, which is the shape Codex's tool router dispatches;
	// call_id, id and status are the model's own, and the arguments are
	// whatever that event carried (empty in added, full in done).
	assertRestoredItem := func(event, arguments string) {
		at := strings.Index(got, event)
		if at < 0 {
			t.Fatalf("event %s is gone:\n%s", event, got)
		}
		line := got[at+len(event):]
		end := strings.Index(line, "\n")
		var payload struct {
			Item  map[string]any `json:"item"`
			Index int            `json:"output_index"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line[:end], "data: ")), &payload); err != nil {
			t.Fatalf("event %s data is not JSON: %v", event, err)
		}
		if payload.Item["name"] != "show_components" || payload.Item["namespace"] != "mcp__legato" {
			t.Fatalf("event %s item = %#v", event, payload.Item)
		}
		if payload.Item["call_id"] != "call_1" || payload.Item["arguments"] != arguments {
			t.Fatalf("event %s item changed its call: %#v", event, payload.Item)
		}
		if payload.Index != 0 {
			t.Fatalf("event %s output_index = %d", event, payload.Index)
		}
	}
	assertRestoredItem("event: response.output_item.added\ndata: ", "")
	assertRestoredItem("event: response.output_item.done\ndata: ", "{\"components\":[]}")
	if !strings.Contains(got, `"name":"show_components","namespace":"mcp__legato"`) || strings.Contains(got, "mcp__legato__show_components") {
		t.Fatalf("the completed output was not restored:\n%s", got)
	}
	// The message item beside the call is untouched.
	if !strings.Contains(got, `"text":"Shown."`) {
		t.Fatalf("the assistant message changed:\n%s", got)
	}
}

func TestAPlainStreamedAnswerIsUntouched(t *testing.T) {
	t.Parallel()
	translator := responseTranslator(t)
	answer := "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"output\":[]}}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[]}]}}\n\n"
	var out bytes.Buffer
	counts, err := translator.TranslateSSE(&out, strings.NewReader(answer), nil)
	if err != nil {
		t.Fatalf("TranslateSSE: %v", err)
	}
	if out.String() != answer {
		t.Fatalf("answer changed:\n got %s\nwant %s", out.String(), answer)
	}
	if counts != (Counts{}) {
		t.Fatalf("counts = %+v", counts)
	}
}

func TestAStreamThatEndsMidEventStillDeliversIt(t *testing.T) {
	t.Parallel()
	translator := responseTranslator(t)
	answer := "event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call_9\",\"name\":\"mcp__legato__show_components\",\"arguments\":\"{}\"}}"
	var out bytes.Buffer
	if _, err := translator.TranslateSSE(&out, strings.NewReader(answer), nil); err != nil {
		t.Fatalf("TranslateSSE: %v", err)
	}
	if !strings.Contains(out.String(), `"name":"show_components","namespace":"mcp__legato"`) {
		t.Fatalf("the unterminated final event was lost:\n%s", out.String())
	}
}

func TestNonStreamingBodiesRestoreTheirCalls(t *testing.T) {
	t.Parallel()
	translator := responseTranslator(t)
	body := []byte(`{"id":"resp_2","output":[
	  {"type":"reasoning","id":"r_1","summary":[]},
	  {"type":"function_call","id":"fc_2","status":"completed","call_id":"call_2","name":"mcp__legato__show_components","arguments":"{}"},
	  {"type":"custom_tool_call","id":"fc_3","status":"completed","call_id":"call_3","name":"mcp__legato__freeform_note","input":"note"},
	  {"type":"message","id":"msg_2","role":"assistant","content":[{"type":"output_text","text":"Done."}]}
	],"usage":{"input_tokens":7,"output_tokens":3}}`)
	got, counts := translator.TranslateJSONBody(body)
	if counts.Restored != 2 {
		t.Fatalf("counts = %+v", counts)
	}
	var response struct {
		Output []map[string]any `json:"output"`
		Usage  map[string]any   `json:"usage"`
	}
	if err := json.Unmarshal(got, &response); err != nil {
		t.Fatalf("translated body is not JSON: %v\n%s", err, got)
	}
	if response.Output[1]["name"] != "show_components" || response.Output[1]["namespace"] != "mcp__legato" {
		t.Fatalf("function_call = %#v", response.Output[1])
	}
	if response.Output[2]["name"] != "freeform_note" || response.Output[2]["namespace"] != "mcp__legato" {
		t.Fatalf("custom_tool_call = %#v", response.Output[2])
	}
	if response.Usage["input_tokens"] != float64(7) {
		t.Fatalf("usage changed: %#v", response.Usage)
	}
	if string(got) == string(body) {
		t.Fatal("the body was not rewritten at all")
	}

	// A body with no calls of ours comes back unchanged.
	plain := []byte(`{"id":"resp_3","output":[{"type":"message","role":"assistant","content":[]}],"error":null}`)
	if again, counts := translator.TranslateJSONBody(plain); string(again) != string(plain) || counts != (Counts{}) {
		t.Fatalf("an answer without our tools changed: %s", again)
	}
}

func TestABareCallResolvesWhenExactlyOneServerHasTheTool(t *testing.T) {
	t.Parallel()
	translator := responseTranslator(t)

	// The model called the bare name. Legato's server is the only one mapped
	// with that tool, so the call is restored onto it.
	body := []byte(`{"output":[{"type":"function_call","call_id":"call_b","name":"show_components","arguments":"{}"}]}`)
	got, counts := translator.TranslateJSONBody(body)
	if counts.Restored != 1 {
		t.Fatalf("counts = %+v", counts)
	}
	if !strings.Contains(string(got), `"name":"show_components","namespace":"mcp__legato"`) {
		t.Fatalf("the bare call was not resolved: %s", got)
	}

	// A built-in tool's name is never taken for a bare call, even when a
	// server also has a tool of that name.
	translator2 := New()
	translator2.TranslateRequest([]byte(`{"tools":[
	  {"type":"function","name":"exec_command","parameters":{"type":"object"}},
	  {"type":"namespace","name":"mcp__legato","tools":[{"type":"function","name":"exec_command","parameters":{"type":"object"}}]}
	],"input":[]}`))
	got, counts = translator2.TranslateJSONBody([]byte(`{"output":[{"type":"function_call","call_id":"call_c","name":"exec_command","arguments":"{}"}]}`))
	if counts != (Counts{}) {
		t.Fatalf("a built-in call was rewritten: %s", got)
	}
	if strings.Contains(string(got), "namespace") {
		t.Fatalf("a built-in call gained a namespace: %s", got)
	}
}

func TestAnAmbiguousBareCallIsLeftAlone(t *testing.T) {
	t.Parallel()
	translator := New()
	translator.TranslateRequest([]byte(`{"tools":[
	  {"type":"namespace","name":"mcp__a","tools":[{"type":"function","name":"tool","parameters":{"type":"object"}}]},
	  {"type":"namespace","name":"mcp__b","tools":[{"type":"function","name":"tool","parameters":{"type":"object"}}]}
	],"input":[]}`))
	body := []byte(`{"output":[{"type":"function_call","call_id":"call_d","name":"tool","arguments":"{}"}]}`)
	got, counts := translator.TranslateJSONBody(body)
	if counts != (Counts{}) {
		t.Fatalf("an ambiguous call was rewritten: %s", got)
	}
	if string(got) != string(body) {
		t.Fatalf("an ambiguous call changed: %s", got)
	}
}
