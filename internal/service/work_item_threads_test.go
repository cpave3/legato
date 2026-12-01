package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

func (f *engineFixture) show(card string) *WorkItemView {
	f.t.Helper()
	view, err := f.engine.Show(context.Background(), card)
	f.ok(err)
	return view
}

// agentsOf are an item's agents in short: role task status activity, with
// those before it and what opens it.
func agentsOf(view *WorkItemView) []string {
	var out []string
	for _, a := range view.Agents {
		line := strings.Join([]string{a.Role, a.TaskID, a.Status}, " ")
		if a.Activity != "" {
			line += " " + a.Activity
		}
		if a.Earlier > 0 {
			line += fmt.Sprintf(" +%d", a.Earlier)
		}
		if a.AgentID != "" {
			line += " /" + a.AgentID
		}
		out = append(out, line)
	}
	return out
}

// Two cards whose pull requests one loop reviews: each has the loop's
// passes with what they said, the reviewer, and whose the other layers are.
func TestAPageOfEachCardOfAStackLoop(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("base", "top")
	f.exec(`UPDATE tasks SET provider = 'burnlite', remote_id = 'PROP-608' WHERE id = 'base'`)
	f.opened("base", 12, "feat/base", "main")
	f.opened("top", 13, "feat/top", "feat/base")
	f.run("wr-1", "top", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "top"}, store.ReviewLoopPR{Number: 12}, store.ReviewLoopPR{Number: 13})
	f.exec(`UPDATE review_loops SET phase = 'reviewing', pass = 2 WHERE id = ?`, loop)
	f.exec(`INSERT INTO review_loop_passes (loop_id, pass, state, verdict, summary, execution_id, started_at, ended_at) VALUES
		(?, 1, 'posted', 'changes', '## Two blockers on the base' || char(10) || 'More of it', 'ex-r1', '2026-11-30T04:00:00Z', '2026-11-30T04:10:00Z'),
		(?, 2, 'reviewing', '', '', 'ex-r2', '2026-11-30T05:00:00Z', '')`, loop, loop)
	f.agent(store.Execution{ID: "ex-r1", TaskID: "own-wr-1", ExecutionTaskID: "own-wr-1", StartKind: string(StartReview)})
	f.exec(`UPDATE executions SET status = 'succeeded', ended_at = '2026-11-30T04:10:00Z', started_at = '2026-11-30T04:00:00Z' WHERE id = 'ex-r1'`)
	f.agent(store.Execution{ID: "ex-r2", TaskID: "own-wr-1", ExecutionTaskID: "own-wr-1", StartKind: string(StartReview)})
	f.session(store.Execution{ID: "ex-a", TaskID: "top", ExecutionTaskID: "top", AgentKind: "claude-code"}, "idle")
	f.sweepAll()

	top, base := f.show("top"), f.show("base")
	for _, view := range []*WorkItemView{top, base} {
		if len(view.Facts.Loops) != 1 || len(view.Facts.Loops[0].Passes) != 2 {
			t.Fatalf("%s: loops %+v", view.TaskID, view.Facts.Loops)
		}
		l := view.Facts.Loops[0]
		if l.Passes[0].Line != "Two blockers on the base" || l.Passes[1].Line != "Under way" {
			t.Errorf("%s: passes say %q, %q", view.TaskID, l.Passes[0].Line, l.Passes[1].Line)
		}
		if l.Layers[0].Task != "base" || l.Layers[1].Task != "top" || view.Cards["base"].Key != "PROP-608" || view.Cards["top"].Title != "Test top" {
			t.Errorf("%s: layers %+v of %+v", view.TaskID, l.Layers, view.Cards)
		}
		if !slices.Equal(view.Repos, []string{"acme/widget"}) {
			t.Errorf("%s: repositories %v", view.TaskID, view.Repos)
		}
	}
	if got, want := agentsOf(top), []string{"author top running idle /top", "reviewer own-wr-1 running +1"}; !slices.Equal(got, want) {
		t.Errorf("agents %q, want %q", got, want)
	}
	if got := agentsOf(base); !slices.Equal(got, []string{"reviewer own-wr-1 running +1"}) {
		t.Errorf("the base's agents %q", got)
	}
	if len(top.PRs) != 1 || top.PRs[0].Number != 13 || top.PRs[0].WaitsFor != "#12 to merge" || top.PRs[0].Status.Label == "" || top.PRs[0].Status.ReadAt == "" {
		t.Errorf("pull requests %+v", top.PRs)
	}
	if base.Unblocks.Count != 1 || base.Unblocks.Items[0].TaskID != "top" {
		t.Errorf("the base frees %+v", base.Unblocks)
	}
	if top.StateSince.IsZero() || len(top.Lifecycle) == 0 || top.Why.Text == "" {
		t.Errorf("since %s, stages %v, why %+v", top.StateSince, top.Lifecycle, top.Why)
	}
}

// What is open in Attention of an item is on its page, and nothing else's.
func TestAPageHasWhatAttentionHasOfIt(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card", "other")
	f.run("wr-1", "card", "")
	f.exec(`INSERT INTO attention_items (id, producer, signal_kind, source_key, source_revision, task_id, title, reason, category, urgency, navigation_json, actions_json, status, created_at) VALUES
		('at-1', 'workflow', 'workflow_failed', 'wr-1', '1', 'card', 'The run failed', 'a step', 'c', 'normal', '{"kind":"workflow_run","target":"wr-1"}', '[]', 'open', '2026-11-30 05:00:00')`)
	f.sweepAll()
	view := f.show("card")
	if len(view.Attention) != 1 || view.Attention[0].Title != "The run failed" || view.Attention[0].Navigation.Target != "wr-1" || view.Attention[0].Since.IsZero() {
		t.Errorf("attention %+v", view.Attention)
	}
	if got := f.show("other").Attention; got == nil || len(got) != 0 {
		t.Errorf("the other's %+v, want an empty list", got)
	}
}

// Declaring what a card waits for shows on both its page and that of what it
// waits for, and clearing it takes it off both.
func TestDeclaringAndClearingShowsOnBothPages(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("waits", "frees")
	f.opened("frees", 12, "feat/frees", "main")
	f.opened("waits", 13, "feat/waits", "main")
	f.sweepAll()
	row, err := f.declare(OperatorCaller(), "waits", "merged:acme/widget#12")
	f.ok(err)
	f.linked("waits")
	waits, frees := f.show("waits"), f.show("frees")
	if len(waits.Conditions) != 1 || waits.Conditions[0].ID != row.ID || frees.Unblocks.Count != 1 || frees.Unblocks.Items[0].TaskID != "waits" {
		t.Fatalf("waits for %+v; frees %+v", waits.Conditions, frees.Unblocks)
	}
	f.ok(f.engine.ClearCondition(context.Background(), OperatorCaller(), "waits", row.ID))
	f.linked("waits")
	waits, frees = f.show("waits"), f.show("frees")
	if len(waits.Conditions) != 0 || frees.Unblocks.Count != 0 {
		t.Errorf("after clearing: waits for %+v; frees %+v", waits.Conditions, frees.Unblocks)
	}
}

// How long it has been in its state leaves out the lines that are no change
// of it, and is not said where the log does not know.
func TestSinceWhenAnItemIsInItsState(t *testing.T) {
	t.Parallel()
	nudge := store.WorkStateChange{FromState: WorkStalledNudge, ToState: WorkStalledNudge, At: "2026-11-30T05:00:00Z"}
	came := store.WorkStateChange{FromState: WorkBuilding, ToState: WorkStalledNudge, At: "2026-11-30T04:00:00Z"}
	if got := stateSince(WorkStalledNudge, []store.WorkStateChange{nudge, came}); !got.Equal(time.Date(2026, 11, 30, 4, 0, 0, 0, time.UTC)) {
		t.Errorf("since %s", got)
	}
	if got := stateSince(WorkBlocked, []store.WorkStateChange{came}); !got.IsZero() {
		t.Errorf("a state the log does not have: since %s", got)
	}
}
