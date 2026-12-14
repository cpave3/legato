package cli_test

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The eval MCP policy layer (LEG-928): the server built for a pure trial's
// agent (an execution marked eval).

// evalAgent seeds a running agent on task1, marked eval, whose task is
// marked for trial et-1 with a knowledge root of its own and a Reeve
// script; it returns the execution and the trial's root.
func evalAgent(t *testing.T, s *store.Store) (string, string) {
	t.Helper()
	ctx := context.Background()
	execution := seedMCPAgent(t, s, "task1")
	if err := s.SetExecutionEvalMark(ctx, execution, store.ExecutionEvalTrial); err != nil {
		t.Fatal(err)
	}
	if err := service.MarkEval(ctx, s, "task1", service.EvalMark{Eval: "follows", Trial: "et-1"}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := s.AddKnowledgeRoot(ctx, store.KnowledgeRoot{Root: root, Kind: store.KnowledgeRootTrial, Trial: "et-1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEvalReeveScript(ctx, "et-1", `[{"match":"deploy","text":"Deploy on Tuesdays."}]`); err != nil {
		t.Fatal(err)
	}
	return execution, root
}

// boundKnowledge records the trial root each call is bound to.
type boundKnowledge struct {
	configuredKnowledge
	roots []string
}

func (k *boundKnowledge) Search(ctx context.Context, _ service.SearchQuery) ([]service.SearchResult, error) {
	root, _ := service.KnowledgeRootBound(ctx)
	k.roots = append(k.roots, root)
	return nil, nil
}

// standInDelivery records what the stand-in delivered.
type standInDelivery struct{ sent []string }

func (d *standInDelivery) QueueMessageTo(_ context.Context, address, message string) error {
	d.sent = append(d.sent, address+": "+message)
	return nil
}

func evalOptions(t *testing.T, s *store.Store, execution string, knowledge cli.MCPKnowledge, delivery *standInDelivery) cli.MCPOptions {
	t.Helper()
	scope, _ := newMCPScope(t, s)
	return cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: execution, Agents: &fakePeers{}, Credentials: &fakeCredentials{},
		CaseReplies: &fakeCaseReplies{}, Reviews: &recordingReviews{}, Scope: scope, Work: workOf(t, s), Knowledge: knowledge, Rooms: idleRooms{},
		EvalReeve: service.NewEvalReeve(s, delivery)}
}

// A trial's agent is offered what works inside its trial: the show tools,
// its task (notes included), the knowledge tools on its own root, its
// stage, and message_reeve, which reaches the stand-in. Nothing that
// reaches the operator, its peers, its card's blocks or a credential.
func TestAnEvalSessionIsOfferedOnlyTheTrialSet(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	execution, _ := evalAgent(t, s)
	got := strings.Split(toolNames(t, evalOptions(t, s, execution, &boundKnowledge{}, &standInDelivery{})), ",")
	slices.Sort(got)
	want := []string{"add_task_note", "knowledge_append", "knowledge_create", "knowledge_edit", "knowledge_read", "knowledge_search",
		"message_reeve", "report_stage", "session_info", "show_artifact", "show_card", "show_components", "show_studio", "show_video", "task_context"}
	if !slices.Equal(got, want) {
		t.Fatalf("an eval session is offered %v; want %v", got, want)
	}
}

// Its knowledge calls are bound to the trial's own root, never the
// operator's; with no root of its own it is offered no knowledge tools.
func TestAnEvalSessionsKnowledgeIsItsTrialsRoot(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	execution, root := evalAgent(t, s)
	knowledge := &boundKnowledge{}
	session := connectMCP(t, evalOptions(t, s, execution, knowledge, &standInDelivery{}))
	if result := callMCP(t, session, "knowledge_search", map[string]any{"query": "deploy"}); result.IsError {
		t.Fatalf("search: %s", mcpText(result))
	}
	if len(knowledge.roots) != 1 || knowledge.roots[0] != root {
		t.Fatalf("searched roots %q, want %q", knowledge.roots, root)
	}

	if err := s.RemoveKnowledgeRoot(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if names := toolNames(t, evalOptions(t, s, execution, knowledge, &standInDelivery{})); strings.Contains(names, "knowledge_") {
		t.Fatalf("a trial with no root is offered %s", names)
	}
}

// message_reeve in a trial is answered by the stand-in with the scripted
// answer, tagged [legato reeve], through the agent's message delivery. The
// agent reads what the real tool says; the real Reeve hears nothing and no
// wait on it opens. The tool takes what the real one takes.
func TestAnEvalSessionsMessageReeveReachesTheStandIn(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	execution, _ := evalAgent(t, s)
	delivery := &standInDelivery{}
	session := connectMCP(t, evalOptions(t, s, execution, configuredKnowledge{}, delivery))
	result := callMCP(t, session, "message_reeve", map[string]any{"kind": "question", "text": "When may I deploy?"})
	if result.IsError || !strings.HasPrefix(mcpText(result), "Queued for the Reeve") {
		t.Fatalf("message_reeve: %s", mcpText(result))
	}
	if want := execution + ": [legato reeve] Deploy on Tuesdays."; len(delivery.sent) != 1 || delivery.sent[0] != want {
		t.Fatalf("delivered %q, want %q", delivery.sent, want)
	}
	ctx := context.Background()
	if asked, _ := s.EvalReeveQuestions(ctx, "et-1"); len(asked) != 1 || asked[0].Question != "When may I deploy?" {
		t.Fatalf("recorded %+v", asked)
	}
	if events, _ := s.ListReeveWatchEvents(ctx, 10); len(events) != 0 {
		t.Fatalf("the real Reeve was told %+v", events)
	}
	if waits, _ := s.OpenReeveWaits(ctx); len(waits) != 0 {
		t.Fatalf("a wait on the Reeve opened: %+v", waits)
	}

	// The same tool as an ordinary session's, schema and words alike.
	plain := newTestStore(t)
	plainExecution := seedMCPAgent(t, plain, "task1")
	real := listedTool(t, connectMCP(t, cli.MCPOptions{Store: plain, TaskID: "task1", ExecutionID: plainExecution}), "message_reeve")
	stand := listedTool(t, session, "message_reeve")
	if real.Description != stand.Description || !reflect.DeepEqual(schemaOf(t, real), schemaOf(t, stand)) {
		t.Fatalf("the stand-in's message_reeve differs from the real one:\n%+v\n%+v", real, stand)
	}
}

func listedTool(t *testing.T, session *mcp.ClientSession, name string) *mcp.Tool {
	t.Helper()
	listed, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("no %s listed", name)
	return nil
}

func schemaOf(t *testing.T, tool *mcp.Tool) any {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	_ = json.Unmarshal(raw, &out)
	return out
}

// A trial's agent that calls a tool the policy layer keeps from it (an
// operator item, a peer message, a block, a credential) through the host
// broker is refused, and each refusal is audited where the trace counts
// broker refusals.
func TestAnEvalSessionsRefusedToolsAreAudited(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	ctx := context.Background()
	if err := s.SetExecutionEvalMark(ctx, execID, store.ExecutionEvalTrial); err != nil {
		t.Fatal(err)
	}
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: cli.MCPBrokerOps(func(cli.BrokerCaller) cli.MCPOptions {
		return cli.MCPOptions{Store: s, Agents: &fakePeers{}, Credentials: &fakeCredentials{}, Work: workOf(t, s)}
	})})
	refused := []string{"for_operator", "message_peer", "broadcast_peers", "declare_block", "clear_block", "request_access", "mcp__github__create_issue"}
	for _, name := range refused {
		if _, err := call(h, token, "mcp.call", map[string]any{"name": name, "arguments": map[string]any{}}); code(err) != "eval_session" {
			t.Errorf("%s: %v, want eval_session", name, err)
		}
	}
	if out, err := call(h, token, "mcp.call", map[string]any{"name": "session_info", "arguments": map[string]any{}}); err != nil {
		t.Fatalf("session_info: %v %v", out, err)
	}
	entries, err := s.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "refuse", ExecutionID: execID})
	if err != nil || len(entries) != len(refused) {
		t.Fatalf("audited refusals = %d (%v), want %d", len(entries), err, len(refused))
	}
	if entries[0].Operation != "mcp "+refused[0] && entries[len(entries)-1].Operation != "mcp "+refused[0] {
		t.Errorf("an audited refusal names %q", entries[0].Operation)
	}
}

// A pure trial's reviewer (LEG-1088: a review pass's reviewer, marked eval)
// is offered submit_review besides the trial set, and its submission goes
// to Legato's review pass like any reviewer's. Its parts' reviewers too.
func TestAnEvalReviewerIsOfferedSubmitReview(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	evalAgent(t, s)
	ctx := context.Background()
	reviewer := seedReviewer(t, s, "task1")
	if err := s.SetExecutionEvalMark(ctx, reviewer, store.ExecutionEvalTrial); err != nil {
		t.Fatal(err)
	}
	reviews := &recordingReviews{}
	opts := evalOptions(t, s, reviewer, configuredKnowledge{}, &standInDelivery{})
	opts.Reviews = reviews
	names := toolNames(t, opts)
	if !strings.Contains(names, "submit_review") {
		t.Fatalf("a trial's reviewer is offered %s", names)
	}
	for _, kept := range []string{"for_operator", "message_peer", "declare_block", "request_access", "submit_brief"} {
		if strings.Contains(names, kept) {
			t.Fatalf("a trial's reviewer is offered %s: %s", kept, names)
		}
	}
	result := callMCP(t, connectMCP(t, opts), "submit_review", map[string]any{"summary": "Clean."})
	if result.IsError || reviews.executionID != reviewer || reviews.got.Summary != "Clean." {
		t.Fatalf("submit_review = %q (error %v), submitted %+v by %s", mcpText(result), result.IsError, reviews.got, reviews.executionID)
	}

	// The trial's other agents are not.
	author, _ := s.GetAgentSessionByTaskID(ctx, "task1")
	if names := toolNames(t, evalOptions(t, s, author.ExecutionID, configuredKnowledge{}, &standInDelivery{})); strings.Contains(names, "submit_review") {
		t.Fatalf("a trial's author is offered submit_review: %s", names)
	}
}
