package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/auth"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// workData is a command's data, as it printed it.
func workData(t *testing.T, args ...string) string {
	t.Helper()
	out, code := runCLICaptured(t, args...)
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil || code != 0 {
		t.Fatalf("%v: exit %d, %s (%v)", args, code, out, err)
	}
	return string(envelope.Data)
}

// On the host, legato work list and show answer what the running Legato's API
// serves, as of its sweep; with none running, what is kept, behind.
func TestWorkListIsWhatTheAPIServes(t *testing.T) {
	db, _ := workStore(t)
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{})
	if err := engine.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if out, code := runCLICaptured(t, "work", "list"); code != 0 || !strings.Contains(out, "behind: agents") || !strings.Contains(out, "Moving (2)") || !strings.Contains(out, "  task-1 · in review: ") {
		t.Errorf("with none running: exit %d, %s", code, out)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.EnsureToken(config.ResolveDataDir(cfg))
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(nil, nil, nil, ":0")
	srv.SetAuthToken(token)
	srv.SetWorkItems(engine)
	web := httptest.NewServer(srv.Handler())
	defer web.Close()
	_, port, _ := net.SplitHostPort(web.Listener.Addr().String())
	path := os.Getenv("LEGATO_CONFIG")
	raw, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(raw, "web:\n  port: \""+port+"\"\n  tls:\n    enabled: false\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	served := func(path string) string {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return strings.TrimSpace(rec.Body.String())
	}
	for _, tc := range []struct{ args, path string }{
		{"list", "/api/work-items"}, {"list --lane moving", "/api/work-items?lane=moving"}, {"list --lane needs", "/api/work-items?lane=needs"},
	} {
		if got, want := workData(t, append([]string{"work"}, strings.Fields(tc.args+" --json")...)...), served(tc.path); got != want {
			t.Errorf("%s: %s\nwant %s", tc.args, got, want)
		}
	}
	var got, want service.WorkItemView
	_ = json.Unmarshal([]byte(workData(t, "work", "show", "task-1", "--json")), &got)
	_ = json.Unmarshal([]byte(served("/api/work-items/task-1")), &want)
	if got.TaskID != "task-1" || got.Rule != want.Rule || !got.AsOf.Equal(want.AsOf) || got.Facts == nil || len(got.Behind) != 0 {
		t.Errorf("show: %+v, want %+v", got, want)
	}
	out, code := runCLICaptured(t, "work", "list", "--lane", "moving")
	if code != 0 || strings.Contains(out, "behind") || !strings.HasPrefix(out, "As of ") || !strings.Contains(out, "Moving (2)") {
		t.Errorf("text: exit %d, %s", code, out)
	}
	if out, code := runCLICaptured(t, "work", "show", "task-1"); code != 0 || !strings.Contains(out, "State: in review (loop_open): ") {
		t.Errorf("show: exit %d, %s", code, out)
	}
	for args, want := range map[string]int{"list --lane queued": exitUsage, "list task-1": exitUsage, "show": exitUsage, "show none": exitNotFound} {
		if out, code := runCLICaptured(t, append([]string{"work"}, strings.Fields(args)...)...); code != want {
			t.Errorf("%s: exit %d, want %d: %s", args, code, want, out)
		}
	}
}

// In the sandbox an agent reads its own task in full, and another's key,
// title and state, whatever its environment says it is, or whose work.
func TestASandboxedAgentReadsNoOthersDetail(t *testing.T) {
	db, asAgent := workStore(t)
	if err := service.NewWorkEngine(db, service.WorkEngineOptions{}).Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	asAgent("lgb_own")
	t.Setenv("LEGATO_CONFIG", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LEGATO_SANDBOXED", "1")
	for _, claims := range []map[string]string{{}, {"LEGATO_TASK_ID": "task-2", "LEGATO_EXECUTION_ID": "ex-task-2-main"}} {
		for name, value := range claims {
			t.Setenv(name, value)
		}
		if got := workData(t, "work", "show", "task-2", "--json"); got != `{"key":"task-2","title":"Fix it","state":"in_review"}` {
			t.Errorf("another's: %s", got)
		}
		if got := workData(t, "work", "show", "--json"); !strings.Contains(got, `"task_id":"task-1"`) || !strings.Contains(got, `"facts":{`) {
			t.Errorf("its own: %s", got)
		}
		if got := workData(t, "work", "list", "--json"); !strings.Contains(got, `"others":[{"key":"task-2","title":"Fix it","state":"in_review"}]`) || strings.Contains(got, `"task_id":"task-2"`) {
			t.Errorf("the list: %s", got)
		}
	}
	if out, code := runCLICaptured(t, "work", "list"); code != 0 || !strings.Contains(out, "Yours: task-1 · in review") || !strings.Contains(out, "task-2 · in review [Fix it]") {
		t.Errorf("text: exit %d, %s", code, out)
	}
	if out, code := runCLICaptured(t, "work", "show", "task-2"); code != 0 || strings.TrimSpace(out) != "task-2 · in review [Fix it]" {
		t.Errorf("text: exit %d, %q", code, out)
	}
}

// What the Reeve does itself never goes to the operator as a change set,
// which would run it as theirs: not through the API, nor the legato tool.
func TestTheReevesOwnCallsAreNoChangeSet(t *testing.T) {
	t.Parallel()
	for _, call := range [][2]string{{"POST", "/api/work-items/t1/nudge"}, {"POST", "/api/work-items/t1/conditions"}, {"DELETE", "/api/work-items/t1/conditions/3"}, {"DELETE", "/api/work-items/t1/conditions?on=closed:t2"}} {
		if class, says := classifyCall(call[0], call[1], nil); class != "never" || !strings.Contains(says, "legato_api") {
			t.Errorf("%v: %s, %s", call, class, says)
		}
	}
	if class, _ := classifyCall("POST", "/api/work-items/t1/park", nil); class != "risky" {
		t.Errorf("park: %s", class)
	}
	for _, args := range [][]string{{"work", "block", "t1", "--on", "closed:t2", "--reason", "x"}, {"work", "unblock", "t1", "--id", "1"}} {
		if class, says := classifyLegatoCommand(args); class != "never" || !strings.Contains(says, "legato_api") {
			t.Errorf("%v: %s, %s", args, class, says)
		}
	}
	for _, args := range [][]string{{"work", "list", "--lane", "needs"}, {"work", "show", "t1"}} {
		if class, _ := classifyLegatoCommand(args); class != "read" {
			t.Errorf("%v: %s", args, class)
		}
	}
}
