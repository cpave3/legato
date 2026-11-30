package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// conditionStore is a store with cards, whose pull requests and conditions a
// test arranges.
func conditionStore(t *testing.T, cards ...string) *Store {
	t.Helper()
	db := newTestStore(t)
	for _, id := range cards {
		if err := db.CreateTask(context.Background(), Task{ID: id, Title: id, Status: "Doing", CreatedAt: "2026-11-30T00:00:00Z", UpdatedAt: "2026-11-30T00:00:00Z"}); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func mustExec(t *testing.T, db *Store, query string, args ...any) {
	t.Helper()
	if _, err := db.DB().Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func waitsOn(t *testing.T, db *Store, card, predicate, target string) {
	t.Helper()
	mustExec(t, db, `INSERT INTO work_conditions (task_id, predicate, target, source, reason, created_at) VALUES (?, ?, ?, 'agent', 'why', '2026-11-30T00:00:00Z')`, card, predicate, target)
}

// A running condition's card is named as it is: no letter of it stands for
// any other.
func TestTheMergesOfACardNamedLikeAnotherAreNotRead(t *testing.T) {
	t.Parallel()
	ctx, now := context.Background(), time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	db := conditionStore(t, "card", "a_c", "abc", "%")
	for i, id := range []string{"a_c", "abc", "%"} {
		pr := PRStatusRow{Repo: "o/r", Number: i + 1, State: "merged", Status: "{}", ReadAt: PRStatusTime(now.Add(-time.Hour))}
		if _, err := db.RecordPRStatus(ctx, pr); err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, `INSERT INTO work_links (kind, thread_id, task_id, via, updated_at) VALUES ('pr', ?, ?, 'branch', '')`, fmt.Sprintf("o/r#%d", i+1), id)
	}
	for _, tc := range []struct {
		target string
		want   []int
	}{{"abc@i", []int{2}}, {"a_c@i", []int{1}}, {"%@i", []int{3}}, {"a_c", nil}} {
		mustExec(t, db, `DELETE FROM work_conditions`)
		waitsOn(t, db, "card", "running", tc.target)
		rows, err := db.PRStatusesWithoutMerge(ctx, now, 10)
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		for _, row := range rows {
			got = append(got, row.Number)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: reads %v, want %v", tc.target, got, tc.want)
		}
	}
	mustExec(t, db, `UPDATE tasks SET archived_at = datetime('now') WHERE id = 'card'`)
	waitsOn(t, db, "card", "running", "abc@i")
	if rows, err := db.PRStatusesWithoutMerge(ctx, now, 10); err != nil || len(rows) != 0 {
		t.Errorf("for an archived card: %+v, %v", rows, err)
	}
}

// What only a condition waits for is read apart: one that is tracked by a
// card or held by a loop is read with theirs, and what an archived card waits
// for, by nothing.
func TestWhatOnlyAConditionWaitsForIsReadApart(t *testing.T) {
	t.Parallel()
	ctx, now := context.Background(), time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	db := conditionStore(t, "card", "gone", "tracker")
	kept := func(number int, state string, unsettled bool, age time.Duration) {
		t.Helper()
		if _, err := db.RecordPRStatus(ctx, PRStatusRow{Repo: "o/r", Number: number, State: state, Status: "{}", Unsettled: unsettled, ReadAt: PRStatusTime(now.Add(-age))}); err != nil {
			t.Fatal(err)
		}
	}
	tracked := func(number int, state string) {
		t.Helper()
		mustExec(t, db, `INSERT INTO task_branches (task_id, repo, branch, position, source, pr, added_at) VALUES ('tracker', 'O/r', ?, ?, 'agent', ?, '')`,
			fmt.Sprint("b", number), number, fmt.Sprintf(`{"pr_number":%d,"state":%q}`, number, state))
	}
	for number := 1; number <= 11; number++ {
		waitsOn(t, db, "card", "merged", fmt.Sprintf("o/r#%d", number))
	}
	kept(2, "open", false, 11*time.Minute)
	kept(3, "open", false, 9*time.Minute) // settled, and read within the poll
	kept(4, "open", true, time.Minute)    // checks run
	kept(5, "merged", false, time.Hour)
	tracked(6, "OPEN")
	tracked(7, "OPEN")
	kept(7, "open", false, time.Hour)
	tracked(8, "MERGED") // never read, and nothing else reads it
	mustExec(t, db, `INSERT INTO review_loops (id, owner_kind, host_task, repo, state, marker_key, created_at, updated_at) VALUES ('rl', 'run', 'tracker', 'O/R', 'open', 'm', '', '')`)
	mustExec(t, db, `INSERT INTO review_loop_prs (loop_id, number, position) VALUES ('rl', 9, 1)`)
	waitsOn(t, db, "card", "running", "o/r#50")
	waitsOn(t, db, "gone", "merged", "o/r#60")
	mustExec(t, db, `UPDATE tasks SET archived_at = datetime('now') WHERE id = 'gone'`)
	mustExec(t, db, `UPDATE work_conditions SET cleared_at = 'then' WHERE target = 'o/r#11'`)

	targets, err := db.DeclaredPRTargets(ctx, now, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(targets)
	if want := []string{"o/r#1", "o/r#10", "o/r#2", "o/r#4", "o/r#8"}; !slices.Equal(targets, want) {
		t.Errorf("reads %v apart, want %v", targets, want)
	}
	numbers := func(rows []PRStatusRow, err error) []int {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []int
		for _, row := range rows {
			out = append(out, row.Number)
		}
		return out
	}
	if got := numbers(db.PRStatusesDue(ctx, now, 10*time.Minute, 2)); !slices.Equal(got, []int{7}) {
		t.Errorf("due %v, want the tracked one alone", got)
	}
	if got := numbers(db.PRStatusesMissing(ctx, 2)); !slices.Equal(got, []int{6, 9}) {
		t.Errorf("missing %v, want the tracked and the loop's", got)
	}
}

// The conditions of an archived card, and what its row says it waits for,
// are none's.
func TestAnArchivedCardWaitsForNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := conditionStore(t, "gone", "card")
	for _, id := range []string{"gone", "card"} {
		waitsOn(t, db, id, "merged", "o/r#1")
		mustExec(t, db, `INSERT INTO work_items (task_id, state, rule, result_json, revision, as_of) VALUES (?, 'blocked', 'condition', '{"conditions":[{"predicate":"merged"}]}', 1, '')`, id)
	}
	mustExec(t, db, `UPDATE tasks SET archived_at = datetime('now') WHERE id = 'gone'`)
	for _, ids := range [][]string{nil, {"gone", "card"}} {
		if rows, err := db.ListWorkConditions(ctx, ids); err != nil || len(rows) != 1 || rows[0].TaskID != "card" {
			t.Errorf("of %v: %+v, %v", ids, rows, err)
		}
	}
	if rows, err := db.ListWaitingWorkItems(ctx); err != nil || len(rows) != 1 || rows[0].TaskID != "card" {
		t.Errorf("waiting %+v, %v", rows, err)
	}
}
