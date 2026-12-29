package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// Claude Code's bridge is told which messages are the operator's own, since
// those alone may be typed into a stopped session (LEG-1122). What the Reeve
// sends in a change set comes by the same route with the same token, and is not
// theirs; nor is a text with one of Legato's tags.
func TestOnlyTheOperatorsOwnMessagesAreMarkedAsTheirs(t *testing.T) {
	t.Parallel()
	posted := make(chan map[string]any, 8)
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"id": "task-1", "cwd": "/work"}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		posted <- body
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(bridge.Close)
	db := storetest.New(t)
	ctx := context.Background()
	for id, kind := range map[string]string{"task-1": "claude-code", "task-2": "chimera"} {
		if err := db.CreateTask(ctx, store.Task{ID: id, Title: id, Status: "Doing", CreatedAt: "2026-12-24T00:00:00Z", UpdatedAt: "2026-12-24T00:00:00Z"}); err != nil {
			t.Fatal(err)
		}
		if err := db.InsertAgentSession(ctx, store.AgentSession{TaskID: id, TmuxSession: "legato-" + id, AgentKind: kind, Status: "running"}); err != nil {
			t.Fatal(err)
		}
		if err := db.UpdateChimeraDiscovery(ctx, id, id, bridge.URL); err != nil {
			t.Fatal(err)
		}
	}
	s := New(nil, service.NewAgentService(db, nil, t.TempDir()), nil, "")
	client := &wsClient{ctx: ctx, sendFn: func(m WSMessage) {
		if m.Type == MsgError {
			t.Errorf("answered %+v", m)
		}
	}}
	ws := func(task, content string, queue bool) func() {
		return func() {
			s.handleWSMessage(client, WSMessage{Type: MsgAgentMessage, AgentID: task, Content: content, Queue: queue})
		}
	}
	http := func(header string) func() {
		return func() {
			req := httptest.NewRequest("POST", "/api/agents/task-1/chimera/send", strings.NewReader(`{"content": "go on"}`))
			req.SetPathValue("task_id", "task-1")
			if header != "" {
				req.Header.Set(header, "1")
			}
			rec := httptest.NewRecorder()
			s.chimeraSendHandler()(rec, req)
			if rec.Code != 202 {
				t.Errorf("send = %d %s", rec.Code, rec.Body)
			}
		}
	}

	for _, tt := range []struct {
		name string
		send func()
		want bool
	}{
		{"typed in the chat", ws("task-1", "go on", false), true},
		{"queued in the chat", ws("task-1", "go on", true), true},
		{"dictated to the glasses", http(""), true},
		{"sent by a change set", http(ChangeSetHeader), false},
		{"tagged by Legato", ws("task-1", "[legato peer x] go on", true), false},
		{"to a Chimera agent", ws("task-2", "go on", true), false},
	} {
		tt.send()
		body := <-posted
		if _, marked := body["operator"]; marked != tt.want {
			t.Errorf("%s: posted %v, want operator = %v", tt.name, body, tt.want)
		}
	}
}
