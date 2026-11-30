package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// blockedCheckFixture is a run's loop on the pull requests of two cards, #4
// of a and #5 of b, authored by a's agent, each with a failing check; #12 and
// #13 are other cards' and #13 waits for #5.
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
	_, err := f.declare(operator, "d", "merged:acme/widget#5")
	f.ok(err)
	return f, ReviewAnswerer{TaskID: "a", ExecutionID: "ex-a"}, loop
}

// An author that answers that a check fails because of another pull request
// has the steward declare it, for the card of the pull request it fails on.
func TestACheckBlockedByAnotherPullRequestIsDeclaredByTheSteward(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, author, loop := blockedCheckFixture(t)
	long := "It needs #12's schema.\n\n" + strings.Repeat("é", 400)
	task, declared, err := f.engine.AnswerBlockedCheck(ctx, author, "k-5-go", long, "merged:Acme/Widget#12")
	f.ok(err)
	if task != "own-wr-1" || declared.TaskID != "b" || declared.Source != WorkFromSteward || declared.DeclaredBy != loop || declared.Target != "acme/widget#12" ||
		!strings.HasPrefix(declared.Reason, "It needs #12's schema. é") || !strings.HasSuffix(declared.Reason, "…") || len(declared.Reason) > maxConditionReason {
		t.Errorf("on %s: %+v", task, declared)
	}
	item, err := f.db.GetHandoffReviewItem(ctx, "own-wr-1", "k-5-go")
	if err != nil || item.Answer != AnswerReplied || item.AnswerNote != long {
		t.Errorf("answered %+v, %v", item, err)
	}
	if rows, err := f.db.ListWorkConditions(ctx, []string{"a", "b", "c"}); err != nil || len(rows) != 1 {
		t.Errorf("stand %+v, %v", rows, err)
	}
	// The author's agent may clear what the steward declared of its own card
	// alone.
	agent, err := f.engine.AgentCaller(ctx, "ex-a")
	f.ok(err)
	if err := f.engine.ClearCondition(ctx, agent, "b", declared.ID); !errors.Is(err, ErrConditionNotAllowed) {
		t.Errorf("the author clears another card's: %v", err)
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
		{author, "k-5-go", "x", "closed:c", ErrConditionInvalid, "merged:"},
		{author, "k-5-go", "x", "merged:nope", ErrConditionInvalid, "nope"},
		{author, "k-5-go", "x", "merged:acme/widget#13", ErrConditionCycle, "d waits for #5"},
		{author, "k-5-go", "x", "merged:acme/widget#5", ErrConditionCycle, "#5"},
		{author, "k-5-go", " ", "merged:acme/widget#12", nil, "text"},
		{author, "c-1", "x", "merged:acme/widget#12", ErrConditionInvalid, "failing check"},
		{author, "k-9-go", "x", "merged:acme/widget#12", ErrConditionNotAllowed, "#9"},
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
	// The operator's answer for the loop is the operator's declaration.
	_, declared, err := f.engine.AnswerBlockedCheck(ctx, ReviewAnswerer{TaskID: "own-wr-1", Operator: true}, "k-4-go", "its schema", "merged:acme/widget#12")
	f.ok(err)
	if declared.TaskID != "a" || declared.Source != WorkFromOperator || declared.DeclaredBy != WorkFromOperator {
		t.Errorf("the operator: %+v", declared)
	}
}
