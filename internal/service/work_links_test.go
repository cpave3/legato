package service

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// linkFixture is a store with the threads a test makes, and its links.
type linkFixture struct {
	t     *testing.T
	db    *store.Store
	links *WorkLinks
	now   time.Time
	// children counts the child runs made.
	children int
}

func newLinkFixture(t *testing.T) *linkFixture {
	t.Helper()
	f := &linkFixture{t: t, db: storetest.New(t), now: time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)}
	f.links = NewWorkLinks(f.db, []string{"legato-author"})
	f.links.Now = func() time.Time { return f.now }
	return f
}

func (f *linkFixture) ok(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *linkFixture) exec(query string, args ...any) {
	f.t.Helper()
	_, err := f.db.DB().Exec(query, args...)
	f.ok(err)
}

func (f *linkFixture) task(ids ...string) {
	f.t.Helper()
	for _, id := range ids {
		createTask(f.t, f.db, id)
	}
}

func (f *linkFixture) ephemeral(title string) string {
	f.t.Helper()
	id, err := f.db.CreateEphemeralTask(context.Background(), title)
	f.ok(err)
	return id
}

// run makes a run with its own task, own-<id>, as the workflow service does.
func (f *linkFixture) run(id, related, parent string) {
	f.t.Helper()
	ctx := context.Background()
	f.ok(f.db.CreateTask(ctx, store.Task{ID: "own-" + id, Title: "Flow", Description: "Workflow run " + id, Status: "Backlog",
		CreatedAt: "2024-01-01T00:00:00Z", UpdatedAt: "2024-01-01T00:00:00Z"}))
	f.runOn(id, "own-"+id, related, parent)
}

func (f *linkFixture) runOn(id, task, related, parent string) {
	f.t.Helper()
	run := activityRun(id, task, related)
	if parent == "" {
		f.ok(f.db.CreateWorkflowRun(context.Background(), run, activitySteps(id)))
		return
	}
	f.children++
	run.ParentRunID, run.ParentStepPath, run.ParentAttempt = parent, "work", f.children
	_, _, err := f.db.CreateChildWorkflowRun(context.Background(), run, activitySteps(id))
	f.ok(err)
}

// attempt is a step of a run whose agent worked on task; n orders them.
func (f *linkFixture) attempt(run, task string, n int) {
	f.t.Helper()
	f.exec(`INSERT INTO workflow_step_attempts (id, run_id, path, step_id, attempt_number, executor_type, task_id, status, started_at)
		VALUES (?, ?, 'work', 'work', ?, 'agent.run', ?, 'succeeded', ?)`, fmt.Sprintf("wa-%s-%d", run, n), run, n, task, fmt.Sprintf("2026-11-30 05:00:%02d", n))
}

// loop opens a run's loop on pull requests of acme/widget, each with its
// layer's author.
func (f *linkFixture) loop(rec store.ReviewLoop, layers ...store.ReviewLoopPR) string {
	f.t.Helper()
	if rec.OwnerKind == "" {
		rec.OwnerKind = store.ReviewLoopOwnerRun
	}
	if rec.Repo == "" {
		rec.Repo = "Acme/Widget"
	}
	rec.StepPath, rec.AttemptID = "open", "a-"+rec.RunID
	rec.AgentAuthor = rec.AuthorTask != ""
	l, _, err := f.db.OpenReviewLoop(context.Background(), store.ReviewLoopOpen{Loop: rec, PRs: layers})
	f.ok(err)
	return l.ID
}

func (f *linkFixture) agent(e store.Execution) {
	f.t.Helper()
	if e.Kind == "" {
		e.Kind = store.ExecutionInteractive
	}
	e.Status, e.StartedAt = store.ExecutionRunning, f.now
	f.ok(f.db.CreateExecution(context.Background(), e))
}

func (f *linkFixture) track(task, branch string, number int) {
	f.t.Helper()
	ctx := context.Background()
	_, err := f.db.TrackTaskBranches(ctx, task, []store.BranchRef{{Repo: "acme/widget", Branch: branch}}, BranchSourceAgent)
	f.ok(err)
	f.ok(f.db.SetTaskBranchPR(ctx, task, "acme/widget", branch, &store.PRMeta{Repo: "acme/widget", Branch: branch, PRNumber: number, State: "OPEN"}))
}

func (f *linkFixture) sweep() int {
	f.t.Helper()
	n, err := f.links.Sweep(context.Background())
	f.ok(err)
	return n
}

func (f *linkFixture) relink(scope WorkScope) int {
	f.t.Helper()
	n, err := f.links.Relink(context.Background(), scope)
	f.ok(err)
	return n
}

func (f *linkFixture) wantLink(kind, id, task, via string) {
	f.t.Helper()
	link, err := f.db.GetWorkLink(context.Background(), kind, id)
	if err != nil {
		f.t.Fatalf("link of %s %s: %v", kind, id, err)
	}
	if link.TaskID != task || link.Via != via {
		f.t.Errorf("%s %s belongs to %q by %q, want %q by %q", kind, id, link.TaskID, link.Via, task, via)
	}
}

func (f *linkFixture) wantUntied(want ...string) {
	f.t.Helper()
	untied, err := f.links.Untied(context.Background())
	f.ok(err)
	got := []string{}
	for _, u := range untied {
		got = append(got, u.Kind+" "+u.ThreadID)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		f.t.Errorf("not tied to any work: %v, want %v", got, want)
	}
}

func TestEachThreadBelongsToTheWorkItemItsRuleNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		make      func(f *linkFixture)
		kind, id  string
		task, via string
	}{
		{"a run to the card it is related to", func(f *linkFixture) {
			f.task("card", "other")
			f.run("wr-1", "card", "")
			f.attempt("wr-1", "other", 1)
		}, "run", "wr-1", "card", WorkViaRelatedTask},
		{"a run to its task when that is a card", func(f *linkFixture) {
			f.task("card", "other")
			f.runOn("wr-1", "card", "", "")
			f.attempt("wr-1", "other", 1)
		}, "run", "wr-1", "card", WorkViaTask},
		{"a run to the card its newest step worked on", func(f *linkFixture) {
			f.task("first", "card")
			f.run("wr-1", "", "")
			f.attempt("wr-1", "first", 1)
			f.attempt("wr-1", "card", 2)
		}, "run", "wr-1", "card", WorkViaAttempt},
		{"a run to its step's card, never an ephemeral task", func(f *linkFixture) {
			f.task("card")
			f.run("wr-1", "", "")
			f.attempt("wr-1", "card", 1)
			f.attempt("wr-1", f.ephemeral("scratch"), 2)
		}, "run", "wr-1", "card", WorkViaAttempt},
		{"a run to the card of the agent a step borrowed, gone since", func(f *linkFixture) {
			f.task("card")
			f.run("wr-1", "", "")
			session := 77
			f.agent(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card", AgentSessionID: &session})
			f.attempt("wr-1", "", 1)
			f.exec(`UPDATE workflow_step_attempts SET agent_session_id = 77`)
		}, "run", "wr-1", "card", WorkViaAttempt},
		{"a child run to the nearest run above it that names a card", func(f *linkFixture) {
			f.task("card", "far")
			f.run("wr-top", "far", "")
			f.run("wr-mid", "card", "wr-top")
			f.run("wr-1", "", "wr-mid")
		}, "run", "wr-1", "card", WorkViaParentRun},
		{"a run that names no card to no work, whatever the runs below and beside it name", func(f *linkFixture) {
			f.task("first", "card")
			f.run("wr-top", "", "")
			f.run("wr-1", "", "wr-top")
			f.run("wr-a", "first", "wr-1")
			f.run("wr-b", "card", "wr-top")
		}, "run", "wr-1", "", ""},
		{"a run to no work when nothing names a card", func(f *linkFixture) {
			f.run("wr-1", "", "")
		}, "run", "wr-1", "", ""},

		{"a loop to its author's card", func(f *linkFixture) {
			f.task("author", "linked")
			f.run("wr-1", "linked", "")
			f.loopID("rl-1", store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "author", LinkedTask: "linked"})
		}, "loop", "rl-1", "author", WorkViaAuthorTask},
		{"a loop to its linked task", func(f *linkFixture) {
			f.task("linked", "related")
			f.run("wr-1", "related", "")
			f.loopID("rl-1", store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "linked"})
		}, "loop", "rl-1", "linked", WorkViaLinkedTask},
		{"a loop to its host's run's card", func(f *linkFixture) {
			f.task("related")
			f.run("wr-1", "related", "")
			f.loopID("rl-1", store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"})
		}, "loop", "rl-1", "related", WorkViaHostTask},
		{"a loop past an author that is gone", func(f *linkFixture) {
			f.task("linked")
			f.run("wr-1", "", "")
			f.loopID("rl-1", store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "deleted", LinkedTask: "linked"})
		}, "loop", "rl-1", "linked", WorkViaLinkedTask},

		{"a pull request to its layer's author in an open loop", func(f *linkFixture) {
			f.task("author", "tracker")
			f.run("wr-1", "", "")
			f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"}, store.ReviewLoopPR{Number: 7, AuthorTask: "author"})
			f.track("tracker", "feat", 7)
		}, "pr", "acme/widget#7", "author", WorkViaLayerAuthor},
		{"a pull request to the card that tracks it once its loop closed", func(f *linkFixture) {
			f.task("author", "tracker")
			f.run("wr-1", "", "")
			f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"}, store.ReviewLoopPR{Number: 7, AuthorTask: "author"})
			f.track("tracker", "feat", 7)
			f.exec(`UPDATE review_loops SET state = 'closed'`)
		}, "pr", "acme/widget#7", "tracker", WorkViaBranch},
		{"a pull request to the card owner lookup gives", func(f *linkFixture) {
			f.task("found")
			f.exec(`UPDATE tasks SET pr_meta = '{"repo":"Acme/Widget","pr_number":7,"branch":"feat"}' WHERE id = 'found'`)
		}, "pr", "acme/widget#7", "found", WorkViaLookup},
		{"a pull request to its open loop's card", func(f *linkFixture) {
			f.task("linked")
			f.run("wr-1", "", "")
			f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "linked"}, store.ReviewLoopPR{Number: 7})
		}, "pr", "acme/widget#7", "linked", WorkViaLoop},
		{"a pull request only a closed loop names to no work", func(f *linkFixture) {
			f.task("linked")
			f.run("wr-1", "", "")
			f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "linked"}, store.ReviewLoopPR{Number: 7})
			f.exec(`UPDATE review_loops SET state = 'closed'`)
		}, "pr", "acme/widget#7", "", ""},

		{"an agent to the task it is attributed to", func(f *linkFixture) {
			f.task("card", "own")
			f.agent(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "own"})
		}, "agent", "ex-1", "card", WorkViaAttribution},
		{"an agent to its own task", func(f *linkFixture) {
			f.task("own")
			f.agent(store.Execution{ID: "ex-1", Kind: store.ExecutionWorkflowAgent, ExecutionTaskID: "own"})
		}, "agent", "ex-1", "own", WorkViaTask},
		{"a workflow's agent to its run's card", func(f *linkFixture) {
			f.task("card")
			f.run("wr-1", "", "")
			f.attempt("wr-1", "card", 1)
			f.agent(store.Execution{ID: "ex-1", Kind: store.ExecutionWorkflowAgent, ExecutionTaskID: f.ephemeral("step"), WorkflowRunID: "wr-1"})
		}, "agent", "ex-1", "card", WorkViaRun},
		{"a run's reviewer to its run's card", func(f *linkFixture) {
			f.task("card")
			f.run("wr-1", "card", "")
			f.agent(store.Execution{ID: "ex-1", TaskID: "own-wr-1", ExecutionTaskID: "own-wr-1"})
		}, "agent", "ex-1", "card", WorkViaAttribution},
		{"a swarm part's agent to the parent card", func(f *linkFixture) {
			f.task("card")
			f.ok(f.db.CreateSubtask(context.Background(), store.Subtask{ID: "st-1", ParentTaskID: "card", Title: "Part", ScopeGlobs: "[]", Role: "builder", Status: "working"}))
			f.agent(store.Execution{ID: "ex-1", Kind: store.ExecutionSwarmWorker, TaskID: "st-1", ExecutionTaskID: "st-1"})
		}, "agent", "ex-1", "card", WorkViaAttribution},

		{"an Attention item to its task", func(f *linkFixture) {
			f.task("card")
			f.attention("workflows", "wr-x:step", "card")
		}, "attention", "att-1", "card", WorkViaTask},
		{"an Attention item to the run its key names", func(f *linkFixture) {
			f.task("card")
			f.run("wr-1", "card", "")
			f.attention("workflows", "wr-1:loop/1/fix", "")
		}, "attention", "att-1", "card", WorkViaSource},
		{"an Attention item to the execution its key names", func(f *linkFixture) {
			f.task("card")
			f.agent(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"})
			f.attention(CredentialSocketAttentionProducer, "ssh-socket:ex-1", "")
		}, "attention", "att-1", "card", WorkViaSource},
		{"an Attention item to the approval its key names", func(f *linkFixture) {
			f.task("card")
			f.agent(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"})
			f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceCredential, SourceKey: "ex-1/github/9"})
			f.attention("approvals", "ap-1", "")
		}, "attention", "att-1", "card", WorkViaSource},
		{"an Attention item about Legato itself to no work", func(f *linkFixture) {
			f.attention("updates", "legato-update", "")
		}, "attention", "att-1", "", ""},
		{"an approval to its execution's card", func(f *linkFixture) {
			f.task("card")
			f.agent(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"})
			f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceDelegation, SourceKey: "dl-1", ExecutionID: "ex-1"})
		}, "approval", "ap-1", "card", WorkViaExecution},
		{"an approval to the execution its key names", func(f *linkFixture) {
			f.task("card")
			f.agent(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"})
			f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceAgentPermission, SourceKey: "ex-1/session/req"})
		}, "approval", "ap-1", "card", WorkViaSource},
		{"an operator item to the card it is attributed to", func(f *linkFixture) {
			f.task("card", "own")
			f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, kind, title) VALUES ('oi-1', 'own', 'card', 'action', 'Look')`)
		}, "operator_item", "oi-1", "card", WorkViaTask},
		{"an operator item to its execution's card", func(f *linkFixture) {
			f.task("card")
			f.run("wr-1", "", "")
			f.agent(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "own-wr-1"})
			f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title) VALUES ('oi-1', 'own-wr-1', 'own-wr-1', 'ex-1', 'action', 'Look')`)
		}, "operator_item", "oi-1", "card", WorkViaExecution},
		{"a brief to its card", func(f *linkFixture) {
			f.task("card")
			f.exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state) VALUES ('rb-1', 'rl-x', 'card', 1, 'ready')`)
		}, "brief", "rb-1", "card", WorkViaTask},
		{"a brief to its loop's card", func(f *linkFixture) {
			f.task("card")
			f.run("wr-1", "", "")
			f.loopID("rl-1", store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card"})
			f.exec(`INSERT INTO review_briefs (id, loop_id, revision, state) VALUES ('rb-1', 'rl-1', 1, 'ready')`)
		}, "brief", "rb-1", "card", WorkViaLoop},
		{"a brief to its run's card", func(f *linkFixture) {
			f.task("card")
			f.run("wr-1", "card", "")
			f.exec(`INSERT INTO review_briefs (id, loop_id, run_id, revision, state) VALUES ('rb-1', 'rl-x', 'wr-1', 1, 'ready')`)
		}, "brief", "rb-1", "card", WorkViaRun},
		{"a plan to its card", func(f *linkFixture) {
			f.task("card")
			f.ok(f.db.InsertPlanRevision(context.Background(), store.Plan{ID: "pl-1", TaskID: "card", Title: "Plan", Status: "proposed", LatestRevision: 1},
				store.PlanRevision{ID: "pr-1", PlanID: "pl-1", Revision: 1, Markdown: "# Plan"}, nil))
		}, "plan", "pl-1", "card", WorkViaTask},
		{"a main's handoff to this worker to its card", func(f *linkFixture) {
			f.ok(f.db.CreateHandoffCard(context.Background(), store.Task{ID: "card", Title: "Card", Status: "Doing"}, nil, store.Handoff{MainInstanceID: "srv-main", HandoffID: "ho-1",
				TaskID: "card", Purpose: HandoffMakeChange, Kind: HandoffNewBranch, Repo: "acme/widget", AgentKind: "claude-code", State: store.HandoffInProgress}))
		}, "handoff", "srv-main/ho-1", "card", WorkViaTask},
		{"a task away on a worker to its card", func(f *linkFixture) {
			f.task("card")
			f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, created_at, updated_at)
				VALUES ('ho-1', 'card', 'srv-w', 'away', 'make_change', 'new_branch', 'acme/widget', 'b', 'Doing', 'x', 'x')`)
		}, "handoff", "ho-1", "card", WorkViaTask},
		{"a clone to its execution's card", func(f *linkFixture) {
			f.task("card")
			f.run("wr-1", "", "")
			f.agent(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "own-wr-1"})
			f.exec(`INSERT INTO job_clones (id, execution_id, task_id, repo, path, created_at) VALUES (9, 'ex-1', 'own-wr-1', 'acme/widget', '/x', 'x')`)
		}, "clone", "9", "card", WorkViaExecution},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)
			tc.make(f)
			f.sweep()
			f.wantLink(tc.kind, tc.id, tc.task, tc.via)
		})
	}
}

// loopID opens a loop under an ID of the test's own.
func (f *linkFixture) loopID(id string, rec store.ReviewLoop) {
	f.t.Helper()
	rec.ID = id
	if got := f.loop(rec); got != id {
		f.t.Fatalf("opened loop %s, want %s", got, id)
	}
}

func (f *linkFixture) attention(producer, key, task string) {
	f.t.Helper()
	f.exec(`INSERT INTO attention_items (id, producer, source_key, source_revision, task_id, title, reason, category, urgency, navigation_json, actions_json, status)
		VALUES ('att-1', ?, ?, '1', ?, 'Look', 'why', 'c', 'normal', '{}', '[]', 'open')`, producer, key, task)
}

func (f *linkFixture) approval(a store.Approval) {
	f.t.Helper()
	a.Title = "May it?"
	a.DetailsJSON, a.OptionsJSON = "{}", "[]"
	_, _, err := f.db.InsertApproval(context.Background(), a)
	f.ok(err)
}

func TestAnEphemeralTasksAgentOwnsItselfAndTheReeveHasNoWork(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	scratch, reeve := f.ephemeral("scratch"), f.ephemeral("The Reeve")
	f.exec(`UPDATE tasks SET kind = 'reeve' WHERE id = ?`, reeve)
	f.agent(store.Execution{ID: "ex-scratch", TaskID: scratch, ExecutionTaskID: scratch})
	f.agent(store.Execution{ID: "ex-reeve", TaskID: reeve, ExecutionTaskID: reeve})
	f.sweep()
	f.wantLink("agent", "ex-scratch", scratch, WorkViaAttribution)
	f.wantLink("agent", "ex-reeve", "", "")
	f.wantUntied()
}

func TestAStackLoopOverTwoCardsHasOneOwnerAndEachPullRequestItsOwnCard(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("top", "bottom")
	f.run("wr-1", "", "")
	id := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "top", LinkedTask: "top"},
		store.ReviewLoopPR{Number: 1, AuthorTask: "bottom"}, store.ReviewLoopPR{Number: 2, AuthorTask: "top"})
	f.sweep()
	f.wantLink("loop", id, "top", WorkViaAuthorTask)
	f.wantLink("pr", "acme/widget#1", "bottom", WorkViaLayerAuthor)
	f.wantLink("pr", "acme/widget#2", "top", WorkViaLayerAuthor)
}

func TestAnOrchestratorsOwnerStaysAsItsChildrenStart(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("a", "b")
	f.run("wr-top", "", "")
	f.sweep()
	f.wantLink("run", "wr-top", "", "")
	for _, child := range []struct{ run, card string }{{"wr-a", "a"}, {"wr-b", "b"}} {
		f.run(child.run, child.card, "wr-top")
		f.relink(WorkScope{Runs: []string{child.run}})
		f.wantLink("run", child.run, child.card, WorkViaRelatedTask)
		f.wantLink("run", "wr-top", "", "")
	}

	// A card lists the run above its own, though that run is not its work,
	// and not the run beside it.
	got := activityRunIDs(t, f.db, "a")
	slices.Sort(got)
	if !slices.Equal(got, []string{"wr-a", "wr-top"}) {
		t.Errorf("a's runs = %v, want its run and the one above it", got)
	}
}

func TestAChildThatNamesNoCardOfAParentThatNamesNoneIsUntied(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.run("wr-top", "", "")
	f.run("wr-child", "", "wr-top")
	f.sweep()
	f.wantUntied("run wr-top", "run wr-child")
}

// A run may wait on its loop in two steps at once; the one it is at is the
// newest it started.
func TestALoopWaitsInTheNewestWaitingStepOfItsRun(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		attempts [][4]string // id, path, executor type, started
		want     string
	}{
		{"by start", [][4]string{{"wa-1", "pass", ReviewPassStepType, "2026-11-30 05:00:02"}, {"wa-2", "wait", ReviewWaitStepType, "2026-11-30 05:00:01"}}, "pass"},
		{"the later row of two started in the same second", [][4]string{{"wa-9", "wait", ReviewWaitStepType, "2026-11-30 05:00:01"}, {"wa-1", "confirm", ReviewConfirmStepType, "2026-11-30 05:00:01"}}, "confirm"},
		{"the later row of one step type", [][4]string{{"wa-9", "loop/1/pass", ReviewPassStepType, "2026-11-30 05:00:01"}, {"wa-1", "loop/2/pass", ReviewPassStepType, "2026-11-30 05:00:01"}}, "loop/2/pass"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)
			f.run("wr-1", "", "")
			f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"}, store.ReviewLoopPR{Number: 7})
			for i, a := range tc.attempts {
				f.exec(`INSERT INTO workflow_steps (run_id, path, step_id, step_order, title, executor_type, definition_json, status)
					VALUES ('wr-1', ?, ?, ?, '', ?, '{}', 'waiting')`, a[1], a[1], i+10, a[2])
				f.exec(`INSERT INTO workflow_step_attempts (id, run_id, path, step_id, attempt_number, executor_type, task_id, status, started_at)
					VALUES (?, 'wr-1', ?, ?, 1, ?, '', 'waiting', ?)`, a[0], a[1], a[1], a[2], a[3])
			}
			for range 8 { // map order differs between calls
				loops, err := openReviewLoops(context.Background(), f.db)
				f.ok(err)
				if len(loops) != 1 || loops[0].Path != tc.want {
					t.Fatalf("loops = %+v, want one waiting at %s", loops, tc.want)
				}
			}
		})
	}
}

func TestACardsRunsListAChildReviewLoopThatNamesNoCard(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	f.run("wr-ship", "card", "")
	f.run("wr-loop", "", "wr-ship")
	got := activityRunIDs(t, f.db, "card")
	slices.Sort(got)
	if !slices.Equal(got, []string{"wr-loop", "wr-ship"}) {
		t.Fatalf("the card's runs = %v, want its run and the review loop below it", got)
	}
}

func TestOrphansAreUntiedUntilTheyAreLinked(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	f.run("wr-1", "", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"},
		store.ReviewLoopPR{Number: 7, Author: "legato-author[bot]", State: "open"},
		store.ReviewLoopPR{Number: 8, Author: "octocat", State: "open"},
		store.ReviewLoopPR{Number: 9, Author: "legato-author[bot]", State: "merged"})
	f.run("wr-done", "", "")
	f.exec(`UPDATE workflow_runs SET status = 'succeeded' WHERE id = 'wr-done'`)
	f.agent(store.Execution{ID: "ex-1", Kind: store.ExecutionWorkflowAgent, ExecutionTaskID: "own-wr-1", WorkflowRunID: "wr-1"})
	f.sweep()
	f.wantUntied("run wr-1", "loop "+loop, "pr acme/widget#7", "agent ex-1")

	f.track("card", "feat", 7)
	f.relink(WorkScope{PRs: []string{"acme/widget#7"}})
	f.wantUntied("run wr-1", "loop "+loop, "agent ex-1")

	f.exec(`UPDATE workflow_runs SET related_task_id = 'card' WHERE id = 'wr-1'`)
	f.relink(WorkScope{Runs: []string{"wr-1"}})
	f.wantUntied()
	f.wantLink("loop", loop, "card", WorkViaHostTask)
	f.wantLink("agent", "ex-1", "card", WorkViaTask)
}

// A pull request's author is what GitHub last said, kept with where it
// stands: the card that told of it may go.
func TestAnAppPullRequestIsUntiedWhenItsOnlyCardIsDeleted(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	ctx := context.Background()
	f.task("card")
	f.task("other")
	f.track("card", "feat", 7)
	f.track("other", "mine", 8)
	recordPRStatuses(ctx, f.db, nil, "acme/widget", f.now, []PRWatch{
		{Number: 7, State: "open", HeadSHA: "aaa", HeadBranch: "feat", Author: "legato-author[bot]"},
		{Number: 8, State: "open", HeadSHA: "bbb", HeadBranch: "mine", Author: "octocat"}})
	f.sweep()
	f.wantUntied()
	f.ok(f.db.DeleteTask(ctx, "card"))
	f.ok(f.db.DeleteTask(ctx, "other"))
	f.sweep()
	f.wantUntied("pr acme/widget#7")

	// A read that names no author keeps the one known.
	recordPRStatuses(ctx, f.db, nil, "acme/widget", f.now.Add(time.Minute), []PRWatch{{Number: 7, State: "open", HeadSHA: "ccc", HeadBranch: "feat"}})
	f.wantUntied("pr acme/widget#7")
	recordPRStatuses(ctx, f.db, nil, "acme/widget", f.now.Add(2*time.Minute), []PRWatch{{Number: 7, State: "merged", HeadSHA: "ccc", HeadBranch: "feat"}})
	f.wantUntied()
}

// What ended since it was linked is not untied work, though its link stands
// until the next sweep; nor is a pull request GitHub last said is merged.
func TestThreadsThatEndedAreNotUntied(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.run("wr-1", "", "")
	f.run("wr-2", "", "")
	f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"},
		store.ReviewLoopPR{Number: 7, Author: "legato-author[bot]", State: "open"},
		store.ReviewLoopPR{Number: 8, Author: "legato-author[bot]", State: "open"})
	f.agent(store.Execution{ID: "ex-1", ExecutionTaskID: "own-wr-1", Kind: store.ExecutionWorkflowAgent})
	f.agent(store.Execution{ID: "ex-2", ExecutionTaskID: "own-wr-2", Kind: store.ExecutionWorkflowAgent})
	f.sweep()
	f.exec(`UPDATE workflow_runs SET status = 'stopped' WHERE id = 'wr-1'`)
	f.exec(`UPDATE workflow_runs SET status = 'paused' WHERE id = 'wr-2'`)
	f.exec(`UPDATE review_loops SET state = 'closed'`)
	f.exec(`INSERT INTO pr_status (repo, number, state, status, read_at, changed_at) VALUES ('acme/widget', 7, 'merged', '{}', 'x', 'x')`)
	f.ok(f.db.TerminalizeExecution(context.Background(), "ex-1", store.ExecutionSucceeded))
	f.wantUntied("run wr-2", "pr acme/widget#8", "agent ex-2")
}

func TestASweepWritesNothingWhenNothingChanged(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	f.run("wr-2", "", "")
	f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"}, store.ReviewLoopPR{Number: 7})
	f.agent(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"})
	if n := f.sweep(); n != 5 {
		t.Fatalf("the first sweep wrote %d links, want 5", n)
	}
	before, err := f.db.ListWorkLinks(context.Background())
	f.ok(err)
	f.now = f.now.Add(time.Minute)
	if n := f.sweep(); n != 0 {
		t.Fatalf("a sweep with nothing changed wrote %d links", n)
	}
	if n := f.relink(WorkScope{Tasks: []string{"card"}, Runs: []string{"wr-2"}, PRs: []string{"acme/widget#7"}}); n != 0 {
		t.Fatalf("a relink with nothing changed wrote %d links", n)
	}
	after, err := f.db.ListWorkLinks(context.Background())
	f.ok(err)
	if !slices.Equal(before, after) {
		t.Fatalf("links = %+v, want %+v", after, before)
	}
}

// Every kind of thread that names the run, one way or another, moves with it.
func TestARelinkOfARunMovesWhatNamesIt(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card", "other")
	f.run("wr-1", "card", "")
	f.loopID("rl-1", store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1"})
	f.exec(`INSERT INTO review_loop_prs (loop_id, number, position, state) VALUES ('rl-1', 7, 0, 'open')`)
	f.agent(store.Execution{ID: "ex-own", TaskID: "own-wr-1", ExecutionTaskID: "own-wr-1"})
	f.agent(store.Execution{ID: "ex-run", Kind: store.ExecutionWorkflowAgent, ExecutionTaskID: f.ephemeral("step"), WorkflowRunID: "wr-1"})
	f.approval(store.Approval{ID: "ap-1", Source: ApprovalSourceCredential, SourceKey: "ex-run/github/9"})
	f.attention("approvals", "ap-1", "")
	f.exec(`INSERT INTO attention_items (id, producer, source_key, source_revision, title, reason, category, urgency, navigation_json, actions_json, status)
		VALUES ('att-2', 'workflows', 'wr-1:work', '1', 'Look', 'why', 'c', 'normal', '{}', '[]', 'open')`)
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title) VALUES ('oi-1', 'x', 'x', 'ex-own', 'action', 'Look')`)
	f.exec(`INSERT INTO review_briefs (id, loop_id, revision, state) VALUES ('rb-1', 'rl-1', 1, 'ready')`)
	f.exec(`INSERT INTO review_briefs (id, loop_id, run_id, revision, state) VALUES ('rb-2', 'rl-x', 'wr-1', 1, 'ready')`)
	f.ok(f.db.InsertPlanRevision(context.Background(), store.Plan{ID: "pl-1", TaskID: "own-wr-1", Title: "Plan", Status: "proposed", LatestRevision: 1},
		store.PlanRevision{ID: "pr-1", PlanID: "pl-1", Revision: 1, Markdown: "# Plan"}, nil))
	f.exec(`INSERT INTO job_clones (id, execution_id, task_id, repo, path, created_at) VALUES (9, 'ex-run', 'x', 'acme/widget', '/x', 'x')`)
	f.sweep()
	threads := [][2]string{{"run", "wr-1"}, {"loop", "rl-1"}, {"pr", "acme/widget#7"}, {"agent", "ex-own"}, {"agent", "ex-run"}, {"approval", "ap-1"},
		{"attention", "att-1"}, {"attention", "att-2"}, {"operator_item", "oi-1"}, {"brief", "rb-1"}, {"brief", "rb-2"}, {"plan", "pl-1"}, {"clone", "9"}}
	want := func(task string) {
		t.Helper()
		for _, th := range threads {
			if got := f.owner(th[0], th[1]); got != task {
				t.Errorf("%s %s belongs to %q, want %q", th[0], th[1], got, task)
			}
		}
	}
	want("card")

	f.exec(`UPDATE workflow_runs SET related_task_id = 'other' WHERE id = 'wr-1'`)
	f.relink(WorkScope{Runs: []string{"wr-1"}})
	want("other")
}

// A relink links only what its scope names, or what is linked to it: the
// rest is the sweep's.
func TestARelinkLinksTheThreadsOfItsScopeOnly(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card", "other")
	item := func(id, task string) {
		f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, kind, title) VALUES (?, ?, ?, 'action', 'Look')`, id, task, task)
	}
	brief := func(id, task string) {
		f.exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state) VALUES (?, 'rl-' || ?, ?, 1, 'ready')`, id, id, task)
	}
	item("oi-card", "card")
	item("oi-other", "other")
	f.sweep()

	f.exec(`UPDATE operator_items SET status = 'closed'`)
	for _, task := range []string{"card", "other"} {
		item("oi-new-"+task, task)
		brief("rb-"+task, task)
		f.agent(store.Execution{ID: "ex-" + task, TaskID: task, ExecutionTaskID: task})
	}
	f.relink(WorkScope{Tasks: []string{"card"}})
	linked := func() []string {
		links, err := f.db.ListWorkLinks(context.Background())
		f.ok(err)
		var ids []string
		for _, l := range links {
			ids = append(ids, l.ThreadID)
		}
		slices.Sort(ids)
		return ids
	}
	if got, want := linked(), []string{"ex-card", "oi-new-card", "oi-other", "rb-card"}; !slices.Equal(got, want) {
		t.Errorf("threads linked after the relink = %v, want %v", got, want)
	}
	f.sweep()
	if got, want := linked(), []string{"ex-card", "ex-other", "oi-new-card", "oi-new-other", "rb-card", "rb-other"}; !slices.Equal(got, want) {
		t.Errorf("threads linked after the sweep = %v, want %v", got, want)
	}
}

func TestARelinkFindsAPullRequestEveryPlaceThatNamesItInAnyCase(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card", "other")
	f.exec(`UPDATE tasks SET pr_meta = '{"repo":"Acme/Widget","pr_number":7,"branch":"feat"}' WHERE id = 'card'`)
	f.track("other", "feat-8", 8)
	f.relink(WorkScope{PRs: []string{"acme/widget#7", "acme/widget#8", "acme/gadget#7", "nonsense"}})
	f.wantLink("pr", "acme/widget#7", "card", WorkViaLookup)
	f.wantLink("pr", "acme/widget#8", "other", WorkViaBranch)
	if links, err := f.db.ListWorkLinks(context.Background()); err != nil || len(links) != 2 {
		t.Fatalf("links = %+v, %v; want the two pull requests something names", links, err)
	}

	// A card whose cached pull request cannot be read names none.
	f.exec(`UPDATE tasks SET pr_meta = 'not json' WHERE id = 'card'`)
	f.relink(WorkScope{PRs: []string{"acme/widget#8"}})
	f.wantLink("pr", "acme/widget#8", "other", WorkViaBranch)
}

func TestARelinkMovesATasksThreadsAndDropsThoseGone(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(t)
	f.task("card", "other")
	f.run("wr-1", "card", "")
	f.run("wr-child", "", "wr-1")
	f.agent(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"})
	f.sweep()

	// The run moves to another card, and its agent ends.
	f.exec(`UPDATE workflow_runs SET related_task_id = 'other' WHERE id = 'wr-1'`)
	f.ok(f.db.TerminalizeExecution(context.Background(), "ex-1", store.ExecutionSucceeded))
	f.relink(WorkScope{Tasks: []string{"card"}})
	f.wantLink("run", "wr-1", "other", WorkViaRelatedTask)
	f.wantLink("run", "wr-child", "other", WorkViaParentRun)
	if _, err := f.db.GetWorkLink(context.Background(), "agent", "ex-1"); err == nil {
		t.Error("the ended agent is still linked")
	}

	// A deleted card's threads are tied to no work at once.
	f.ok(f.db.DeleteTask(context.Background(), "other"))
	link, err := f.db.GetWorkLink(context.Background(), "run", "wr-1")
	if err != nil || link.TaskID != "" {
		t.Fatalf("the deleted card's run = %+v, %v; want no owner", link, err)
	}
}
