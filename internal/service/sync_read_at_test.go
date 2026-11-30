package service

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A pull that worked records when the provider's tickets were read, for the
// work items whose tickets are from it; one that failed does not.
func TestSyncRecordsWhenTicketsWereRead(t *testing.T) {
	t.Parallel()
	svc, db, provider, _ := newTestSync(t)
	ctx := context.Background()
	read := func() time.Time {
		t.Helper()
		at, err := db.GetInstanceValue(ctx, ticketReadKey("jira"))
		if err != nil {
			t.Fatal(err)
		}
		return storeTime(at)
	}
	createSyncedTask(t, db, "TEST-1", "A ticket", "Backlog", "To Do", time.Now(), nil)
	provider.searchErr = errors.New("down")
	_, _ = svc.Sync(ctx)
	if at := read(); !at.IsZero() {
		t.Fatalf("a failed pull recorded %s", at)
	}
	provider.searchErr = nil
	if _, err := svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if age := time.Since(read()); age < 0 || age > time.Minute {
		t.Fatalf("read %s ago, want now", age)
	}
}
