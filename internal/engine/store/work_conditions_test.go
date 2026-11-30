package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestAWorkConditionStandsUntilItIsCleared(t *testing.T) {
	t.Parallel()
	ctx, db := context.Background(), conditionStore(t, "a", "b")
	at := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	put := func(task, target, reason string) WorkConditionRow {
		t.Helper()
		row, _, err := db.DeclareWorkCondition(ctx, WorkConditionRow{TaskID: task, Predicate: "merged", Target: target, Source: "agent", DeclaredBy: task, Reason: reason, CreatedAt: at.Format(time.RFC3339)}, 20, nil)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	standing := func(ids []string) []WorkConditionRow {
		t.Helper()
		rows, err := db.ListWorkConditions(ctx, ids)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	first := put("a", "o/r#1", "why")
	if first.ID == 0 || first.ClearedAt != "" || first.Reason != "why" {
		t.Fatalf("put %+v", first)
	}
	if again := put("a", "o/r#1", "again"); again != first {
		t.Errorf("the same condition again is %+v, want the one that stands", again)
	}
	put("b", "o/r#1", "why")
	if got := standing([]string{"a"}); len(got) != 1 || got[0] != first {
		t.Errorf("of a: %+v", got)
	}
	if got := standing(nil); len(got) != 2 {
		t.Errorf("%d standing, want 2", len(got))
	}
	if err := db.ClearWorkCondition(ctx, first.ID, "operator", at); err != nil {
		t.Fatal(err)
	}
	if err := db.ClearWorkCondition(ctx, first.ID, "operator", at); !errors.Is(err, ErrNotFound) {
		t.Errorf("cleared twice: %v", err)
	}
	cleared, err := db.GetWorkCondition(ctx, first.ID)
	if err != nil || cleared.ClearedAt != at.Format(time.RFC3339) || cleared.ClearedBy != "operator" {
		t.Errorf("cleared: %+v, %v", cleared, err)
	}
	second := put("a", "o/r#1", "once more")
	if second.ID == first.ID {
		t.Error("a cleared condition stands again")
	}

	// A write that only clears is made, and is no revision of the items.
	if revision, err := db.ApplyWorkItems(ctx, WorkItemsWrite{Met: []int64{second.ID}, MetAt: at}); err != nil || revision != 0 {
		t.Errorf("revision %d, %v", revision, err)
	}
	if met, _ := db.GetWorkCondition(ctx, second.ID); met == nil || met.ClearedBy != WorkConditionMet {
		t.Errorf("met: %+v", met)
	}
	if err := db.DeleteTask(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if got := standing(nil); len(got) != 0 {
		t.Errorf("of a deleted card: %+v", got)
	}
}

// No more stand on a card than may, however many are declared at once; one
// that stands already is none more.
func TestNoMoreConditionsStandThanMay(t *testing.T) {
	t.Parallel()
	ctx, db := context.Background(), conditionStore(t, "a", "b")
	declare := func(task, target string) error {
		_, _, err := db.DeclareWorkCondition(ctx, WorkConditionRow{TaskID: task, Predicate: "merged", Target: target, Source: "agent", Reason: "why", CreatedAt: "now"}, 3, nil)
		return err
	}
	if err := declare("b", "o/r#1"); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 8)
	for n := range 8 {
		go func() { errs <- declare("a", fmt.Sprintf("o/r#%d", n)) }()
	}
	full := 0
	for range 8 {
		switch err := <-errs; {
		case errors.Is(err, ErrWorkConditionsFull):
			full++
		case err != nil:
			t.Error(err)
		}
	}
	rows, err := db.ListWorkConditions(ctx, []string{"a"})
	if err != nil || len(rows) != 3 || full != 5 {
		t.Fatalf("%d stand, %d refused, %v", len(rows), full, err)
	}
	if err := declare("a", rows[0].Target); err != nil {
		t.Errorf("one that stands: %v", err)
	}
}

// A standing condition is taken over by whom it gives way to, and undone to
// what it was.
func TestAStandingConditionIsTakenOver(t *testing.T) {
	t.Parallel()
	ctx, db := context.Background(), conditionStore(t, "a")
	row := func(source string) WorkConditionRow {
		return WorkConditionRow{TaskID: "a", Predicate: "merged", Target: "o/r#1", Source: source, DeclaredBy: source + "-1", Reason: source + " says", CreatedAt: "by " + source}
	}
	over := func(standing WorkConditionRow) bool { return standing.Source == "agent" }
	declare := func(source string) (WorkConditionRow, *WorkConditionRow) {
		t.Helper()
		kept, before, err := db.DeclareWorkCondition(ctx, row(source), 20, over)
		if err != nil {
			t.Fatal(err)
		}
		return kept, before
	}
	standing := func() []WorkConditionRow {
		t.Helper()
		rows, err := db.ListWorkConditions(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	first, before := declare("agent")
	if before != nil {
		t.Fatalf("stood before: %+v", before)
	}
	taken, before := declare("operator")
	want := first
	want.Source, want.DeclaredBy, want.Reason = "operator", "operator-1", "operator says"
	if taken != want || before == nil || *before != first {
		t.Errorf("taken over as %+v from %+v, want %+v from %+v", taken, before, want, first)
	}
	if again, before := declare("reeve"); again != want || before == nil || *before != want {
		t.Errorf("kept as %+v from %+v, want %+v", again, before, want)
	}
	if err := db.UndoWorkCondition(ctx, taken, &first); err != nil {
		t.Fatal(err)
	}
	if got := standing(); len(got) != 1 || got[0] != first {
		t.Errorf("undone to %+v, want %+v", got, first)
	}
	if err := db.UndoWorkCondition(ctx, first, nil); err != nil {
		t.Fatal(err)
	}
	if got := standing(); len(got) != 0 {
		t.Errorf("undone to %+v, want none", got)
	}
}

// Cleared conditions go with the log; those that stand stay.
func TestClearedConditionsArePruned(t *testing.T) {
	t.Parallel()
	ctx, db := context.Background(), conditionStore(t, "a")
	at := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	for n, cleared := range []string{"", at.Format(time.RFC3339), at.Add(-time.Second).Format(time.RFC3339)} {
		waitsOn(t, db, "a", "merged", fmt.Sprintf("o/r#%d", n))
		mustExec(t, db, `UPDATE work_conditions SET cleared_at = ? WHERE target = ?`, cleared, fmt.Sprintf("o/r#%d", n))
	}
	if err := db.PruneWorkConditions(ctx, at); err != nil {
		t.Fatal(err)
	}
	var left []string
	if err := db.DB().Select(&left, `SELECT target FROM work_conditions ORDER BY id`); err != nil || len(left) != 2 || left[0] != "o/r#0" || left[1] != "o/r#1" {
		t.Errorf("left %v, %v", left, err)
	}
}
