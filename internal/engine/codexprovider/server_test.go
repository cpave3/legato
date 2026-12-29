package codexprovider

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// startAdapter runs the adapter on a loopback port of its own choosing, with
// the given providers, until the test ends, and returns its base URL.
func startAdapter(t *testing.T, providers map[string]string, logf func(string, ...any)) string {
	t.Helper()
	ready := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		if err := Serve(ctx, Options{Providers: providers, Logf: logf, Ready: func(url string) { ready <- url }}); err != nil {
			t.Errorf("Serve: %v", err)
		}
	}()
	select {
	case url := <-ready:
		return url
	case <-time.After(5 * time.Second):
		t.Fatal("the adapter never came up")
		return ""
	}
}

// capturedRequest is what a fake provider saw.
type capturedRequest struct {
	method string
	path   string
	tools  []map[string]any
	header http.Header
}

// fakeDropProvider behaves as LM Studio was observed to on /v1/responses: it
// takes whatever tools it is given and streams a function call for a
// flattened tool name. What it received is kept for the assertions.
type fakeDropProvider struct {
	*httptest.Server
	mu       sync.Mutex
	requests []capturedRequest
	// release, when not nil, is waited on after the first event, so a test
	// can prove the adapter streams event by event.
	release chan struct{}
}

func newFakeDropProvider(t *testing.T) *fakeDropProvider {
	t.Helper()
	fake := &fakeDropProvider{}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var request struct {
			Tools []map[string]any `json:"tools"`
		}
		json.Unmarshal(body, &request)
		fake.mu.Lock()
		fake.requests = append(fake.requests, capturedRequest{method: r.Method, path: r.URL.Path, tools: request.Tools, header: r.Header.Clone()})
		fake.mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"output\":[]}}\n\n")
		flusher.Flush()
		if fake.release != nil {
			select {
			case <-fake.release:
			case <-r.Context().Done():
				return
			}
		}
		io.WriteString(w, "event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"type\":\"function_call\",\"id\":\"fc_1\",\"status\":\"in_progress\",\"call_id\":\"call_1\",\"name\":\"mcp__legato__show_components\",\"arguments\":\"\"}}\n\n")
		flusher.Flush()
		io.WriteString(w, "event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"type\":\"function_call\",\"id\":\"fc_1\",\"status\":\"completed\",\"call_id\":\"call_1\",\"name\":\"mcp__legato__show_components\",\"arguments\":\"{}\"}}\n\n")
		flusher.Flush()
	}))
	t.Cleanup(fake.Close)
	return fake
}

func (f *fakeDropProvider) lastRequest() capturedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[len(f.requests)-1]
}

// postToAdapter sends a Responses API request through the adapter, the way
// Codex's app server would.
func postToAdapter(t *testing.T, adapterURL, path, contentType string, body []byte) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, adapterURL+path, strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("Authorization", "Bearer the-operator-token")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("the adapter did not answer: %v", err)
	}
	t.Cleanup(func() { response.Body.Close() })
	return response
}

func TestTheAdapterFlattensRequestsAndRestoresTheStream(t *testing.T) {
	t.Parallel()
	fake := newFakeDropProvider(t)
	fake.release = make(chan struct{})

	var logLines sync.Mutex
	var logs strings.Builder
	adapterURL := startAdapter(t, map[string]string{"lmstudio": fake.URL + "/v1"}, func(format string, args ...any) {
		logLines.Lock()
		fmt.Fprintf(&logs, format+"\n", args...)
		logLines.Unlock()
	})

	response := postToAdapter(t, adapterURL, "/lmstudio/v1/responses", "application/json", []byte(requestWithNamespaceTools))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	if got := response.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Fatalf("content type = %q", got)
	}

	// The first event streams through before the provider has finished its
	// answer: the adapter flushes event by event.
	events := make(chan string, 8)
	var streamCopy strings.Builder
	streamed := make(chan struct{})
	go func() {
		defer close(streamed)
		defer close(events)
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			line := scanner.Text()
			streamCopy.WriteString(line + "\n")
			if strings.HasPrefix(line, "event: ") {
				events <- strings.TrimSpace(strings.TrimPrefix(line, "event: "))
			}
		}
	}()
	var first string
	select {
	case first = <-events:
	case <-time.After(2 * time.Second):
		t.Fatal("the adapter held the stream back: the first event only arrived with the whole answer")
	}
	if first != "response.created" {
		t.Fatalf("first event = %q", first)
	}
	close(fake.release)
	seen := []string{first}
	for event := range events {
		seen = append(seen, event)
	}
	if strings.Join(seen, ",") != "response.created,response.output_item.added,response.output_item.done" {
		t.Fatalf("events = %v", seen)
	}
	<-streamed

	// What the provider received: no namespace tool, the flat functions in
	// its place, the operator's Authorization header untouched, and the
	// upstream path the configured base URL names.
	received := fake.lastRequest()
	if received.path != "/v1/responses" {
		t.Fatalf("upstream path = %q", received.path)
	}
	if received.header.Get("Authorization") != "Bearer the-operator-token" {
		t.Fatalf("Authorization was not forwarded: %q", received.header.Get("Authorization"))
	}
	if received.header.Get("Accept-Encoding") != "identity" {
		t.Fatalf("Accept-Encoding = %q, want identity so the answer stays readable", received.header.Get("Accept-Encoding"))
	}
	toolNames := map[string]bool{}
	for _, tool := range received.tools {
		kind, _ := tool["type"].(string)
		if kind == "namespace" {
			t.Fatalf("the provider was sent a namespace tool: %#v", tool)
		}
		name, _ := tool["name"].(string)
		toolNames[name] = true
	}
	if !toolNames["mcp__legato__show_components"] || !toolNames["mcp__legato__freeform_note"] || !toolNames["exec_command"] {
		t.Fatalf("flattened tool names = %#v", toolNames)
	}

	// What Codex received: the restored, namespaced call.
	body := streamCopy.String()
	if !strings.Contains(body, `"name":"show_components","namespace":"mcp__legato"`) {
		t.Fatalf("the stream did not restore the call:\n%s", body)
	}
	if strings.Contains(body, "mcp__legato__show_components") {
		t.Fatalf("a flattened name reached Codex:\n%s", body)
	}

	// The log says what happened without ever saying what was carried.
	logLines.Lock()
	logged := logs.String()
	logLines.Unlock()
	if !strings.Contains(logged, "POST /lmstudio/v1/responses") || !strings.Contains(logged, "200") {
		t.Fatalf("the log line does not name method, path and status:\n%s", logged)
	}
	for _, secret := range []string{"Show a card", "Show me a stat", "the-operator-token", "mcp__legato__show_components"} {
		if strings.Contains(logged, secret) {
			t.Fatalf("the log carries %q:\n%s", secret, logged)
		}
	}
}

func TestNonStreamingAnswersAndPlainRequestsPassThrough(t *testing.T) {
	t.Parallel()
	// A provider that answers JSON, whatever it is asked.
	var gotPath string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"object":"list","data":[{"id":"qwen4-35b-a3b","object":"model"}]}`)
	}))
	t.Cleanup(fake.Close)
	adapterURL := startAdapter(t, map[string]string{"lmstudio": fake.URL}, nil)

	// A models listing carries nothing to translate and keeps its shape.
	response, err := http.Get(adapterURL + "/lmstudio/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if gotPath != "/v1/models" {
		t.Fatalf("upstream path = %q", gotPath)
	}
	if string(body) != `{"object":"list","data":[{"id":"qwen4-35b-a3b","object":"model"}]}` {
		t.Fatalf("a plain answer changed: %s", body)
	}
	if response.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("content type = %q", response.Header.Get("Content-Type"))
	}

	// A non-streaming Responses answer restores its calls too.
	answers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"resp_9","output":[{"type":"function_call","call_id":"call_9","name":"mcp__legato__show_components","arguments":"{}"}]}`)
	}))
	t.Cleanup(answers.Close)
	adapterURL = startAdapter(t, map[string]string{"lmstudio": answers.URL}, nil)
	response = postToAdapter(t, adapterURL, "/lmstudio/v1/responses", "application/json", []byte(requestWithNamespaceTools))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	body, _ = io.ReadAll(response.Body)
	if !strings.Contains(string(body), `"name":"show_components","namespace":"mcp__legato"`) {
		t.Fatalf("the answer did not restore the call: %s", body)
	}
}

func TestUnknownProvidersAndDeadUpstreamsSaySo(t *testing.T) {
	t.Parallel()
	adapterURL := startAdapter(t, map[string]string{"lmstudio": "http://127.0.0.1:1/v1"}, nil)

	response, err := http.Post(adapterURL+"/other/v1/responses", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("an unknown provider answered %d", response.StatusCode)
	}

	response = postToAdapter(t, adapterURL, "/lmstudio/v1/responses", "application/json", []byte(`{"tools":[],"input":[]}`))
	if response.StatusCode != http.StatusBadGateway {
		t.Fatalf("a dead upstream answered %d", response.StatusCode)
	}
	message, _ := io.ReadAll(response.Body)
	if strings.Contains(string(message), "arguments") || len(message) > 200 {
		t.Fatalf("the failure message says too much: %q", message)
	}
}

func TestServeRefusesAnUnusableProviderMap(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for name, providers := range map[string]map[string]string{
		"empty":    {},
		"not http": {"lmstudio": "ftp://example.invalid/v1"},
		"no host":  {"lmstudio": "http:///v1"},
	} {
		if err := Serve(ctx, Options{Providers: providers}); err == nil {
			t.Fatalf("%s: Serve accepted %v", name, providers)
		}
	}
}
