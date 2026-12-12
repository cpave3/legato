package cli_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// settingsAPI serves the settings read routes over a real settings
// service, as internal/server does, and counts the calls that would
// write.
func settingsAPI(t *testing.T, settings *service.SettingsService) (*httptest.Server, *int) {
	t.Helper()
	writes := 0
	reply := func(w http.ResponseWriter, v any, err error) {
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/config/search", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		hits, err := settings.Search(r.Context(), r.URL.Query().Get("q"), limit)
		reply(w, map[string]any{"hits": hits}, err)
	})
	mux.HandleFunc("GET /api/config/describe", func(w http.ResponseWriter, r *http.Request) {
		d, err := settings.Describe(r.Context(), r.URL.Query().Get("ref"))
		reply(w, d, err)
	})
	mux.HandleFunc("POST /api/config/check", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Ref    string          `json:"ref"`
			Value  json.RawMessage `json:"value"`
			Action string          `json:"action"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		plan, err := settings.PlanChange(r.Context(), req.Ref, req.Value, req.Action)
		reply(w, plan, err)
	})
	mux.HandleFunc("GET /api/config/explain", func(w http.ResponseWriter, r *http.Request) {
		cfg, _ := config.LoadBytes([]byte(pinnedReviewer))
		e := service.NewSettingsExplainer(service.SettingsExplainerOptions{
			Started: func() *config.Config { return cfg },
			Selection: func(_ context.Context, repo string) (service.UsageSelection, error) {
				return service.UsageSelection{Repository: repo, Source: "pin", Profile: config.UsageProfile{Name: "Economy", Agent: "codex", Reviewer: &config.UsageProfileReviewer{Agent: "codex"}}}, nil
			},
		})
		x, err := e.Explain(r.Context(), r.URL.Query().Get("key"), r.URL.Query().Get("repo"), r.URL.Query().Get("loop"))
		reply(w, x, err)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writes++
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"code":"needs_approval"}`))
	})
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	return api, &writes
}

const pinnedReviewer = `review_passes:
  reviewer:
    agent: chimera
    model: manticore/glm-go
usage:
  profiles:
    - name: Pinned
      agent: codex
`

func settingsReeve(t *testing.T) (call func(args map[string]any) (string, bool), sets *fakeChangeSets, writes *int, s *store.Store, settings *service.SettingsService) {
	t.Helper()
	s = newTestStore(t)
	settings = service.NewSettingsService(s, func() (*config.Config, error) { return config.LoadBytes([]byte(pinnedReviewer)) })
	if err := settings.SetEntry(context.Background(), "usage.profiles", "Economy", json.RawMessage(`{"agent":"codex","reviewer":{"agent":"codex"}}`), "web"); err != nil {
		t.Fatal(err)
	}
	api, writes := settingsAPI(t, settings)
	sets = &fakeChangeSets{}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{APIBase: api.URL, HTTP: api.Client(), ChangeSets: sets}})
	call = func(args map[string]any) (string, bool) {
		res := callMCP(t, session, "settings", args)
		return mcpText(res), res.IsError
	}
	return call, sets, writes, s, settings
}

// The goal: a usage profile's reviewer found and changed in two calls.
func TestTheReeveFindsAndChangesAProfilesReviewerInTwoCalls(t *testing.T) {
	t.Parallel()
	call, sets, writes, _, _ := settingsReeve(t)
	found, isErr := call(map[string]any{"action": "search", "query": "reviewer"})
	if isErr || !strings.Contains(found, "review_passes.reviewer.agent = \"chimera\"") || !strings.Contains(found, "config.yaml line 3") || !strings.Contains(found, "usage.profiles/Economy.reviewer") {
		t.Fatalf("search:\n%s", found)
	}
	got, isErr := call(map[string]any{"action": "set", "ref": "usage.profiles/Economy.reviewer", "value": map[string]any{"agent": "chimera"}, "reason": "cheaper reviewer"})
	if isErr || len(sets.calls) != 1 || sets.calls[0].Kind != service.CallAPI || sets.calls[0].Method != "PUT" || sets.calls[0].Path != "/api/config/lists/usage.profiles/Economy" || sets.reason != "cheaper reviewer" {
		t.Fatalf("set: %s\nproposed %+v", got, sets)
	}
	if !strings.Contains(got, `-    "agent": "codex"`) || !strings.Contains(got, `+    "agent": "chimera"`) || !strings.Contains(got, "class change") {
		t.Fatalf("set should show the diff and class:\n%s", got)
	}
	if *writes != 0 {
		t.Fatalf("the tool called %d write routes itself; changes go through change sets", *writes)
	}
}

func TestTheSettingsToolRoutesEachClass(t *testing.T) {
	t.Parallel()
	call, sets, _, _, _ := settingsReeve(t)
	for _, tc := range []struct {
		args               map[string]any
		kind, method, path string
		says               string
	}{
		{map[string]any{"action": "set", "ref": "agents.reviews", "value": false}, service.CallAPI, "PUT", "/api/config/settings/agents.reviews", "class change"},
		{map[string]any{"action": "set", "ref": "agents.sandbox.enabled", "value": true}, service.CallAPI, "PUT", "/api/config/settings/agents.sandbox.enabled", "class risky"},
		{map[string]any{"action": "set", "ref": "review_passes.reviewer.agent", "value": "codex"}, service.CallConfigEdit, "", "", "config.yaml pins this"},
		{map[string]any{"action": "set", "ref": "usage.profiles/Pinned.agent", "value": "chimera"}, service.CallConfigEdit, "", "", "config.yaml pins this"},
		{map[string]any{"action": "set", "ref": "web.port", "value": "4000"}, service.CallConfigEdit, "", "", "file-only"},
		{map[string]any{"action": "reset", "ref": "agents.reviews"}, service.CallAPI, "DELETE", "/api/config/settings/agents.reviews", "reset"},
		{map[string]any{"action": "delete", "ref": "usage.profiles/Economy"}, service.CallAPI, "DELETE", "/api/config/lists/usage.profiles/Economy", "delete"},
	} {
		sets.calls = nil
		got, isErr := call(tc.args)
		if isErr || len(sets.calls) == 0 || sets.calls[0].Kind != tc.kind || sets.calls[0].Method != tc.method || sets.calls[0].Path != tc.path || !strings.Contains(got, tc.says) {
			t.Fatalf("%v: %s\nproposed %+v", tc.args, got, sets.calls)
		}
	}
}

func TestTheSettingsToolRefusesAnInvalidValueBeforeProposing(t *testing.T) {
	t.Parallel()
	call, sets, _, _, _ := settingsReeve(t)
	got, isErr := call(map[string]any{"action": "set", "ref": "icons", "value": "emoji"})
	if !isErr || !strings.Contains(got, "not proposed") || sets.calls != nil {
		t.Fatalf("result %q, proposed %+v", got, sets.calls)
	}
}

func TestTheSettingsToolExplainsWhichReviewerWins(t *testing.T) {
	t.Parallel()
	call, _, _, _, _ := settingsReeve(t)
	got, isErr := call(map[string]any{"action": "explain", "ref": "review_passes.reviewer", "repo": "cpave3/legato"})
	if isErr {
		t.Fatal(got)
	}
	profile, cfg := strings.Index(got, "[WON] The usage profile's reviewer: codex"), strings.Index(got, "[not used] review_passes.reviewer: chimera, model manticore/glm-go")
	if profile < 0 || cfg < 0 || profile > cfg {
		t.Fatalf("explain:\n%s", got)
	}
}

func TestTheSettingsToolIsTheReevesOnly(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	other := seedMCPAgent(t, s, "work-1")
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: "work-1", ExecutionID: other, Reeve: &cli.MCPReeve{}})
	if names := reeveToolNames(t, session); names["settings"] {
		t.Fatal("another session is offered the settings tool")
	}
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "settings", Arguments: map[string]any{"action": "search", "query": "x"}})
	if err == nil && !res.IsError {
		t.Fatal("another session called the settings tool")
	}
}
