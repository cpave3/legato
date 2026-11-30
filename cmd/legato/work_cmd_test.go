package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/github"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// workStore is a store the command opens, with two cards, their agents (and
// the first's reviewer) linked to them.
func workStore(t *testing.T) (*store.Store, func(token string) (socket string)) {
	t.Helper()
	cfg, db := reviewPassStore(t)
	for _, name := range []string{"LEGATO_TASK_ID", "LEGATO_EXECUTION_ID", "LEGATO_BROKER_SOCKET", "LEGATO_BROKER_TOKEN", "LEGATO_SANDBOXED"} {
		t.Setenv(name, "")
	}
	reviewedTask(t, db, "task-1", store.SlotMain, "lgb_own")
	reviewedTask(t, db, "task-1", service.SlotReviewer, "lgb_reviewer")
	reviewedTask(t, db, "task-2", store.SlotMain, "lgb_other")
	if _, err := db.SaveRepositoryPreset(context.Background(), store.RepositoryPreset{Name: "widget", Repo: "acme/widget"}); err != nil {
		t.Fatal(err)
	}
	asked := workGitHub
	workGitHub = func(*config.Config) (service.GitHubClient, error) { return nil, errors.New("no GitHub in a test") }
	t.Cleanup(func() { workGitHub = asked })
	service.NewWorkLinks(db, nil).SweepNow(context.Background())
	return db, func(token string) string {
		t.Helper()
		work := newWorkConditions(cfg, db, nil, nil)
		host := startBrokerHost(context.Background(), db, shortDir(t), brokerHostOptions{Deps: hostBrokerDeps(cfg, db, nil, nil, nil, nil, nil, nil, work)})
		t.Cleanup(host.Stop)
		t.Setenv("LEGATO_BROKER_SOCKET", host.SocketPath())
		t.Setenv("LEGATO_BROKER_TOKEN", token)
		return host.SocketPath()
	}
}

func declaredOn(t *testing.T, db *store.Store, card string) []string {
	t.Helper()
	rows, err := db.ListWorkConditions(context.Background(), []string{card})
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, row := range rows {
		out = append(out, row.Source+" "+row.Predicate+":"+row.Target)
	}
	return out
}

// workPulls is a GitHub with one pull request, which takes a while to say so.
type workPulls struct {
	service.GitHubClient
	takes time.Duration
}

func (g workPulls) ReadPulls(_, _ string, numbers []int) ([]github.Pull, error) {
	time.Sleep(g.takes)
	if numbers[0] != 12 {
		return nil, &github.APIError{Kind: github.ErrorNotFound}
	}
	return []github.Pull{{Number: 12, State: "OPEN"}}, nil
}

// What is declared is read from GitHub as it is, however slowly GitHub
// answers; and of the repositories that are configured.
func TestWhatIsDeclaredIsReadFromGitHub(t *testing.T) {
	db, asAgent := workStore(t)
	slow := workPulls{takes: broker.Timeout + 500*time.Millisecond}
	workGitHub = func(*config.Config) (service.GitHubClient, error) { return slow, nil }
	asAgent("lgb_own")
	if out, code := runCLICaptured(t, "work", "block", "--on", "merged:acme/widget#12", "--reason", "x", "--json"); code != exitOK {
		t.Errorf("exit %d, %s", code, out)
	}
	if rows, err := db.PRStatuses(context.Background(), "acme/widget", []int{12}); err != nil || rows[12].State != "open" {
		t.Errorf("kept %+v, %v", rows, err)
	}
	slow.takes = 0
	if out, code := runCLICaptured(t, "work", "block", "--on", "merged:acme/widget#13", "--reason", "x", "--json"); code != exitUsage || !strings.Contains(out, "condition_invalid") {
		t.Errorf("one that is not there: exit %d, %s", code, out)
	}
	if opts := workOptions(&config.Config{Repositories: []config.RepositoryConfig{{Repo: "acme/gadget"}, {Name: "a folder"}}}, db, nil); len(opts.Repositories) != 1 || opts.Repositories[0] != "acme/gadget" || opts.OwnRepo != releaseRepo {
		t.Errorf("options %+v", opts)
	}
}

// On the host the operator declares on any card, reads what stands and clears
// it, an agent's too.
func TestTheOperatorBlocksAndUnblocksACard(t *testing.T) {
	db, _ := workStore(t)
	told := make(chan ipc.Message, 8)
	if err := os.MkdirAll(ipc.SocketDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	server, err := ipc.NewServer(filepath.Join(ipc.SocketDir(), "legato-work-test.sock"), func(m ipc.Message) { told <- m })
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	out, code := runCLICaptured(t, "work", "block", "task-1", "--on", "merged:acme/widget#12", "--reason", "its schema first", "--json")
	var envelope struct {
		OK      bool                      `json:"ok"`
		Command string                    `json:"command"`
		Data    service.DeclaredCondition `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil || code != 0 {
		t.Fatalf("exit %d, %s (%v)", code, out, err)
	}
	if c := envelope.Data; !envelope.OK || envelope.Command != "work.block" || c.ID != 1 || c.TaskID != "task-1" || c.Predicate != "merged" || c.Target != "acme/widget#12" ||
		c.Label != "#12 to merge" || c.Source != "operator" || c.DeclaredBy != "operator" || c.Reason != "its schema first" || c.CreatedAt == "" {
		t.Fatalf("declared %s", out)
	}
	// The process that computes hears of it.
	select {
	case m := <-told:
		if m.Type != ipcWorkConditionsChanged || !strings.Contains(m.Content, `"task_ids":["task-1"]`) {
			t.Errorf("told %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Error("nobody was told")
	}
	if _, _, err := db.DeclareWorkCondition(context.Background(), store.WorkConditionRow{TaskID: "task-1", Predicate: "closed", Target: "task-2", Source: "agent", DeclaredBy: "ex-1", Reason: "its API"}, 20, nil); err != nil {
		t.Fatal(err)
	}
	out, code = runCLICaptured(t, "work", "conditions", "task-1")
	if code != 0 || !strings.Contains(out, "2\tclosed:task-2\ttask-2 to close\tagent\tits API") {
		t.Errorf("conditions: exit %d, %q", code, out)
	}
	if out, code = runCLICaptured(t, "work", "conditions", "task-1", "--json"); code != 0 || !strings.Contains(out, `"data":{"conditions":[{"id":1,`) {
		t.Errorf("conditions: exit %d, %s", code, out)
	}
	if out, code = runCLICaptured(t, "work", "unblock", "task-1", "--id", "2", "--json"); code != 0 || !strings.Contains(out, `"data":{"card":"task-1","id":2}`) {
		t.Errorf("unblock: exit %d, %s", code, out)
	}
	if out, code = runCLICaptured(t, "work", "unblock", "task-1", "--on", "merged:acme/widget#12"); code != 0 || len(declaredOn(t, db, "task-1")) != 0 {
		t.Errorf("unblock: exit %d, %s", code, out)
	}
}

// A refusal has its code and exit code, in a session as on the host.
func TestWorkRefusals(t *testing.T) {
	db, asAgent := workStore(t)
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{})
	if _, err := engine.DeclareCondition(context.Background(), service.WorkCaller{Kind: "operator", Name: "operator"}, "task-2", "closed:task-1", "x"); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(context.Background(), store.Task{ID: "done-1", Title: "Done", Status: "Done"}); err != nil {
		t.Fatal(err)
	}
	for _, where := range []string{"host", "session"} {
		if where == "session" {
			asAgent("lgb_own")
		}
		for _, tc := range []struct {
			args []string
			exit int
			code string
		}{
			{[]string{"block", "task-1", "--on", "closed:task-2", "--reason", "x"}, exitInternal, "condition_cycle"},
			{[]string{"block", "task-1", "--on", "closed:done-1", "--reason", "x"}, exitInternal, "condition_met"},
			{[]string{"block", "task-1", "--on", "tea:now", "--reason", "x"}, exitUsage, "condition_invalid"},
			{[]string{"block", "task-1", "--on", "closed:task-2"}, exitUsage, "missing_argument"},
			{[]string{"block", "task-1", "--reason", "x"}, exitUsage, "missing_argument"},
			{[]string{"block", "task-1", "task-2", "--on", "closed:task-2", "--reason", "x"}, exitUsage, "unexpected_argument"},
			{[]string{"unblock", "task-1"}, exitUsage, "missing_argument"},
			{[]string{"unblock", "task-1", "--id", "one"}, exitUsage, "invalid_flag_value"},
			{[]string{"unblock", "task-1", "--id", "9"}, exitNotFound, "not_found"},
			{[]string{"block", "nope", "--on", "closed:task-2", "--reason", "x"}, exitNotFound, "not_found"},
		} {
			out, code := runCLICaptured(t, append(append([]string{"work"}, tc.args...), "--json")...)
			if code != tc.exit || !strings.Contains(out, `"code":"`+tc.code+`"`) || !strings.Contains(out, `"ok":false`) {
				t.Errorf("%s %v: exit %d, %s, want %d %s", where, tc.args, code, out, tc.exit, tc.code)
			}
		}
	}
	t.Setenv("LEGATO_BROKER_SOCKET", "")
	if out, code := runCLICaptured(t, "work", "conditions"); code != exitUsage {
		t.Errorf("the operator names no card: exit %d, %s", code, out)
	}
}

// In a session the command is the agent of the execution, by its broker
// token or, with no broker to ask, its environment: its own card alone,
// whatever it names, and a reviewer not even that.
func TestAnAgentBlocksOnlyItsOwnCard(t *testing.T) {
	db, asAgent := workStore(t)
	block := func(want int, args ...string) {
		t.Helper()
		out, code := runCLICaptured(t, append([]string{"work", "block", "--on", "merged:acme/widget#12", "--reason", "its schema first", "--json"}, args...)...)
		if code != want || (want == exitForbidden && !strings.Contains(out, `"forbidden"`)) {
			t.Errorf("%v: exit %d, %s, want %d", args, code, out, want)
		}
	}
	for _, where := range []string{"broker", "store"} {
		asAgent("lgb_own")
		if where == "store" {
			t.Setenv("LEGATO_BROKER_SOCKET", "")
			t.Setenv("LEGATO_TASK_ID", "task-1")
			t.Setenv("LEGATO_EXECUTION_ID", "ex-task-1-main")
		}
		block(exitForbidden, "task-2")
		if got := declaredOn(t, db, "task-2"); len(got) != 0 {
			t.Fatalf("%s: an agent declared on another's card: %v", where, got)
		}
		for _, flag := range []string{"--execution-id", "--as"} {
			block(exitUsage, "task-2", flag, "ex-task-2-main")
		}
		block(exitOK)
		if got := declaredOn(t, db, "task-1"); len(got) != 1 || got[0] != "agent merged:acme/widget#12" {
			t.Fatalf("%s: %v", where, got)
		}
		if out, code := runCLICaptured(t, "work", "conditions", "task-2", "--json"); code != exitForbidden {
			t.Errorf("%s: reads another's: exit %d, %s", where, code, out)
		}
		if out, code := runCLICaptured(t, "work", "unblock", "--on", "merged:acme/widget#12", "--json"); code != 0 || len(declaredOn(t, db, "task-1")) != 0 {
			t.Errorf("%s: clears its own: exit %d, %s", where, code, out)
		}
		if where == "store" {
			t.Setenv("LEGATO_EXECUTION_ID", "ex-task-1-reviewer")
		} else {
			t.Setenv("LEGATO_BROKER_TOKEN", "lgb_reviewer")
		}
		block(exitForbidden)
		// A session with no execution is nobody, never the operator.
		if where == "store" {
			t.Setenv("LEGATO_EXECUTION_ID", "")
			block(exitForbidden, "task-1")
		}
	}
}

// A sandboxed session reads neither configuration nor store, and a host too
// old to know the command says so.
func TestWorkInTheSandboxAsksTheHostOnly(t *testing.T) {
	db, asAgent := workStore(t)
	asAgent("lgb_own")
	unloadableConfig(t)
	t.Setenv("LEGATO_CONFIG", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LEGATO_SANDBOXED", "1")
	if out, code := runCLICaptured(t, "work", "block", "--on", "closed:task-2", "--reason", "its API", "--json"); code != 0 || len(declaredOn(t, db, "task-1")) != 1 {
		t.Errorf("exit %d, %s", code, out)
	}
	t.Setenv("LEGATO_CONFIG", "scratch.yaml")
	if out, code := runCLICaptured(t, "work", "unblock", "--id", "1", "--json"); code != exitEnvironment || !strings.Contains(out, "scratch_instance_in_sandbox") {
		t.Errorf("a scratch instance: exit %d, %s", code, out)
	}
	t.Setenv("LEGATO_CONFIG", "")
	old, err := broker.Listen(shortDir(t)+"/b.sock", func(context.Context, broker.Request) (any, error) {
		return nil, &broker.Error{Code: "unknown_op", Message: "no such operation: work.block"}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = old.Close() })
	t.Setenv("LEGATO_BROKER_SOCKET", old.Path())
	if out, code := runCLICaptured(t, "work", "block", "--on", "closed:task-2", "--reason", "its API", "--json"); code != exitEnvironment || !strings.Contains(out, `"host_too_old"`) {
		t.Errorf("an older host: exit %d, %s", code, out)
	}
}

// review-pass answer --replied --blocked-by has the steward declare the card
// of the check's pull request, from the session that authors the loop, and a
// refusal answers nothing.
func TestReviewPassAnswerDeclaresWhatACheckIsBlockedBy(t *testing.T) {
	db, asAgent := workStore(t)
	ctx := context.Background()
	if err := db.CreateTask(ctx, store.Task{ID: "task-3", Title: "Fix it", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.OpenReviewLoop(ctx, store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerHandoff, HostTask: "task-3", HandoffID: "h", MainInstanceID: "m",
		Repo: "acme/widget", AgentAuthor: true}, PRs: []store.ReviewLoopPR{{Number: 7}}}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertHandoffReviewItem(ctx, store.HandoffReviewItem{ID: "f-1", TaskID: "task-3", Kind: "check", Repo: "acme/widget", PR: 7, Version: 1, CreatedAt: "now"}); err != nil {
		t.Fatal(err)
	}
	reviewedTask(t, db, "task-3", store.SlotMain, "lgb_author")
	reviewedTask(t, db, "task-3", service.SlotReviewer, "lgb_its_reviewer")
	if err := db.ApplyWorkLinks(ctx, []store.WorkLink{{Kind: store.WorkLinkPR, ThreadID: "acme/widget#7", TaskID: "task-3", Via: "branch"}}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	answer := func(args ...string) (string, int) {
		return runCLICaptured(t, append([]string{"review-pass", "answer", "f-1", "--note", "it needs #12's schema", "--json"}, args...)...)
	}
	asAgent("lgb_author")
	if out, code := answer("--fixed", "--blocked-by", "merged:acme/widget#12"); code != exitUsage || !strings.Contains(out, "--replied") {
		t.Errorf("--fixed: exit %d, %s", code, out)
	}
	for _, where := range []string{"broker", "store"} {
		if where == "store" {
			t.Setenv("LEGATO_BROKER_SOCKET", "")
			t.Setenv("LEGATO_TASK_ID", "task-3")
			t.Setenv("LEGATO_EXECUTION_ID", "ex-task-3-main")
		}
		if out, code := answer("--replied", "--blocked-by", "closed:task-2"); code != exitUsage || !strings.Contains(out, "condition_invalid") || answerOf(t, db, "task-3").Answer != "" {
			t.Errorf("%s: closed: exit %d, %s", where, code, out)
		}
	}
	asAgent("lgb_its_reviewer")
	if out, code := answer("--replied", "--blocked-by", "merged:acme/widget#12"); code != exitForbidden {
		t.Errorf("the reviewer: exit %d, %s", code, out)
	}
	asAgent("lgb_author")
	out, code := answer("--replied", "--blocked-by", "merged:acme/widget#12")
	if code != 0 || !strings.Contains(out, `"blocked_by":{"id":1,"task_id":"task-3"`) || !strings.Contains(out, `"source":"steward"`) {
		t.Errorf("exit %d, %s", code, out)
	}
	if item := answerOf(t, db, "task-3"); item.Answer != "replied" || item.AnswerNote != "it needs #12's schema" {
		t.Errorf("answered %+v", item)
	}
	if got := declaredOn(t, db, "task-3"); len(got) != 1 || got[0] != "steward merged:acme/widget#12" {
		t.Errorf("declared %v", got)
	}
}
