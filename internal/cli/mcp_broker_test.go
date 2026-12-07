package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

func TestTheHostRunsAnAgentsToolsForItsOwnSession(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	_, token := brokerSession(t, s, "abc123")
	brokerSession(t, s, "other1")
	var builtFor []string
	ops := cli.MCPBrokerOps(func(caller cli.BrokerCaller) cli.MCPOptions {
		builtFor = append(builtFor, caller.TaskID)
		return cli.MCPOptions{Store: s, TaskID: caller.TaskID, ExecutionID: caller.ExecutionID}
	})
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: ops})

	listed, err := call(h, token, "mcp.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(listed)
	var list struct {
		Instructions string           `json:"instructions"`
		Tools        []mcpserver.Spec `json:"tools"`
	}
	_ = json.Unmarshal(raw, &list)
	names := map[string]bool{}
	for _, tool := range list.Tools {
		names[tool.Name] = true
	}
	if !names["task_context"] || !names["show_card"] || list.Instructions == "" || len(list.Tools[0].InputSchema) == 0 {
		t.Fatalf("listed = %s", raw)
	}

	got, err := call(h, token, "mcp.call", map[string]any{"name": "task_context", "arguments": map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(got)
	if !strings.Contains(string(raw), "abc123") || strings.Contains(string(raw), "other1") {
		t.Fatalf("task_context = %s", raw)
	}
	if builtFor[len(builtFor)-1] != "abc123" {
		t.Fatalf("built for %v", builtFor)
	}

	// A tool's own error reaches the model as the call's result.
	got, err = call(h, token, "mcp.call", map[string]any{"name": "add_task_note", "arguments": map[string]any{"body": ""}})
	if err != nil {
		t.Fatalf("a tool error failed the request: %v", err)
	}
	raw, _ = json.Marshal(got)
	if !strings.Contains(string(raw), `"is_error":true`) {
		t.Fatalf("add_task_note with no body = %s", raw)
	}
	if _, err := call(h, token, "mcp.call", map[string]any{"name": "no_such_tool"}); code(err) != "unknown_tool" {
		t.Fatalf("unknown tool: %v", err)
	}
}

// liveKnowledge is the knowledge configuration as the operator changes it
// in Settings while the host runs.
type liveKnowledge struct {
	mu sync.Mutex
	k  config.KnowledgeConfig
}

func (l *liveKnowledge) Effective(context.Context) (*config.Config, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cfg := config.Defaults()
	cfg.Knowledge = l.k
	return cfg, nil
}

func (l *liveKnowledge) set(k config.KnowledgeConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.k = k
}

// knowledgeHost is the host broker with a real knowledge service over a
// temporary vault, whose settings the test changes as it goes.
type knowledgeHost struct {
	s        *store.Store
	h        broker.Handler
	vault    string
	settings *liveKnowledge
}

func newKnowledgeHost(t *testing.T) *knowledgeHost {
	t.Helper()
	s := newTestStore(t)
	seedColumns(t, s)
	vault := filepath.Join(t.TempDir(), "Team Vault")
	if err := os.Mkdir(vault, 0o755); err != nil {
		t.Fatal(err)
	}
	settings := &liveKnowledge{}
	knowledge := service.NewKnowledgeService(s, settings, service.KnowledgeOptions{DataDir: t.TempDir(), InstanceID: "inst-1"})
	ops := cli.MCPBrokerOps(func(caller cli.BrokerCaller) cli.MCPOptions {
		return cli.MCPOptions{Store: s, Knowledge: knowledge}
	})
	return &knowledgeHost{s: s, h: cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: ops}), vault: vault, settings: settings}
}

// configure sets the whole vault as the knowledge base.
func (k *knowledgeHost) configure() {
	k.settings.set(config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: k.vault}})
}

// agent starts an agent on a task as Legato does: its session (of
// sessionKind), its execution (of execKind, in workDir) and its broker
// token, which is all the host knows the caller by.
func (k *knowledgeHost) agent(t *testing.T, taskID, sessionKind, execKind, workDir string, parent *string) (execID, token string) {
	t.Helper()
	ctx := context.Background()
	seedTask(t, k.s, taskID, "Doing")
	if err := k.s.InsertAgentSession(ctx, store.AgentSession{TaskID: taskID, TmuxSession: "legato-" + taskID, AgentKind: sessionKind, Status: "running", ParentTaskID: parent}); err != nil {
		t.Fatal(err)
	}
	session, err := k.s.GetAgentSessionByTaskID(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	execID = "exec-" + taskID
	if err := k.s.CreateExecution(ctx, store.Execution{ID: execID, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning,
		TaskID: taskID, ExecutionTaskID: taskID, TaskTitle: "Test " + taskID, AgentSessionID: &session.ID,
		AgentKind: execKind, WorkingDir: workDir, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	token = "lgb_token_for_" + taskID
	if err := k.s.SetExecutionBrokerToken(ctx, execID, service.HashBrokerToken(token)); err != nil {
		t.Fatal(err)
	}
	return execID, token
}

func (k *knowledgeHost) listed(t *testing.T, token string) map[string]bool {
	t.Helper()
	got, err := call(k.h, token, "mcp.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	var list struct {
		Tools []mcpserver.Spec `json:"tools"`
	}
	_ = json.Unmarshal(raw, &list)
	names := map[string]bool{}
	for _, tool := range list.Tools {
		names[tool.Name] = true
	}
	return names
}

// knowledgeResult is what an mcp.call answered.
type knowledgeResult struct {
	Text    string         `json:"text"`
	Data    map[string]any `json:"data"`
	IsError bool           `json:"is_error"`
}

func (k *knowledgeHost) call(t *testing.T, token, tool string, arguments map[string]any) knowledgeResult {
	t.Helper()
	got, err := call(k.h, token, "mcp.call", map[string]any{"name": tool, "arguments": arguments})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	raw, _ := json.Marshal(got)
	var out knowledgeResult
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// knowledgeToolNames are the knowledge base's tools, listed together.
var knowledgeToolNames = []string{"knowledge_create", "knowledge_read", "knowledge_search", "knowledge_edit", "knowledge_append"}

// listsKnowledge says whether names has every knowledge tool (want true)
// or none (want false).
func listsKnowledge(names map[string]bool, want bool) bool {
	for _, tool := range knowledgeToolNames {
		if names[tool] != want {
			return false
		}
	}
	return true
}

func TestKnowledgeToolsAreListedFromTheLiveConfiguration(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)

	names := k.listed(t, token)
	if !listsKnowledge(names, false) || !names["add_task_note"] {
		t.Fatalf("with no knowledge base: %v", names)
	}
	if _, err := call(k.h, token, "mcp.call", map[string]any{"name": "knowledge_read", "arguments": map[string]any{"path": "x"}}); code(err) != "unknown_tool" {
		t.Fatalf("knowledge_read with no knowledge base: %v", err)
	}

	// Saved after the host started: the next list honours it.
	k.configure()
	names = k.listed(t, token)
	if !listsKnowledge(names, true) {
		t.Fatalf("with a knowledge base: %v", names)
	}

	k.settings.set(config.KnowledgeConfig{})
	if names := k.listed(t, token); !listsKnowledge(names, false) {
		t.Fatalf("after the knowledge base was turned off: %v", names)
	}
}

func TestKnowledgeToolsWithTheRootMissingAreListedAndSayItIsUnavailable(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	k.settings.set(config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: k.vault, Folder: "Missing"}})

	names := k.listed(t, token)
	if !listsKnowledge(names, true) {
		t.Fatalf("with the root missing: %v", names)
	}
	for tool, arguments := range map[string]map[string]any{
		"knowledge_create": {"title": "Deploys", "body": "How we deploy."},
		"knowledge_read":   {"path": "general/Deploys"},
		"knowledge_search": {"query": "deploys"},
		"knowledge_edit":   {"path": "general/Deploys", "version": "sha256:00", "body": "x"},
		"knowledge_append": {"path": "general/Deploys", "text": "x"},
	} {
		got := k.call(t, token, tool, arguments)
		if !got.IsError || !strings.HasPrefix(got.Text, "knowledge_unavailable: ") {
			t.Fatalf("%s with the root missing = %+v", tool, got)
		}
	}
}

// The page names the caller's own session, which its token gives: the
// execution's agent tool and the repository of the job clone it works in.
func TestAnAgentsKnowledgePageNamesItsOwnSession(t *testing.T) {
	k := newKnowledgeHost(t)
	k.configure()
	ctx := context.Background()
	clone := filepath.Join(t.TempDir(), "clone")
	execID, token := k.agent(t, "abc123", "codex", "claude-code", clone, nil)
	brokerSession(t, k.s, "other1")
	if _, err := k.s.CreateJobClone(ctx, store.JobClone{ExecutionID: execID, TaskID: "abc123", Repo: "owner/name", Path: clone, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := k.s.SetCodeContext(ctx, "abc123", &store.CodeContext{Repo: "other/repo"}); err != nil {
		t.Fatal(err)
	}
	received := make(chan ipc.Message, 8)
	server := newTestIPCServer(t, filepath.Join(ipc.SocketDir(), "legato-knowledge-test.sock"), func(msg ipc.Message) { received <- msg })
	defer server.Close()

	got := k.call(t, token, "knowledge_create", map[string]any{"title": "Deploys", "body": "How we deploy.", "folder": "ops", "tags": []string{"deploy"}})
	if got.IsError {
		t.Fatalf("knowledge_create = %+v", got)
	}
	content, err := os.ReadFile(filepath.Join(k.vault, "ops", "Deploys.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"    task: abc123\n", "    execution: " + execID + "\n", "    agent_tool: claude-code\n", "    repo: owner/name\n", "  - deploy\n"} {
		if !strings.Contains(string(content), "created_by:\n") || !strings.Contains(string(content), want) {
			t.Fatalf("the page lacks %q:\n%s", want, content)
		}
	}
	version, _ := got.Data["version"].(string)
	if got.Data["path"] != "ops/Deploys.md" || !strings.HasPrefix(version, "sha256:") ||
		got.Data["url"] != "obsidian://open?vault=Team%20Vault&file=ops%2FDeploys" {
		t.Fatalf("data = %v", got.Data)
	}
	if got.Text != "Created ops/Deploys.md (version "+version+"). Open in Obsidian: obsidian://open?vault=Team%20Vault&file=ops%2FDeploys" {
		t.Fatalf("text = %q", got.Text)
	}

	var write struct {
		TaskID      string `db:"task_id"`
		ExecutionID string `db:"execution_id"`
		AgentTool   string `db:"agent_tool"`
		Repo        string `db:"repo"`
		InstanceID  string `db:"instance_id"`
	}
	if err := k.s.DB().GetContext(ctx, &write, `SELECT task_id, execution_id, agent_tool, repo, instance_id FROM knowledge_writes`); err != nil {
		t.Fatal(err)
	}
	if write.TaskID != "abc123" || write.ExecutionID != execID || write.AgentTool != "claude-code" || write.Repo != "owner/name" || write.InstanceID != "inst-1" {
		t.Fatalf("write = %+v", write)
	}

	deadline := time.After(3 * time.Second)
	for {
		select {
		case msg := <-received:
			if msg.Type != "knowledge_changed" {
				continue
			}
			if msg.TaskID != "abc123" {
				t.Fatalf("knowledge_changed for %q", msg.TaskID)
			}
			return
		case <-deadline:
			t.Fatal("running Legato instances were not told of the page")
		}
	}
}

// Without an agent tool on its execution or a clone at its directory, a
// page names the session's agent tool and the task's repository; a swarm
// worker with neither of its own names its swarm parent's.
func TestAnAgentsKnowledgePageFallsBackToItsSessionAndTask(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	k.configure()
	ctx := context.Background()
	_, token := k.agent(t, "solo01", "codex", "", t.TempDir(), nil)
	if err := k.s.SetCodeContext(ctx, "solo01", &store.CodeContext{Repo: "acme/app"}); err != nil {
		t.Fatal(err)
	}
	parent := "parent1"
	seedTask(t, k.s, parent, "Doing")
	if err := k.s.SetCodeContext(ctx, parent, &store.CodeContext{Repo: "acme/swarm"}); err != nil {
		t.Fatal(err)
	}
	_, workerToken := k.agent(t, "st-0123456789", "chimera", "", t.TempDir(), &parent)

	for token, want := range map[string][]string{
		token:       {"    task: solo01\n", "    agent_tool: codex\n", "    repo: acme/app\n"},
		workerToken: {"    task: st-0123456789\n", "    agent_tool: chimera\n", "    repo: acme/swarm\n"},
	} {
		got := k.call(t, token, "knowledge_create", map[string]any{"title": "Page " + want[0][10:16], "body": "x"})
		if got.IsError {
			t.Fatalf("knowledge_create = %+v", got)
		}
		content, err := os.ReadFile(filepath.Join(k.vault, filepath.FromSlash(got.Data["path"].(string))))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range want {
			if !strings.Contains(string(content), line) {
				t.Fatalf("the page lacks %q:\n%s", line, content)
			}
		}
	}
}

func TestAnAgentReadsAKnowledgePageBack(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	k.configure()
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	created := k.call(t, token, "knowledge_create", map[string]any{"title": "Deploys", "body": "How we deploy.\n", "tags": []string{"ops"}})
	if created.IsError {
		t.Fatalf("knowledge_create = %+v", created)
	}
	version := created.Data["version"].(string)

	got := k.call(t, token, "knowledge_read", map[string]any{"path": "GENERAL/deploys"})
	if got.IsError {
		t.Fatalf("knowledge_read = %+v", got)
	}
	if got.Text != "general/Deploys.md\nversion: "+version+"\n\nHow we deploy.\n\nLinks:\n(none)\nBacklinks:\n(none)" {
		t.Fatalf("text = %q", got.Text)
	}
	frontmatter, _ := got.Data["frontmatter"].(map[string]any)
	legato, _ := frontmatter["legato"].(map[string]any)
	if got.Data["path"] != "general/Deploys.md" || got.Data["version"] != version || got.Data["title"] != "Deploys" ||
		got.Data["body"] != "How we deploy.\n" || legato["created_by"] == nil || fmt.Sprint(got.Data["tags"]) != "[ops]" {
		t.Fatalf("data = %v", got.Data)
	}

	missing := k.call(t, token, "knowledge_read", map[string]any{"path": "general/Nothing"})
	if !missing.IsError || !strings.HasPrefix(missing.Text, "page_not_found: ") || !strings.Contains(missing.Text, "\npath: general/Nothing") || strings.Contains(missing.Text, "version:") {
		t.Fatalf("a missing page = %q", missing.Text)
	}
	exists := k.call(t, token, "knowledge_create", map[string]any{"title": "deploys", "body": "Again."})
	if !exists.IsError || !strings.HasPrefix(exists.Text, "page_exists: ") ||
		!strings.Contains(exists.Text, "\npath: general/Deploys.md\nversion: "+version) {
		t.Fatalf("a page that exists = %q", exists.Text)
	}
}

// knowledge_read gives a page's links, resolved or not, and the links to
// it, in its text and its data.
func TestAnAgentReadsAKnowledgePagesLinksAndBacklinks(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	k.configure()
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	for _, page := range []map[string]any{
		{"title": "Deploys", "body": "See [[Rollback#Steps|how]] and [[Nowhere]]."},
		{"title": "Rollback", "body": "Back to [[Deploys]]."},
	} {
		if created := k.call(t, token, "knowledge_create", page); created.IsError {
			t.Fatalf("knowledge_create = %+v", created)
		}
	}
	deploys := k.call(t, token, "knowledge_read", map[string]any{"path": "general/Deploys"})
	links, _ := deploys.Data["links"].([]any)
	if len(links) != 2 {
		t.Fatalf("links = %v", deploys.Data["links"])
	}
	first, second := links[0].(map[string]any), links[1].(map[string]any)
	if first["kind"] != "wikilink" || first["raw"] != "[[Rollback#Steps|how]]" || first["target"] != "Rollback" || first["subpath"] != "Steps" ||
		first["display"] != "how" || first["path"] != "general/Rollback.md" || first["resolved"] != true || first["line"] == nil {
		t.Fatalf("the first link = %v", first)
	}
	if path, ok := second["path"]; !ok || path != nil || second["resolved"] != false {
		t.Fatalf("an unresolved link = %v", second)
	}
	if deploys.Data["backlinks_total"] != float64(1) || deploys.Data["backlinks_truncated"] != false {
		t.Fatalf("data = %v", deploys.Data)
	}
	back, _ := deploys.Data["backlinks"].([]any)
	if len(back) != 1 || back[0].(map[string]any)["path"] != "general/Rollback.md" || back[0].(map[string]any)["raw"] != "[[Deploys]]" {
		t.Fatalf("backlinks = %v", deploys.Data["backlinks"])
	}
	line, backLine := int(first["line"].(float64)), int(back[0].(map[string]any)["line"].(float64))
	if !strings.HasSuffix(deploys.Text, fmt.Sprintf("\n\nLinks:\n- [[Rollback#Steps|how]] (line %d) → general/Rollback.md\n- [[Nowhere]] (line %d) → unresolved\nBacklinks:\n- general/Rollback.md:%d", line, line, backLine)) {
		t.Fatalf("text = %q", deploys.Text)
	}
}

// Past 200 backlinks, the text and the data say how many were left out.
func TestKnowledgeReadSaysHowManyBacklinksItLeftOut(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	k.configure()
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	for _, page := range []map[string]any{
		{"title": "Hub", "body": "hub"},
		{"title": "Many", "body": strings.Repeat("[[Hub]]\n", 203)},
	} {
		if created := k.call(t, token, "knowledge_create", page); created.IsError {
			t.Fatalf("knowledge_create = %+v", created)
		}
	}
	hub := k.call(t, token, "knowledge_read", map[string]any{"path": "general/Hub"})
	back, _ := hub.Data["backlinks"].([]any)
	if len(back) != 200 || hub.Data["backlinks_total"] != float64(203) || hub.Data["backlinks_truncated"] != true {
		t.Fatalf("%d backlinks, data %v %v", len(back), hub.Data["backlinks_total"], hub.Data["backlinks_truncated"])
	}
	if !strings.HasSuffix(hub.Text, "\n… and 3 more") || strings.Count(hub.Text, "\n- general/Many.md:") != 200 {
		t.Fatalf("text ends %q", hub.Text[len(hub.Text)-80:])
	}
}

func TestKnowledgeToolsRefuseAnEmptyInputNamingIt(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	k.configure()
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	for tool, c := range map[string]struct {
		arguments map[string]any
		field     string
	}{
		"knowledge_create": {map[string]any{"title": " ", "body": "x"}, "title"},
		"knowledge_read":   {map[string]any{"path": ""}, "path"},
		"knowledge_edit":   {map[string]any{"path": "general/x", "version": " ", "body": "x"}, "version"},
		"knowledge_append": {map[string]any{"path": "general/x", "text": "\n"}, "text"},
	} {
		got := k.call(t, token, tool, c.arguments)
		if !got.IsError || !strings.HasPrefix(got.Text, "invalid_input: ") || !strings.HasSuffix(got.Text, "\nfield: "+c.field) {
			t.Fatalf("%s = %q", tool, got.Text)
		}
	}
	if entries, _ := os.ReadDir(k.vault); len(entries) != 0 {
		t.Fatalf("the vault holds %v", entries)
	}
}

func TestABlindSessionIsNotOfferedTheKnowledgeTools(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	k.configure()
	execID, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	if err := k.s.SetExecutionBlind(context.Background(), execID); err != nil {
		t.Fatal(err)
	}
	if names := k.listed(t, token); !listsKnowledge(names, false) {
		t.Fatalf("a blind session is offered %v", names)
	}
	named := map[string]bool{}
	for _, name := range cli.MCPToolNames() {
		named[name] = true
	}
	if !listsKnowledge(named, true) {
		t.Fatalf("MCPToolNames = %v", cli.MCPToolNames())
	}
}

// An agent edits a page at the version it read and appends to it; an edit
// at a version that is no longer the page's is refused with the page now,
// and running Legatos are told of each write.
func TestAnAgentEditsAndAppendsToAKnowledgePage(t *testing.T) {
	k := newKnowledgeHost(t)
	k.configure()
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	received := make(chan ipc.Message, 8)
	server := newTestIPCServer(t, filepath.Join(ipc.SocketDir(), "legato-knowledge-edit-test.sock"), func(msg ipc.Message) { received <- msg })
	defer server.Close()
	created := k.call(t, token, "knowledge_create", map[string]any{"title": "Deploys", "body": "Old.\n", "tags": []string{"ops"}})
	if created.IsError {
		t.Fatalf("knowledge_create = %+v", created)
	}
	read := created.Data["version"].(string)
	url := "obsidian://open?vault=Team%20Vault&file=general%2FDeploys"

	edited := k.call(t, token, "knowledge_edit", map[string]any{"path": "general/deploys", "version": read, "body": "New.\n", "tags": []string{"release"}})
	version, _ := edited.Data["version"].(string)
	if edited.IsError || edited.Text != "Updated general/Deploys.md (version "+version+"). Open in Obsidian: "+url ||
		edited.Data["path"] != "general/Deploys.md" || edited.Data["url"] != url || version == read {
		t.Fatalf("knowledge_edit = %+v", edited)
	}
	appended := k.call(t, token, "knowledge_append", map[string]any{"path": "general/Deploys.md", "text": "Shipped."})
	version, _ = appended.Data["version"].(string)
	if appended.IsError || appended.Text != "Appended to general/Deploys.md (version "+version+"). Open in Obsidian: "+url ||
		appended.Data["path"] != "general/Deploys.md" || appended.Data["url"] != url {
		t.Fatalf("knowledge_append = %+v", appended)
	}
	content, err := os.ReadFile(filepath.Join(k.vault, "general", "Deploys.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "  - release\n") || !strings.Contains(string(content), "\n\nNew.\n\n## ") || !strings.HasSuffix(string(content), " · abc123\n\nShipped.\n") {
		t.Fatalf("the page:\n%s", content)
	}

	stale := k.call(t, token, "knowledge_edit", map[string]any{"path": "general/Deploys", "version": read, "body": "Mine."})
	body := strings.SplitN(string(content), "---\n\n", 2)[1]
	if !stale.IsError || stale.Text != "version_conflict: the page changed since you read it\npath: general/Deploys.md\nversion: "+version+"\n\nCurrent body:\n"+body {
		t.Fatalf("a stale edit = %q", stale.Text)
	}
	missing := k.call(t, token, "knowledge_append", map[string]any{"path": "general/Nothing", "text": "x"})
	if !missing.IsError || !strings.HasPrefix(missing.Text, "page_not_found: ") {
		t.Fatalf("an append to a missing page = %q", missing.Text)
	}

	told := 0
	deadline := time.After(3 * time.Second)
	for told < 3 {
		select {
		case msg := <-received:
			if msg.Type == "knowledge_changed" && msg.TaskID == "abc123" {
				told++
			}
		case <-deadline:
			t.Fatalf("running Legatos were told of %d writes, want 3", told)
		}
	}
}

func TestAnAgentSearchesTheKnowledgeBase(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	k.configure()
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	created := k.call(t, token, "knowledge_create", map[string]any{"title": "Deploys", "folder": "ops", "body": "We roll back with the switch.", "tags": []string{"ops", "release"}})
	if created.IsError {
		t.Fatalf("knowledge_create = %+v", created)
	}
	k.call(t, token, "knowledge_create", map[string]any{"title": "Lunch", "folder": "ops", "body": "Nothing to see."})
	version := created.Data["version"].(string)

	got := k.call(t, token, "knowledge_search", map[string]any{"query": "rolling", "folder": "ops", "tags": []string{"release"}, "limit": 5})
	if got.IsError {
		t.Fatalf("knowledge_search = %+v", got)
	}
	var updated string
	if results, _ := got.Data["results"].([]any); len(results) == 1 {
		updated, _ = results[0].(map[string]any)["updated"].(string)
	}
	want := "1. ops/Deploys.md — Deploys\n   tags: ops, release · updated " + updated + " · version " + version + "\n   We **roll** back with the switch."
	if updated == "" || got.Text != want {
		t.Fatalf("text = %q\nwant %q", got.Text, want)
	}
	if got.Data["count"] != float64(1) {
		t.Fatalf("data = %v", got.Data)
	}
	result := got.Data["results"].([]any)[0].(map[string]any)
	if result["path"] != "ops/Deploys.md" || result["title"] != "Deploys" || result["version"] != version ||
		result["conflicted"] != false || fmt.Sprint(result["tags"]) != "[ops release]" || result["snippet"] != "We **roll** back with the switch." {
		t.Fatalf("result = %v", result)
	}

	// A query left out lists by the filters alone; two results are a blank line apart.
	all := k.call(t, token, "knowledge_search", map[string]any{"folder": "ops"})
	if all.IsError || all.Data["count"] != float64(2) || strings.Count(all.Text, "\n\n") != 1 || !strings.HasPrefix(strings.Split(all.Text, "\n\n")[1], "2. ") {
		t.Fatalf("knowledge_search with no query = %+v", all)
	}
	none := k.call(t, token, "knowledge_search", map[string]any{"query": "zebra"})
	if none.IsError || none.Text != "No pages match." || none.Data["count"] != float64(0) {
		t.Fatalf("knowledge_search with no match = %+v", none)
	}
	if results, ok := none.Data["results"].([]any); !ok || len(results) != 0 {
		t.Fatalf("no results = %v", none.Data)
	}
	bad := k.call(t, token, "knowledge_search", map[string]any{"query": "x", "folder": "../up"})
	if !bad.IsError || !strings.HasPrefix(bad.Text, "invalid_path: ") {
		t.Fatalf("a folder out of the root = %+v", bad)
	}
}

// instructions is what the host's mcp.list gives the agent's server as its
// instructions.
func (k *knowledgeHost) instructions(t *testing.T, token string) string {
	t.Helper()
	got, err := call(k.h, token, "mcp.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	var list struct {
		Instructions string `json:"instructions"`
	}
	_ = json.Unmarshal(raw, &list)
	return list.Instructions
}

// The server's instructions tell an agent to use the knowledge base exactly
// when it is offered the tools: configured, live, and never to a blind
// session.
func TestTheKnowledgeGuidanceFollowsTheKnowledgeTools(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)

	if got := k.instructions(t, token); strings.Contains(got, "Knowledge") || strings.Contains(got, "knowledge_") {
		t.Fatalf("with no knowledge base the instructions mention it: %q", got)
	}

	k.configure()
	if got := k.instructions(t, token); strings.Count(got, cli.KnowledgeGuidance) != 1 {
		t.Fatalf("with a knowledge base the instructions hold the guidance %d times: %q", strings.Count(got, cli.KnowledgeGuidance), got)
	}

	blindExec, blindToken := k.agent(t, "blind1", "claude-code", "claude-code", "", nil)
	if err := k.s.SetExecutionBlind(context.Background(), blindExec); err != nil {
		t.Fatal(err)
	}
	if got := k.instructions(t, blindToken); strings.Contains(got, "knowledge_") {
		t.Fatalf("a blind session's instructions mention the knowledge base: %q", got)
	}

	k.settings.set(config.KnowledgeConfig{})
	if got := k.instructions(t, token); strings.Contains(got, "knowledge_") {
		t.Fatalf("after the knowledge base was turned off: %q", got)
	}
}

// What a spawn adds to a launch prompt is the guidance alone, read from the
// live configuration: never a page of the knowledge base.
func TestKnowledgeGuidanceForALaunchPromptIsLiveAndHoldsNoPage(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	vault := t.TempDir()
	if err := os.WriteFile(filepath.Join(vault, "Deploys.md"), []byte("# Deploys\n\nThe staging password is hunter2.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := &liveKnowledge{}
	knowledge := service.NewKnowledgeService(s, settings, service.KnowledgeOptions{DataDir: t.TempDir()})
	ctx := context.Background()

	if got := cli.KnowledgeGuidanceFor(ctx, knowledge); got != "" {
		t.Fatalf("with no knowledge base: %q", got)
	}
	settings.set(config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: vault}})
	if got := cli.KnowledgeGuidanceFor(ctx, knowledge); got != cli.KnowledgeGuidance {
		t.Fatalf("with a knowledge base: %q", got)
	}
}
