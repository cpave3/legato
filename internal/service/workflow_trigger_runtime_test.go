package service

import (
	"context"
	"testing"
)

// A catch-up that fails at start (the database busy, say) is not given up:
// the schedule loop tries it again on its next tick, and the missed due
// times then run.
func TestAFailedStartupCatchUpIsTriedAgain(t *testing.T) {
	agents, s, _ := sandboxedService(t, &fakeBackend{})
	c, _ := catchUpFixture(t, agents, s)
	ctx := context.Background()
	before := len(workflowRuns(t, s))
	if _, err := s.DB().ExecContext(ctx, `ALTER TABLE workflow_trigger_requests RENAME TO workflow_trigger_requests_away`); err != nil {
		t.Fatal(err)
	}
	if c.catchUp(ctx) {
		t.Fatal("caught up with no trigger requests table")
	}
	if _, err := s.DB().ExecContext(ctx, `ALTER TABLE workflow_trigger_requests_away RENAME TO workflow_trigger_requests`); err != nil {
		t.Fatal(err)
	}
	if !c.catchUp(ctx) {
		t.Fatal("not caught up once the table is back")
	}
	if got := len(workflowRuns(t, s)); got != before+1 {
		t.Fatalf("runs = %d, want the caught-up one after %d", got, before)
	}
}
