package handofftest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// What ready decides today when an approved stack's heads moved (LEG-1064,
// carryRebase): the comparisons it asks for, and whether it carries the
// approval with no pass or starts one with the range-diffs in its brief.

// rebasedStack is a stewarded stack of three, #21 to #23, approved at
// sha21 to sha23, whose author (the card author, a name of the test's own so
// its reviewer's brief file is its own) restacked it onto main-2 as sha21-b
// to sha23-b. how records what each layer's push did. The steward then
// reads the push and ready acts on it. GitHub dismisses the approvals of
// the layers dismissed on the push, as branch protection does.
func rebasedStack(t *testing.T, author string, how func(c *FakeCheckout), dismissed ...int) (reviewRun, *store.WorkflowRunView, int, int) {
	t.Helper()
	ctx := context.Background()
	r := newStackRun(t)
	if err := r.worker.Store.CreateTask(ctx, store.Task{ID: author, Title: "Greeting", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := r.worker.Store.SetCodeContext(ctx, author, &store.CodeContext{Repo: "acme/widget", Branch: "stack/three", WorkingDir: dir, RepoSource: "manual", BranchSource: "manual"}); err != nil {
		t.Fatal(err)
	}
	if err := r.worker.Agents.SpawnAgent(ctx, author, 0, 0, service.AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: dir}); err != nil {
		t.Fatal(err)
	}
	r.worker.Settle()
	view := r.stewarded(t, map[string]string{"repo": "acme/widget", "pr_number": "23", "agent_author": "true", "steward": "true"})
	spawned, posted := len(r.worker.Tmux.Spawned()), len(r.worker.ReviewGitHub.Posted())
	how(r.worker.Checkout)
	r.worker.ReviewGitHub.Rebase(21, "sha21-b", "main-2")
	r.worker.ReviewGitHub.Rebase(22, "sha22-b", "sha21-b")
	r.worker.ReviewGitHub.Rebase(23, "sha23-b", "sha22-b")
	for _, number := range dismissed {
		r.worker.ReviewGitHub.DismissApproval(number)
	}
	r.watchTick()
	r.tick()
	r.tick()
	return r, r.show(t, view.Run.ID), spawned, posted
}

// carryReport is what ready did after the push, as text: the comparisons,
// the agents started, the pass it recorded and the reviews posted since.
func carryReport(t *testing.T, r reviewRun, view *store.WorkflowRunView, spawned, posted int) string {
	t.Helper()
	ctx := context.Background()
	var b strings.Builder
	b.WriteString("compared:\n")
	for _, q := range r.worker.Checkout.RebaseQueries() {
		fmt.Fprintf(&b, "- old head %s, new head %s, base %s, old base %q\n", q.OldHead, q.NewHead, q.Base, q.OldBase)
	}
	fmt.Fprintf(&b, "agents started: %d\n", len(r.worker.Tmux.Spawned())-spawned)
	loop := r.loopPhase(t, view.Run.TaskID)
	fmt.Fprintf(&b, "loop: pass %d, phase %s\n", loop.Pass, loop.Phase)
	pass, err := r.worker.Store.GetHandoffReviewPass(ctx, view.Run.TaskID, loop.Pass)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&b, "pass %d: state %s, verdict %q, reviewer ran %v\nsummary: %s\n", pass.Pass, pass.State, pass.Verdict, pass.ExecutionID != "", pass.Summary)
	b.WriteString("posted:\n")
	for _, p := range r.worker.ReviewGitHub.Posted()[posted:] {
		fmt.Fprintf(&b, "- #%d %s at %s, %d findings, rulings %q\n  summary: %s\n  footer: %s\n  marker: %s\n", p.Number, p.Event, p.CommitID, len(p.Findings), p.Rulings, p.Summary, p.Footer, p.Marker)
	}
	return b.String()
}

func carryNames(t *testing.T, r reviewRun, view *store.WorkflowRunView) map[string]string {
	t.Helper()
	names := runIDs(view)
	names[r.record(t, view).ID] = "<loop>"
	return names
}

func TestGoldenCarryWhenEveryLayerOnlyRebased(t *testing.T) {
	t.Parallel()
	r, view, spawned, posted := rebasedStack(t, "golden-carry-all", func(c *FakeCheckout) {
		c.RebaseOnly("sha21", "sha21-b")
		c.RebaseOnly("sha22", "sha22-b")
		c.RebaseOnly("sha23", "sha23-b")
	})
	assertGolden(t, "carry-all-rebase-only", scrub(carryReport(t, r, view, spawned, posted), carryNames(t, r, view)))
}

func TestGoldenCarryWhenOneLayerReallyChanged(t *testing.T) {
	t.Parallel()
	r, view, spawned, posted := rebasedStack(t, "golden-carry-one", func(c *FakeCheckout) {
		c.RebaseOnly("sha21", "sha21-b")
		c.RebaseOnly("sha22", "sha22-b")
		c.Rebase("sha23", "sha23-b", service.RebaseComparison{Why: "the patch of 1 of 2 commits changed",
			RangeDiff: "1:  aaa111 ! 1:  ccc333 Greet\n    @@ greet.go\n    -+\treturn \"hi\"\n    ++\treturn \"hello\"\n2:  bbb222 = 2:  ddd444 Test the greeting\n"})
	})
	names := carryNames(t, r, view)
	assertGolden(t, "carry-one-layer-changed", scrub(carryReport(t, r, view, spawned, posted), names))
	// The pass it started: the range-diff in its brief (rebaseBrief).
	assertGolden(t, "brief-pass-2-rebase", scrub(lastBrief(t, r.worker), names))
}

// As above, with GitHub's approvals dismissed on the push (branch
// protection): the carried pass approves each layer again, with no agent.
func TestGoldenCarryWhenEveryLayerOnlyRebasedAndGitHubDismissedTheApprovals(t *testing.T) {
	t.Parallel()
	r, view, spawned, posted := rebasedStack(t, "golden-carry-dismissed", func(c *FakeCheckout) {
		c.RebaseOnly("sha21", "sha21-b")
		c.RebaseOnly("sha22", "sha22-b")
		c.RebaseOnly("sha23", "sha23-b")
	}, 21, 22, 23)
	assertGolden(t, "carry-all-rebase-only-dismissed", scrub(carryReport(t, r, view, spawned, posted), carryNames(t, r, view)))
}
