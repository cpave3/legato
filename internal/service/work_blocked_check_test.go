package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// blockedCheckFixture is a run's loop on the pull requests of two cards, #4
// of a and #5 of b, authored by a's agent, each with a failing check; #12 and
// #13 are other cards' and #13 waits for #4.
func blockedCheckFixture(t *testing.T) (f *engineFixture, author ReviewAnswerer, loop string) {
	t.Helper()
	ctx := context.Background()
	f = newEngineFixture(t)
	f.task("a", "b", "c", "d")
	f.opened("a", 4, "feat-a", "main")
	f.opened("b", 5, "feat-b", "main")
	f.opened("c", 12, "feat-c", "main")
	f.opened("d", 13, "feat-d", "main")
	f.run("wr-1", "a", "")
	loop = f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "a"}, store.ReviewLoopPR{Number: 4}, store.ReviewLoopPR{Number: 5})
	f.exec(`UPDATE review_loops SET phase = 'waiting_for_author' WHERE id = ?`, loop)
	for _, item := range []store.HandoffReviewItem{
		{ID: "k-4-go", Kind: ItemCheck, PR: 4}, {ID: "k-5-go", Kind: ItemCheck, PR: 5}, {ID: "k-9-go", Kind: ItemCheck, PR: 9}, {ID: "c-1", Kind: ItemComment, PR: 5},
	} {
		item.TaskID, item.Repo, item.Version, item.CreatedAt = "own-wr-1", "Acme/Widget", 1, "now"
		f.ok(f.db.UpsertHandoffReviewItem(ctx, item))
	}
	f.session(store.Execution{ID: "ex-a", TaskID: "a", ExecutionTaskID: "a"}, "working")
	f.session(store.Execution{ID: "ex-c", TaskID: "c", ExecutionTaskID: "c"}, "working")
	f.sweepAll()
	_, err := f.declare(operator, "d", "merged:acme/widget#4")
	f.ok(err)
	return f, ReviewAnswerer{TaskID: "a", ExecutionID: "ex-a"}, loop
}

// An author that answers that a check fails because of another pull request
// has the steward declare it, for its own card: the one of the pull request
// the check fails on.
func TestACheckBlockedByAnotherPullRequestIsDeclaredByTheSteward(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, author, loop := blockedCheckFixture(t)
	long := "It needs #12's\x1b[31m schema.\n\n" + strings.Repeat("é", 400)
	task, declared, err := f.engine.AnswerBlockedCheck(ctx, author, "k-4-go", long, "merged:Acme/Widget#12")
	f.ok(err)
	if task != "own-wr-1" || declared.TaskID != "a" || declared.Source != WorkFromSteward || declared.DeclaredBy != loop || declared.Target != "acme/widget#12" ||
		!strings.HasPrefix(declared.Reason, "It needs #12's[31m schema. é") || !strings.HasSuffix(declared.Reason, "…") || len(declared.Reason) > maxConditionReason {
		t.Errorf("on %s: %+v", task, declared)
	}
	item, err := f.db.GetHandoffReviewItem(ctx, "own-wr-1", "k-4-go")
	if err != nil || item.Answer != AnswerReplied || item.AnswerNote != long {
		t.Errorf("answered %+v, %v", item, err)
	}
	if rows, err := f.db.ListWorkConditions(ctx, []string{"a", "b", "c"}); err != nil || len(rows) != 1 {
		t.Errorf("stand %+v, %v", rows, err)
	}
	// The author's agent may clear what the steward declared of its card.
	agent, err := f.engine.AgentCaller(ctx, "ex-a")
	f.ok(err)
	f.ok(f.engine.ClearCondition(ctx, agent, "a", declared.ID))
}

// Answering a check is declaring, and an execution that may not declare on
// its card may not do it this way either: what stands is as it stood.
func TestWhoMayOnlyLookCannotDeclareByAnsweringACheck(t *testing.T) {
	t.Parallel()
	for name, look := range map[string]func(f *engineFixture, who *ReviewAnswerer){
		"a read-only agent": func(f *engineFixture, who *ReviewAnswerer) {
			f.ok(f.db.SetExecutionReadOnly(context.Background(), who.ExecutionID))
		},
		"a reviewer": func(f *engineFixture, who *ReviewAnswerer) {
			f.exec(`UPDATE agent_sessions SET slot = 'reviewer' WHERE id = (SELECT agent_session_id FROM executions WHERE id = 'ex-a')`)
		},
		"an ended agent": func(f *engineFixture, who *ReviewAnswerer) {
			f.ok(f.db.TerminalizeExecution(context.Background(), who.ExecutionID, store.ExecutionSucceeded))
		},
		"no execution": func(_ *engineFixture, who *ReviewAnswerer) { who.ExecutionID = "" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			f, author, _ := blockedCheckFixture(t)
			agent, err := f.engine.AgentCaller(ctx, "ex-a")
			f.ok(err)
			_, err = f.declare(agent, "a", "merged:acme/widget#12")
			f.ok(err)
			look(f, &author)
			if _, _, err := f.engine.AnswerBlockedCheck(ctx, author, "k-4-go", "It needs #12.", "merged:acme/widget#12"); !errors.Is(err, ErrConditionNotAllowed) && !errors.Is(err, ErrReviewAnswerRefused) {
				t.Fatalf("answered: %v", err)
			}
			rows, err := f.db.ListWorkConditions(ctx, []string{"a"})
			if err != nil || len(rows) != 1 || rows[0].Source != WorkFromAgent {
				t.Errorf("stand %+v, %v; want the agent's own", rows, err)
			}
			if item, err := f.db.GetHandoffReviewItem(ctx, "own-wr-1", "k-4-go"); err != nil || item.Answer != "" {
				t.Errorf("item %+v, %v", item, err)
			}
		})
	}
}

// The answer and what is declared with it are one: an answer that cannot be
// kept leaves what stood, as it stood.
func TestAnAnswerThatCannotBeKeptDeclaresNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, author, loop := blockedCheckFixture(t)
	f.exec(`CREATE TRIGGER no_answer BEFORE UPDATE ON review_loop_items BEGIN SELECT RAISE(ABORT, 'no answers'); END`)
	var told [][]string
	f.engine.opts.Declared = func(tasks []string) { told = append(told, tasks) }
	answer := func(want ...store.WorkConditionRow) {
		t.Helper()
		if _, _, err := f.engine.AnswerBlockedCheck(ctx, author, "k-4-go", "its schema", "merged:acme/widget#12"); err == nil || !strings.Contains(err.Error(), "no answers") {
			t.Fatalf("answered: %v", err)
		}
		rows, err := f.db.ListWorkConditions(ctx, []string{"a"})
		if err != nil || !slices.Equal(rows, append([]store.WorkConditionRow{}, want...)) || len(told) != 0 {
			t.Errorf("stand %+v, %v, want %+v; told %v", rows, err, want, told)
		}
	}
	answer()
	f.declared("a", WorkPredicateMerged, "acme/widget#12")
	rows, err := f.db.ListWorkConditions(ctx, []string{"a"})
	f.ok(err)
	answer(rows...)
	f.exec(`DROP TRIGGER no_answer`)
	_, declared, err := f.engine.AnswerBlockedCheck(ctx, author, "k-4-go", "its schema", "merged:acme/widget#12")
	f.ok(err)
	if declared.ID != rows[0].ID || declared.Source != WorkFromSteward || declared.DeclaredBy != loop || len(told) != 1 {
		t.Errorf("declared %+v, told %v", declared, told)
	}
}

// What cannot be declared answers nothing, and what cannot be answered
// declares nothing.
func TestACheckThatIsNotBlockedIsNotAnswered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, author, _ := blockedCheckFixture(t)
	for _, tc := range []struct {
		who            ReviewAnswerer
		item, note, on string
		want           error
		says           string
	}{
		{author, "k-4-go", "x", "closed:c", ErrConditionInvalid, "merged:"},
		{author, "k-4-go", "x", "merged:nope", ErrConditionInvalid, "nope"},
		{author, "k-4-go", "x", "merged:else/where#1", ErrConditionNotAllowed, "else/where"},
		{author, "k-4-go", "x", "merged:acme/widget#13", ErrConditionCycle, "d waits for #4"},
		{author, "k-4-go", "x", "merged:acme/widget#4", ErrConditionCycle, "#4"},
		{author, "k-4-go", " ", "merged:acme/widget#12", nil, "text"},
		{author, "k-5-go", "x", "merged:acme/widget#12", ErrConditionNotAllowed, "#5 is another card's"},
		{author, "c-1", "x", "merged:acme/widget#12", ErrConditionInvalid, "failing check"},
		{author, "k-9-go", "x", "merged:acme/widget#12", ErrConditionNotAllowed, "#9 is not of the review loop"},
		{author, "k-1-go", "x", "merged:acme/widget#12", nil, "k-1-go"},
		{ReviewAnswerer{TaskID: "c", ExecutionID: "ex-c"}, "k-5-go", "x", "merged:acme/widget#12", nil, "no review pass"},
	} {
		_, _, err := f.engine.AnswerBlockedCheck(ctx, tc.who, tc.item, tc.note, tc.on)
		if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s on %s: %v, want %v saying %q", tc.item, tc.on, err, tc.want, tc.says)
		}
	}
	items, err := f.db.ListHandoffReviewItems(ctx, "own-wr-1")
	f.ok(err)
	for _, item := range items {
		if item.Answer != "" {
			t.Errorf("answered %+v", item)
		}
	}
	if rows, err := f.db.ListWorkConditions(ctx, []string{"a", "b", "c"}); err != nil || len(rows) != 0 {
		t.Errorf("stand %+v, %v", rows, err)
	}
	// The operator's answer for the loop is the operator's declaration, of
	// any card's pull request.
	_, declared, err := f.engine.AnswerBlockedCheck(ctx, ReviewAnswerer{TaskID: "own-wr-1", Operator: true}, "k-5-go", "its schema", "merged:acme/widget#12")
	f.ok(err)
	if declared.TaskID != "b" || declared.Source != WorkFromOperator || declared.DeclaredBy != WorkFromOperator {
		t.Errorf("the operator: %+v", declared)
	}
}
