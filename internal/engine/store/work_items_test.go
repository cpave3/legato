package store

import (
	"context"
	"testing"
	"time"
)

func TestWorkItemsAreWrittenWithOneRevisionAndLogged(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	item := func(id, state string) WorkItemRow {
		return WorkItemRow{TaskID: id, State: state, Lane: "moving", Reason: "r", Rule: "x", ResultJSON: `{}`, SourcesJSON: `[]`, AsOf: at.Format(time.RFC3339)}
	}
	apply := func(write WorkItemsWrite) int64 {
		t.Helper()
		revision, err := s.ApplyWorkItems(ctx, write)
		if err != nil {
			t.Fatal(err)
		}
		return revision
	}
	first := apply(WorkItemsWrite{Changed: []WorkItemRow{item("a", "building"), item("b", "building")},
		Log: []WorkStateChange{{TaskID: "a", ToState: "building", Reason: "r", Cause: "sweep", At: at.Format(time.RFC3339)}}})
	second := apply(WorkItemsWrite{Changed: []WorkItemRow{item("a", "landing")}, Gone: []string{"b"},
		Log: []WorkStateChange{{TaskID: "a", FromState: "building", ToState: "landing", Cause: "agent died", At: at.Add(time.Minute).Format(time.RFC3339)}}})
	if second != first+1 {
		t.Fatalf("revisions %d then %d, want one more", first, second)
	}
	if same := apply(WorkItemsWrite{Log: []WorkStateChange{{TaskID: "c", ToState: "parked", At: at.Format(time.RFC3339)}}}); same != second {
		t.Fatalf("a log alone gave revision %d, want %d still", same, second)
	}
	if log, err := s.ListWorkStateLog(ctx, "c", 10); err != nil || len(log) != 1 {
		t.Fatalf("a log alone kept %+v, %v", log, err)
	}
	if same := apply(WorkItemsWrite{}); same != second {
		t.Fatalf("a write of nothing gave revision %d, want %d still", same, second)
	}
	rows, err := s.ListWorkItems(ctx, nil)
	if err != nil || len(rows) != 1 || rows[0].TaskID != "a" || rows[0].State != "landing" || rows[0].Revision != second {
		t.Fatalf("items = %+v, %v; want a, landing, at revision %d", rows, err, second)
	}
	// The revision goes on from the last, though the rows that had it are gone.
	if third := apply(WorkItemsWrite{Gone: []string{"a"}}); third != second+1 {
		t.Fatalf("revision %d after the last row went, want %d", third, second+1)
	}
	log, err := s.ListWorkStateLog(ctx, "a", 10)
	if err != nil || len(log) != 2 || log[0].ToState != "landing" || log[0].Cause != "agent died" || log[1].FromState != "" {
		t.Fatalf("log = %+v, %v; want the newest change first", log, err)
	}
	if err := s.PruneWorkStateLog(ctx, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if log, _ = s.ListWorkStateLog(ctx, "a", 10); len(log) != 1 || log[0].ToState != "landing" {
		t.Fatalf("log = %+v after pruning, want the later change only", log)
	}
}

// Settling writes nothing when nothing is to be settled: it takes no write
// lock, which another writer may hold.
func TestSettlingDisagreementsWritesOnlyWhatChanged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := testStorePath(t)
	open := func() *Store {
		s, err := New(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s, other := open(), open()
	at := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	if _, err := s.ApplyWorkItems(ctx, WorkItemsWrite{Changed: []WorkItemRow{{TaskID: "a", State: "building", ResultJSON: `{}`, SourcesJSON: `[]`, AsOf: at.Format(time.RFC3339)}}}); err != nil {
		t.Fatal(err)
	}
	stands := []WorkDisagreement{{TaskID: "a", Surface: "card", ItemSays: "x", SurfaceSays: "y", At: at.Format(time.RFC3339)}}
	if err := s.ApplyWorkDisagreements(ctx, nil, stands, at); err != nil {
		t.Fatal(err)
	}
	writer, err := other.db.Connx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	waits, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if err := s.SettleWorkDisagreements(waits, at, at.Add(-time.Hour)); err != nil {
		t.Errorf("with nothing to settle: %v", err)
	}
	if _, err := writer.ExecContext(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	// Its item goes: resolved, then dropped once it is old.
	if _, err := s.ApplyWorkItems(ctx, WorkItemsWrite{Gone: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	for _, before := range []time.Time{at.Add(-time.Hour), at.Add(time.Hour)} {
		if err := s.SettleWorkDisagreements(ctx, at, before); err != nil {
			t.Fatal(err)
		}
		rows, err := s.ListWorkDisagreements(ctx, false, 10)
		if kept := before.Before(at); err != nil || (len(rows) == 1) != kept || kept && rows[0].ResolvedAt == "" {
			t.Errorf("settled before %s: %+v, %v", before, rows, err)
		}
	}
}
