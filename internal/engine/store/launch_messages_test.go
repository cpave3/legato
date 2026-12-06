package store

import (
	"context"
	"testing"
	"time"
)

// A launch message whose owner stopped beating, or never beat, is orphaned;
// one whose owner beats, or that the asker owns, is not (LEG-871).
func TestOrphanedLaunchMessagesAreThoseOfOwnersThatStoppedBeating(t *testing.T) {
	t.Parallel()
	db, err := New(testStorePath(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for _, m := range []LaunchMessage{
		{ExecutionID: "ex-live", TaskID: "a", TmuxSession: "legato-a", Message: "go", Owner: "live"},
		{ExecutionID: "ex-dead", TaskID: "b", TmuxSession: "legato-b", Message: "go", Owner: "dead"},
		{ExecutionID: "ex-dead", Position: 1, TaskID: "b", TmuxSession: "legato-b", Message: "then this", Owner: "dead"},
		{ExecutionID: "ex-never", TaskID: "c", TmuxSession: "legato-c", Message: "go", Owner: "never"},
		{ExecutionID: "ex-mine", TaskID: "d", TmuxSession: "legato-d", Message: "go", Owner: "me"},
	} {
		if err := db.InsertLaunchMessages(ctx, []LaunchMessage{m}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.TouchLaunchOwner(ctx, "dead", now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.TouchLaunchOwner(ctx, "live", now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	// A second beat moves the owner's time on.
	if err := db.TouchLaunchOwner(ctx, "live", now); err != nil {
		t.Fatal(err)
	}

	orphaned, err := db.ListOrphanedLaunchMessages(ctx, "me", now.Add(-15*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range orphaned {
		got = append(got, m.ExecutionID+"/"+m.Message)
	}
	want := []string{"ex-dead/go", "ex-dead/then this", "ex-never/go"}
	if len(got) != len(want) {
		t.Fatalf("orphaned = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("orphaned = %v, want %v", got, want)
		}
	}
}

// Owners that stopped beating and own nothing are forgotten; one that still
// owns a message is kept, so its message stays orphaned rather than unknown.
func TestPruneLaunchOwnersKeepsOwnersOfPendingMessages(t *testing.T) {
	t.Parallel()
	db, err := New(testStorePath(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	if err := db.InsertLaunchMessages(ctx, []LaunchMessage{{ExecutionID: "ex", TaskID: "a", TmuxSession: "legato-a", Message: "go", Owner: "holder"}}); err != nil {
		t.Fatal(err)
	}
	for owner, at := range map[string]time.Time{"gone": now.Add(-time.Hour), "holder": now.Add(-time.Hour), "fresh": now} {
		if err := db.TouchLaunchOwner(ctx, owner, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.PruneLaunchOwners(ctx, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	var owners []string
	if err := db.db.SelectContext(ctx, &owners, `SELECT owner FROM launch_owners ORDER BY owner`); err != nil {
		t.Fatal(err)
	}
	if len(owners) != 2 || owners[0] != "fresh" || owners[1] != "holder" {
		t.Fatalf("owners = %v, want fresh and holder", owners)
	}
}
