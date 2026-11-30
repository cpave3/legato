package store

import (
	"context"
	"testing"
	"time"
)

func statusRow(number int, head, status string, at time.Time) PRStatusRow {
	return PRStatusRow{Repo: "Acme/Widget", Number: number, Branch: "feature", Head: head, State: "open", Status: status, ReadAt: PRStatusTime(at)}
}

// The newest read of a pull request is the one kept, whoever read it and
// however they spell the repository.
func TestRecordPRStatusKeepsTheNewestRead(t *testing.T) {
	t.Parallel()
	s, ctx := newTestStore(t), context.Background()
	at := time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC)
	for _, step := range []struct {
		row     PRStatusRow
		changed bool
	}{
		{statusRow(7, "aaa", `{"v":1}`, at), true},
		{statusRow(7, "aaa", `{"v":1}`, at.Add(time.Minute)), false},
		{statusRow(7, "aaa", `{"v":0}`, at.Add(time.Second)), false}, // an older read, back late
		{statusRow(7, "bbb", `{"v":2}`, at.Add(2*time.Minute)), true},
	} {
		changed, err := s.RecordPRStatus(ctx, step.row)
		if err != nil || changed != step.changed {
			t.Fatalf("%+v: changed %v, %v", step.row, changed, err)
		}
	}
	rows, err := s.PRStatuses(ctx, "acme/widget", []int{7, 8})
	if err != nil || len(rows) != 1 || rows[7].Status != `{"v":2}` || rows[7].ReadAt != PRStatusTime(at.Add(2*time.Minute)) {
		t.Fatalf("%+v, %v", rows, err)
	}
}

// A push leaves the status stale until a read finds the new head, or GitHub
// has had two minutes to have it.
func TestAPushLeavesAPRStatusStaleUntilItIsReadAgain(t *testing.T) {
	t.Parallel()
	s, ctx := newTestStore(t), context.Background()
	at := time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC)
	record := func(head string, when time.Time) PRStatusRow {
		t.Helper()
		if _, err := s.RecordPRStatus(ctx, statusRow(7, head, `{"head":"`+head+`"}`, when)); err != nil {
			t.Fatal(err)
		}
		rows, err := s.PRStatuses(ctx, "acme/widget", []int{7})
		if err != nil {
			t.Fatal(err)
		}
		return rows[7]
	}
	record("aaa", at)
	if marked, err := s.MarkPRStatusStale(ctx, "acme/Widget", "feature", at.Add(time.Minute)); err != nil || len(marked) != 1 || marked[0] != 7 {
		t.Fatalf("marked %v, %v", marked, err)
	}
	if row := record("aaa", at.Add(59*time.Second)); row.StaleAt == "" {
		t.Fatal("a read begun before the push settled it")
	}
	if row := record("aaa", at.Add(61*time.Second)); row.StaleAt == "" {
		t.Fatal("the old head just after the push settled it")
	}
	if row := record("bbb", at.Add(62*time.Second)); row.StaleAt != "" {
		t.Fatal("the pushed head did not settle it")
	}
	if _, err := s.MarkPRStatusStale(ctx, "acme/widget", "feature", at.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if row := record("bbb", at.Add(5*time.Minute)); row.StaleAt != "" {
		t.Fatal("stale for ever when the push moved nothing")
	}
}

// What is due to be read again: an unsettled pull request soon, a settled
// one after the age given, one nothing follows never.
func TestPRStatusesDue(t *testing.T) {
	t.Parallel()
	s, ctx := newTestStore(t), context.Background()
	now := time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC)
	if err := s.CreateTask(ctx, Task{ID: "T-1", Title: "t", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	for number, c := range map[int]struct {
		unsettled, tracked bool
		age                time.Duration
	}{1: {true, true, time.Minute}, 2: {false, true, time.Minute}, 3: {false, true, 11 * time.Minute}, 4: {true, false, time.Hour}, 5: {true, true, 10 * time.Second}} {
		branch := "b" + string(rune('0'+number))
		row := statusRow(number, "aaa", "{}", now.Add(-c.age))
		row.Branch, row.Unsettled = branch, c.unsettled
		if _, err := s.RecordPRStatus(ctx, row); err != nil {
			t.Fatal(err)
		}
		if !c.tracked {
			continue
		}
		if _, err := s.TrackTaskBranches(ctx, "T-1", []BranchRef{{Repo: "acme/widget", Branch: branch}}, "api"); err != nil {
			t.Fatal(err)
		}
		if err := s.SetTaskBranchPR(ctx, "T-1", "acme/widget", branch, &PRMeta{PRNumber: number}); err != nil {
			t.Fatal(err)
		}
	}
	// An open pull request tied to no work is still read: its card may have
	// gone. One that nothing links is not.
	if err := s.ApplyWorkLinks(ctx, []WorkLink{{Kind: WorkLinkPR, ThreadID: "acme/widget#4"}}, nil, now); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.PRStatusesDue(ctx, now, 10*time.Minute, 20); err != nil || len(rows) != 2 {
		t.Fatalf("an untied pull request that is no bot's is read: %+v, %v", rows, err)
	}
	bot := statusRow(4, "aaa", `{"author":"legato-author[bot]"}`, now.Add(-30*time.Minute))
	bot.Branch = "b4"
	if _, err := s.RecordPRStatus(ctx, bot); err != nil {
		t.Fatal(err)
	}
	rows, err := s.PRStatusesDue(ctx, now, 10*time.Minute, 20)
	if err != nil || len(rows) != 3 || rows[2].Number != 4 {
		t.Fatalf("%+v, %v", rows, err)
	}
	if err := s.ApplyWorkLinks(ctx, nil, []WorkLink{{Kind: WorkLinkPR, ThreadID: "acme/widget#4"}}, now); err != nil {
		t.Fatal(err)
	}
	rows, err = s.PRStatusesDue(ctx, now, 10*time.Minute, 20)
	if err != nil || len(rows) != 2 || rows[0].Number != 3 || rows[1].Number != 1 {
		t.Fatalf("%+v, %v", rows, err)
	}
}
