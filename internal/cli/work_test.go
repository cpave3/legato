package cli_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// workOf is the state engine on s, with its agents linked to their cards.
func workOf(t *testing.T, s *store.Store) *service.WorkEngine {
	t.Helper()
	service.NewWorkLinks(s, nil).SweepNow(context.Background())
	return service.NewWorkEngine(s, service.WorkEngineOptions{})
}

// knowsRepository has Legato work in a repository: an agent names pull
// requests of no other.
func knowsRepository(t *testing.T, s *store.Store, repo string) {
	t.Helper()
	if _, err := s.SaveRepositoryPreset(context.Background(), store.RepositoryPreset{Name: repo, Repo: repo}); err != nil {
		t.Fatal(err)
	}
}

// standing is what was declared of a card and stands, as predicate:target.
func standing(t *testing.T, s *store.Store, card string) string {
	t.Helper()
	rows, err := s.ListWorkConditions(context.Background(), []string{card})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, row := range rows {
		out = append(out, row.Source+" "+row.Predicate+":"+row.Target)
	}
	return strings.Join(out, ", ")
}

// A session declares and clears on its own card over the broker, named or
// not, as the agent its token names; another's card, an unknown token's and a
// reviewer's are refused.
func TestASessionDeclaresOnItsOwnCardOverTheBroker(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	seedColumns(t, s)
	execution := seedMCPAgent(t, s, "task1")
	reviewer := seedReviewer(t, s, "task1")
	seedTask(t, s, "task2", "Doing")
	for id, token := range map[string]string{execution: "lgb_own", reviewer: "lgb_reviewer"} {
		if err := s.SetExecutionBrokerToken(ctx, id, service.HashBrokerToken(token)); err != nil {
			t.Fatal(err)
		}
	}
	knowsRepository(t, s, "acme/widget")
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: cli.WorkBrokerOps(workOf(t, s))})
	declare := map[string]any{"card": "task2", "on": "merged:acme/widget#12", "reason": "its schema first"}
	for token, want := range map[string]string{"lgb_own": "forbidden", "lgb_reviewer": "forbidden", "lgb_nobody": "unauthorized"} {
		if _, err := call(h, token, "work.block", declare); code(err) != want {
			t.Errorf("%s on another's card: %v, want %s", token, err, want)
		}
	}
	declare["card"] = "task1"
	if _, err := call(h, "lgb_reviewer", "work.block", declare); code(err) != "forbidden" || !strings.Contains(err.Error(), "reviewer slot") {
		t.Errorf("the reviewer: %v", err)
	}
	if got := standing(t, s, "task1") + standing(t, s, "task2"); got != "" {
		t.Fatalf("declared %s", got)
	}

	declared, err := call(h, "lgb_own", "work.block", map[string]any{"on": "merged:acme/widget#12", "reason": "its schema first"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(declared)
	var c service.DeclaredCondition
	if json.Unmarshal(raw, &c) != nil || c.ID == 0 || c.TaskID != "task1" || c.Source != "agent" || c.DeclaredBy != execution || c.Target != "acme/widget#12" || c.Reason != "its schema first" {
		t.Fatalf("declared %s", raw)
	}
	if _, err := call(h, "lgb_own", "work.block", map[string]any{"on": "closed:task2", "reason": "its API"}); err != nil {
		t.Fatal(err)
	}
	listed, err := call(h, "lgb_own", "work.conditions", map[string]any{})
	raw, _ = json.Marshal(listed)
	if err != nil || !strings.Contains(string(raw), `{"conditions":[{"id":1,`) || !strings.Contains(string(raw), `"id":2`) {
		t.Errorf("conditions %s, %v", raw, err)
	}
	if _, err := call(h, "lgb_own", "work.conditions", map[string]any{"card": "task2"}); code(err) != "forbidden" {
		t.Errorf("another's conditions: %v", err)
	}
	if _, err := call(h, "lgb_own", "work.unblock", map[string]any{"on": "merged:acme/widget#12"}); err != nil {
		t.Fatal(err)
	}
	if _, err := call(h, "lgb_own", "work.unblock", map[string]any{"card": "task1", "id": 2}); err != nil {
		t.Fatal(err)
	}
	if got := standing(t, s, "task1"); got != "" {
		t.Errorf("%s stands", got)
	}
}

// Each refusal reaches the caller by its code, with what it says.
func TestWorkRefusalsHaveCodes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	seedColumns(t, s)
	execution := seedMCPAgent(t, s, "task1")
	seedTask(t, s, "task2", "Doing")
	seedTask(t, s, "done1", "Done")
	if err := s.SetExecutionBrokerToken(ctx, execution, service.HashBrokerToken("lgb_own")); err != nil {
		t.Fatal(err)
	}
	work := workOf(t, s)
	if _, err := work.DeclareCondition(ctx, service.OperatorCaller(), "task2", "closed:task1", "its API"); err != nil {
		t.Fatal(err)
	}
	byOperator, err := work.DeclareCondition(ctx, service.OperatorCaller(), "task1", "merged:acme/widget#9", "its schema")
	if err != nil {
		t.Fatal(err)
	}
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: cli.WorkBrokerOps(work)})
	for _, tc := range []struct {
		op         string
		args       map[string]any
		code, says string
	}{
		{"work.block", map[string]any{"on": "tea:now", "reason": "x"}, "condition_invalid", "tea:now"},
		{"work.block", map[string]any{"on": "closed:task2"}, "condition_invalid", "reason"},
		{"work.block", map[string]any{"on": "closed:done1", "reason": "x"}, "condition_met", "done1"},
		{"work.block", map[string]any{"on": "closed:task2", "reason": "x"}, "condition_cycle", "task2 waits for task1 to close"},
		{"work.block", map[string]any{"card": "nope", "on": "closed:task2", "reason": "x"}, "not_found", "nope"},
		{"work.unblock", map[string]any{"on": "closed:task2"}, "not_found", "closed:task2"},
		{"work.unblock", map[string]any{"id": 99}, "not_found", "99"},
		{"work.unblock", map[string]any{"id": byOperator.ID}, "forbidden", "operator"},
		{"work.unblock", map[string]any{}, "condition_invalid", "on or id"},
		{"work.unblock", map[string]any{"on": "closed:task2", "id": 1}, "condition_invalid", "on or id"},
	} {
		if _, err := call(h, "lgb_own", tc.op, tc.args); code(err) != tc.code || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s %v: %v (%s), want %s saying %q", tc.op, tc.args, err, code(err), tc.code, tc.says)
		}
	}
}

// An agent's tools declare and clear on its own card alone: they take no
// task, and a reviewer and a briefer are refused.
func TestDeclareBlockIsOfTheAgentsOwnCard(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execution := seedMCPAgent(t, s, "task1")
	looking := map[string]string{"reviewer slot": seedReviewer(t, s, "task1"), "briefer slot": seedBriefer(t, s, "task1")}
	seedTask(t, s, "task2", "Doing")
	knowsRepository(t, s, "acme/widget")
	opts := cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: execution, Work: workOf(t, s)}
	session := connectMCP(t, opts)

	result := callMCP(t, session, "declare_block", map[string]any{"on": "merged:acme/widget#12", "reason": "its schema first"})
	if result.IsError || !strings.Contains(mcpText(result), "#12 to merge") {
		t.Fatalf("declare_block: %s", mcpText(result))
	}
	if got := standing(t, s, "task1"); got != "agent merged:acme/widget#12" {
		t.Fatalf("stands: %s", got)
	}
	for _, name := range []string{"task", "task_id", "card"} {
		result := callMCP(t, session, "declare_block", map[string]any{name: "task2", "on": "merged:acme/widget#13", "reason": "x"})
		if !result.IsError || standing(t, s, "task2") != "" {
			t.Errorf("%s: %s", name, mcpText(result))
		}
	}
	for says, execution := range looking {
		opts.ExecutionID = execution
		session := connectMCP(t, opts)
		for tool, args := range map[string]map[string]any{
			"declare_block": {"on": "closed:task2", "reason": "x"}, "clear_block": {"on": "merged:acme/widget#12"},
		} {
			if result := callMCP(t, session, tool, args); !result.IsError || !strings.Contains(mcpText(result), says) {
				t.Errorf("%s as %s: %s", tool, says, mcpText(result))
			}
		}
	}
	if got := standing(t, s, "task1"); got != "agent merged:acme/widget#12" {
		t.Fatalf("stands: %s", got)
	}
	if result := callMCP(t, session, "clear_block", map[string]any{"on": "merged:acme/widget#12"}); result.IsError || standing(t, s, "task1") != "" {
		t.Errorf("clear_block: %s", mcpText(result))
	}
	if !strings.Contains(cli.MCPGuidance, "declare_block") || !strings.Contains(cli.MCPGuidance, "never a guess") {
		t.Error("the guidance does not say when to declare")
	}
}

// Over the broker an agent reads its own work item in full, a reviewer's
// too, and of every other the key, title and state alone, whatever it asks or
// says it is; the Reeve, by its own token, reads what the API serves.
func TestASessionReadsWorkOverTheBroker(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	seedColumns(t, s)
	execution := seedMCPAgent(t, s, "task1")
	reviewer := seedReviewer(t, s, "task1")
	seedMCPAgent(t, s, "task2")
	reeve, reeveExecution := seedReeve(t, s)
	for id, token := range map[string]string{execution: "lgb_own", reviewer: "lgb_reviewer", reeveExecution: "lgb_reeve"} {
		if err := s.SetExecutionBrokerToken(ctx, id, service.HashBrokerToken(token)); err != nil {
			t.Fatal(err)
		}
	}
	work := workOf(t, s)
	if err := work.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: cli.WorkBrokerOps(work)})
	read := func(token, op string, args map[string]any) string {
		t.Helper()
		out, err := call(h, token, op, args)
		if err != nil {
			t.Fatalf("%s %v: %v", op, args, err)
		}
		raw, _ := json.Marshal(out)
		return string(raw)
	}
	other := read("lgb_own", "work.show", map[string]any{"card": "task2"})
	var fields map[string]string
	if json.Unmarshal([]byte(other), &fields) != nil || len(fields) != 3 || fields["key"] != "task2" || fields["title"] == "" || fields["state"] == "" {
		t.Errorf("another's: %s", other)
	}
	for _, args := range []map[string]any{{"card": "task2", "by": "reeve"}, {"card": "task2", "kind": "operator", "caller": map[string]string{"Kind": "reeve"}}} {
		if got := read("lgb_own", "work.show", args); got != other {
			t.Errorf("%v: %s", args, got)
		}
	}
	if _, err := call(h, "lgb_own", "work.show", map[string]any{"card": "task2", "execution_id": reeveExecution}); code(err) != "forbidden" {
		t.Errorf("as the Reeve's execution: %v", err)
	}
	for _, token := range []string{"lgb_own", "lgb_reviewer"} {
		if own := read(token, "work.show", map[string]any{}); !strings.Contains(own, `"facts":{`) || !strings.Contains(own, `"task_id":"task1"`) {
			t.Errorf("%s: its own: %s", token, own)
		}
		list := read(token, "work.list", map[string]any{})
		if !strings.Contains(list, `"own":{"task_id":"task1"`) || !strings.Contains(list, `"others":[`+other+`]`) {
			t.Errorf("%s: the list: %s", token, list)
		}
	}
	view, _ := work.View(ctx)
	raw, _ := json.Marshal(view)
	if got := read("lgb_reeve", "work.list", map[string]any{}); got != string(raw) {
		t.Errorf("the Reeve's list %s, want %s", got, raw)
	}
	if got := read("lgb_reeve", "work.show", map[string]any{"card": "task2"}); !strings.Contains(got, `"facts":{`) {
		t.Errorf("the Reeve's item: %s", got)
	}
	if _, err := call(h, "lgb_own", "work.list", map[string]any{"lane": "queued"}); code(err) != "lane_invalid" {
		t.Errorf("a lane there is not: %v", err)
	}
	if _, err := call(h, "lgb_own", "work.show", map[string]any{"card": "none"}); code(err) != "not_found" {
		t.Errorf("none: %v", err)
	}

	// What the Reeve declares and clears is its own.
	if _, err := call(h, "lgb_reeve", "work.block", map[string]any{"card": "task2", "on": "closed:task1", "reason": "its API"}); err != nil {
		t.Fatal(err)
	}
	if got := standing(t, s, "task2"); got != "reeve closed:task1" {
		t.Errorf("stands: %s", got)
	}
	if rows, _ := s.ListWorkConditions(ctx, []string{"task2"}); rows[0].DeclaredBy != reeve {
		t.Errorf("declared by %s, want %s", rows[0].DeclaredBy, reeve)
	}
	if _, err := call(h, "lgb_reeve", "work.unblock", map[string]any{"card": "task2", "on": "closed:task1"}); err != nil || standing(t, s, "task2") != "" {
		t.Errorf("clearing: %v", err)
	}
}

// work_items answers what the API serves, to the Reeve alone, which has no
// card to declare on.
func TestTheReeveReadsWorkItems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	seedColumns(t, s)
	agent := seedMCPAgent(t, s, "task1")
	reeve, execution := seedReeve(t, s)
	work := workOf(t, s)
	if err := work.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	opts := cli.MCPOptions{Store: s, TaskID: reeve, ExecutionID: execution, Work: work, Reeve: &cli.MCPReeve{}}
	session := connectMCP(t, opts)
	if names := reeveToolNames(t, session); !names["work_items"] || names["declare_block"] || names["clear_block"] {
		t.Errorf("the Reeve's tools: %v", names)
	}
	view, err := work.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	none, _ := view.InLane("needs")
	for args, want := range map[string]service.WorkView{`{}`: view, `{"lane":"moving"}`: view, `{"lane":"needs"}`: none} {
		var in map[string]any
		_ = json.Unmarshal([]byte(args), &in)
		raw, _ := json.Marshal(want)
		if result := callMCP(t, session, "work_items", in); result.IsError || mcpText(result) != string(raw) {
			t.Errorf("%s: %s, want %s", args, mcpText(result), raw)
		}
	}
	if result := callMCP(t, session, "work_items", map[string]any{"task": "task1"}); result.IsError || !strings.Contains(mcpText(result), `"facts":{`) || !strings.Contains(mcpText(result), `"as_of":`) {
		t.Errorf("one: %s", mcpText(result))
	}
	opts.TaskID, opts.ExecutionID = "task1", agent
	if names := reeveToolNames(t, connectMCP(t, opts)); names["work_items"] || !names["declare_block"] {
		t.Errorf("an agent's tools: %v", names)
	}
}
