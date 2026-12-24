package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

type windowAgentFake struct{ chimeraSnapshotAgentFake }

func (f *windowAgentFake) HasChimeraEndpoint(context.Context, string) bool { return true }

type windowedSnapshot struct {
	Messages  []json.RawMessage `json:"messages"`
	ToolCalls []struct {
		CallID  string `json:"callId"`
		Trimmed bool   `json:"trimmed"`
	} `json:"toolCalls"`
	Window struct {
		Start     int    `json:"start"`
		Total     int    `json:"total"`
		Continues bool   `json:"continues"`
		Before    string `json:"before"`
		After     string `json:"after"`
	} `json:"window"`
}

// The panel reads a long session in windows: the newest first, older ones by
// cursor, and only what is new from then on.
func TestNativeSnapshotIsReadInWindows(t *testing.T) {
	t.Parallel()
	messages := make([]string, 500)
	for index := range messages {
		messages[index] = fmt.Sprintf(`{"role":"user","content":"m%d"}`, index)
	}
	messages[499] = `{"role":"assistant","content":[{"type":"tool-call"}]}`
	output := strings.Repeat("x", 100_000)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/context") {
			fmt.Fprint(w, `{"contextWindow":1}`)
			return
		}
		fmt.Fprintf(w, `{"id":"s","status":"idle","messages":[%s],"toolCalls":[{"callId":"toolu/1","name":"bash","result":{"stdout":%q}}]}`, strings.Join(messages, ","), output)
	}))
	t.Cleanup(upstream.Close)
	id := "s"
	agents := &windowAgentFake{chimeraSnapshotAgentFake{session: &store.AgentSession{TaskID: "t", ChimeraSessionID: &id, ChimeraEndpoint: &upstream.URL}}}
	handler := New(nil, agents, nil, ":0").Handler()
	get := func(path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/agents/t/chimera/"+path, nil))
		return response
	}
	read := func(query url.Values) windowedSnapshot {
		t.Helper()
		response := get("snapshot?" + query.Encode())
		var snap windowedSnapshot
		if err := json.Unmarshal(response.Body.Bytes(), &snap); response.Code != http.StatusOK || err != nil {
			t.Fatalf("%v: status=%d err=%v", query, response.Code, err)
		}
		return snap
	}

	newest := read(nil)
	if len(newest.Messages) != 200 || newest.Window.Start != 300 || newest.Window.Total != 500 || !newest.ToolCalls[0].Trimmed {
		t.Fatalf("newest = %d messages, %+v", len(newest.Messages), newest.Window)
	}
	older := read(url.Values{"before": {newest.Window.Before}, "limit": {"50"}})
	if len(older.Messages) != 50 || older.Window.Start != 250 || len(older.ToolCalls) != 0 {
		t.Fatalf("older = %d messages, %+v", len(older.Messages), older.Window)
	}
	again := read(url.Values{"after": {newest.Window.After}})
	if len(again.Messages) != 1 || !again.Window.Continues {
		t.Fatalf("again = %d messages, %+v", len(again.Messages), again.Window)
	}
	if response := get("snapshot?before=3:abc"); response.Code != http.StatusConflict {
		t.Fatalf("a cursor of another conversation: status=%d", response.Code)
	}
	if response := get("snapshot?limit=none"); response.Code != http.StatusBadRequest {
		t.Fatalf("a bad limit: status=%d", response.Code)
	}

	whole := get("tool-calls/toolu%2F1")
	if whole.Code != http.StatusOK || !strings.Contains(whole.Body.String(), output) {
		t.Fatalf("whole call: status=%d, %d bytes", whole.Code, whole.Body.Len())
	}
	if response := get("tool-calls/other"); response.Code != http.StatusNotFound {
		t.Fatalf("an unknown call: status=%d", response.Code)
	}
}
