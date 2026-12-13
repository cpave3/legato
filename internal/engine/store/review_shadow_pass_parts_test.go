package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// shadowPassOfParts writes a shadow pass of the variant scoped with parts
// part rows, each reviewing as execution ex-<id>-<n>.
func shadowPassOfParts(t *testing.T, s *Store, id string, pass int, state string, parts int) {
	t.Helper()
	ctx := context.Background()
	p := ReviewShadowPass{ID: id, TrialID: "et-1", LoopID: "rl-1", Pass: pass, VariantName: "scoped", State: state}
	if err := s.InsertReviewShadowPass(ctx, p); err != nil {
		t.Fatal(err)
	}
	var rows []ReviewShadowPassPart
	for n := 1; n <= parts; n++ {
		rows = append(rows, ReviewShadowPassPart{Part: n, Slot: "review-shadow-scoped-" + string(rune('0'+n)), Group: `{"name":"g"}`,
			State: "reviewing", ExecutionID: id + "-ex-" + string(rune('0'+n)), Prompt: "Review part."})
	}
	if parts > 0 {
		if err := s.SetReviewShadowPassParts(ctx, id, rows); err != nil {
			t.Fatal(err)
		}
	}
}

// LEG-1100: a shadow pass whose preset partitions keeps its parts, each
// found by its reviewer's execution, which finds the pass too.
func TestAShadowPassKeepsItsPartsFoundByTheirReviewers(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	reviewShadowTrial(t, s, "et-1", "presets", "rl-1", "scoped")
	shadowPassOfParts(t, s, "rsp-1", 1, ReviewShadowReviewing, 2)
	parts, err := s.ReviewShadowPassParts(ctx, "rsp-1")
	if err != nil || len(parts) != 2 || parts[0].Part != 1 || parts[1].Slot != "review-shadow-scoped-2" || parts[1].Prompt != "Review part." {
		t.Fatalf("parts = %+v, %v", parts, err)
	}
	parts[1].State, parts[1].Submission = "submitted", `{"summary":"ok"}`
	if err := s.UpdateReviewShadowPassPart(ctx, "rsp-1", parts[1]); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateReviewShadowPassPart(ctx, "rsp-1", ReviewShadowPassPart{Part: 9}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a part the pass lacks: %v", err)
	}
	got, err := s.ReviewShadowPassOfExecution(ctx, "rsp-1-ex-2")
	if err != nil || got.ID != "rsp-1" {
		t.Fatalf("the pass of part 2's reviewer = %+v, %v", got, err)
	}
	if parts, _ := s.ReviewShadowPassParts(ctx, "rsp-1"); parts[1].State != "submitted" || parts[1].Submission != `{"summary":"ok"}` {
		t.Fatalf("part 2 = %+v", parts[1])
	}
	if parts, err := s.ReviewShadowPassParts(ctx, "rsp-9"); err != nil || len(parts) != 0 {
		t.Fatalf("a pass with none: %+v, %v", parts, err)
	}
}

// Every part counts toward the eval's budget: a shadow pass of three
// parts in flight holds three evals.max_concurrent places and counts as
// three trials; a pass of one part counts as one, a skipped one as none.
func TestEachShadowPartHoldsAPlaceAndCountsAsATrial(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	reviewShadowTrial(t, s, "et-1", "presets", "rl-1", "scoped")
	shadowPassOfParts(t, s, "rsp-1", 1, ReviewShadowCaptured, 3)
	shadowPassOfParts(t, s, "rsp-2", 2, ReviewShadowReviewing, 3)
	shadowPassOfParts(t, s, "rsp-3", 3, ReviewShadowStarting, 0)
	shadowPassOfParts(t, s, "rsp-4", 4, ReviewShadowSkipped, 0)
	if n, err := s.ActiveEvalTrials(ctx); err != nil || n != 4 {
		t.Fatalf("active = %d, %v; want pass 2's three parts and pass 3", n, err)
	}
	now := time.Now()
	if n, err := s.EvalTrialsStartedBetween(ctx, "presets", now.Add(-time.Hour), now.Add(time.Hour)); err != nil || n != 7 {
		t.Fatalf("started = %d, %v; want 3 + 3 + 1", n, err)
	}
}

// Each part's reviewer's tokens count against its eval.
func TestAShadowPartsTokensCountAgainstItsEval(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	reviewShadowTrial(t, s, "et-1", "presets", "rl-1", "scoped")
	shadowPassOfParts(t, s, "rsp-1", 1, ReviewShadowReviewing, 2)
	at := time.Now().UTC()
	for _, execution := range []string{"rsp-1-ex-1", "rsp-1-ex-2", "ex-real"} {
		if err := s.AddUsageSpan(ctx, UsageSpan{ExecutionID: execution, StartedAt: at.Add(-time.Minute), Role: UsageRoleReviewer, Tool: "claude-code"}); err != nil {
			t.Fatal(err)
		}
		if err := s.RecordUsageEvents(ctx, []UsageEvent{{ExecutionID: execution, At: at, Tool: "claude-code", Model: "m", RequestID: execution,
			InputTokens: 60, OutputTokens: 40}}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.EvalTrialTokensBetween(ctx, "presets", at.Add(-time.Hour), at.Add(time.Hour)); err != nil || n != 200 {
		t.Fatalf("tokens = %d, %v; want both parts' 200", n, err)
	}
}

// A shadow pass of parts is failed when a part still reviewing has no
// running reviewer; a part that submitted and ended does not fail it.
func TestAShadowPassFailsWhenAPartsReviewerIsGone(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	reviewShadowTrial(t, s, "et-1", "presets", "rl-1", "scoped")
	now := time.Now().UTC()
	for _, id := range []string{"rsp-1-ex-1", "rsp-2-ex-1", "rsp-2-ex-2"} {
		if err := s.CreateExecution(ctx, Execution{ID: id, Kind: ExecutionInteractive, Status: ExecutionRunning, StartedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	// rsp-1: part 1 runs, part 2's reviewer is gone. rsp-2: both run.
	// rsp-3: part 1 submitted and ended, part 2 runs.
	shadowPassOfParts(t, s, "rsp-1", 1, ReviewShadowReviewing, 2)
	shadowPassOfParts(t, s, "rsp-2", 2, ReviewShadowReviewing, 2)
	shadowPassOfParts(t, s, "rsp-3", 3, ReviewShadowReviewing, 2)
	if err := s.CreateExecution(ctx, Execution{ID: "rsp-3-ex-2", Kind: ExecutionInteractive, Status: ExecutionRunning, StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateReviewShadowPassPart(ctx, "rsp-3", ReviewShadowPassPart{Part: 1, State: "submitted", ExecutionID: "rsp-3-ex-1"}); err != nil {
		t.Fatal(err)
	}
	n, err := s.FailInterruptedReviewShadowPasses(ctx, "reviewer_exited", time.Time{})
	if err != nil || n != 1 {
		t.Fatalf("failed = %d, %v; want rsp-1", n, err)
	}
	for id, state := range map[string]string{"rsp-1": ReviewShadowFailed, "rsp-2": ReviewShadowReviewing, "rsp-3": ReviewShadowReviewing} {
		if p, err := s.GetReviewShadowPass(ctx, id); err != nil || p.State != state {
			t.Fatalf("%s = %+v, %v; want %s", id, p, err, state)
		}
	}
}
