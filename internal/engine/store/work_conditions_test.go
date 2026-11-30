package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAWorkConditionStandsUntilItIsCleared(t *testing.T) {
	t.Parallel()
	ctx, db := context.Background(), newTestStore(t)
	for _, id := range []string{"a", "b"} {
		if err := db.CreateTask(ctx, Task{ID: id, Title: id, Status: "Doing", CreatedAt: "2026-11-30T00:00:00Z", UpdatedAt: "2026-11-30T00:00:00Z"}); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	put := func(task, target, reason string) WorkConditionRow {
		t.Helper()
		row, err := db.PutWorkCondition(ctx, WorkConditionRow{TaskID: task, Predicate: "merged", Target: target, Source: "agent", DeclaredBy: task, Reason: reason, CreatedAt: at.Format(time.RFC3339)})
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
