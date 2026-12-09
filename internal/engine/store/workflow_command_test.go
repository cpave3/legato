package store

import (
	"errors"
	"testing"
	"time"
)

// Of the hosts that try to run a command.run attempt, one claims it; the
// claim says until when its command may run, and which clone it made.
func TestOneHostClaimsACommandAttempt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := t.Context()
	now := time.UnixMilli(1_000_000)
	until := now.Add(11 * time.Minute)
	won, err := s.ClaimWorkflowCommand(ctx, "wa-1", "host-a", now, until)
	if err != nil || !won {
		t.Fatalf("first claim = %v, %v", won, err)
	}
	if won, err := s.ClaimWorkflowCommand(ctx, "wa-1", "host-b", now, until); err != nil || won {
		t.Fatalf("second claim = %v, %v; want lost", won, err)
	}
	if err := s.SetWorkflowCommandClone(ctx, "wa-1", 42); err != nil {
		t.Fatal(err)
	}
	claim, err := s.GetWorkflowCommandClaim(ctx, "wa-1")
	if err != nil {
		t.Fatal(err)
	}
	if claim.Holder != "host-a" || !claim.Expires.Equal(until) || claim.CloneID != 42 {
		t.Fatalf("claim = %+v", claim)
	}
	if _, err := s.GetWorkflowCommandClaim(ctx, "wa-2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing claim err = %v, want ErrNotFound", err)
	}
	// Claims of attempts no longer waiting go.
	if err := s.PruneWorkflowCommandClaims(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetWorkflowCommandClaim(ctx, "wa-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after prune err = %v, want ErrNotFound", err)
	}
}
