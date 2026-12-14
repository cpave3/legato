package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func reviewShadowTrial(t *testing.T, s *Store, id, eval, loop, variant string) EvalTrial {
	t.Helper()
	trial := EvalTrial{ID: id, EvalName: eval, EvalJSON: "{}", EvalDigest: "d", Mode: EvalTrialReviewShadow, VariantName: variant,
		PrimaryRunID: "wr-1", ReviewLoopID: loop, Status: EvalTrialApplied}
	if err := s.InsertEvalTrial(context.Background(), trial); err != nil {
		t.Fatal(err)
	}
	return trial
}

// One shadow review per eval, real loop and variant; another variant, or
// another loop, is a trial of its own.
func TestAShadowReviewIsOnePerEvalLoopAndVariant(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	reviewShadowTrial(t, s, "et-1", "presets", "rl-1", "scoped")
	reviewShadowTrial(t, s, "et-2", "presets", "rl-1", "strict")
	reviewShadowTrial(t, s, "et-3", "presets", "rl-2", "scoped")
	again := EvalTrial{ID: "et-4", EvalName: "presets", EvalJSON: "{}", Mode: EvalTrialReviewShadow, VariantName: "scoped",
		PrimaryRunID: "wr-1", ReviewLoopID: "rl-1", Status: EvalTrialApplied}
	if err := s.InsertEvalTrial(ctx, again); !errors.Is(err, ErrEvalTrialExists) {
		t.Fatalf("a second shadow review of the loop: %v", err)
	}
	got, err := s.ReviewShadowTrialOf(ctx, "presets", "rl-1", "scoped")
	if err != nil || got.ID != "et-1" || got.ReviewLoopID != "rl-1" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := s.ReviewShadowTrialOf(ctx, "presets", "rl-9", "scoped"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a loop with none: %v", err)
	}
}

func TestAShadowPassIsWrittenOncePerPassAndCarriesItsReview(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	reviewShadowTrial(t, s, "et-1", "presets", "rl-1", "scoped")
	p := ReviewShadowPass{ID: "rsp-1", TrialID: "et-1", LoopID: "rl-1", Pass: 1, VariantName: "scoped", State: ReviewShadowStarting,
		Pins: `[{"number":7}]`}
	if err := s.InsertReviewShadowPass(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.ID = "rsp-2"
	if err := s.InsertReviewShadowPass(ctx, p); !errors.Is(err, ErrReviewShadowPassExists) {
		t.Fatalf("a second shadow pass 1: %v", err)
	}
	if err := s.SetReviewShadowPassPlan(ctx, "rsp-1", 0, `{"agent":"codex"}`, `{"preset":"scoped"}`, "Review #7."); err != nil {
		t.Fatal(err)
	}
	if err := s.StartReviewShadowPass(ctx, "rsp-1", "ex-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetReviewShadowSubmission(ctx, "rsp-1", `{"summary":"ok"}`); err != nil {
		t.Fatal(err)
	}
	if err := s.CaptureReviewShadowReview(ctx, "rsp-1", `{"event":"APPROVE"}`); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReviewShadowPassOf(ctx, "et-1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != ReviewShadowCaptured || got.ExecutionID != "ex-1" || got.ReviewerSettings != `{"agent":"codex"}` ||
		deref(got.Manifest) != `{"preset":"scoped"}` || deref(got.Prompt) != "Review #7." ||
		deref(got.Submission) != `{"summary":"ok"}` || deref(got.Review) != `{"event":"APPROVE"}` || got.Pins != `[{"number":7}]` {
		t.Fatalf("got %+v", got)
	}
	list, err := s.ReviewShadowPassesOfLoop(ctx, "rl-1")
	if err != nil || len(list) != 1 || list[0].ID != "rsp-1" {
		t.Fatalf("the loop's shadow passes: %+v, %v", list, err)
	}
}

// A shadow pass that starts or reviews holds an evals.max_concurrent
// place, and counts as a trial of its eval started that day; one skipped,
// captured or failed holds none, and a skipped one spent nothing. The
// shadow review's own row, which has no run, holds no place.
func TestShadowPassesInFlightHoldPlacesAndCountAsTrials(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	reviewShadowTrial(t, s, "et-1", "presets", "rl-1", "scoped")
	for i, state := range []string{ReviewShadowStarting, ReviewShadowReviewing, ReviewShadowCaptured, ReviewShadowFailed, ReviewShadowSkipped} {
		p := ReviewShadowPass{ID: "rsp-" + state, TrialID: "et-1", LoopID: "rl-1", Pass: i + 1, VariantName: "scoped", State: state}
		if err := s.InsertReviewShadowPass(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.ActiveEvalTrials(ctx); err != nil || n != 2 {
		t.Fatalf("active = %d, %v; want the starting and the reviewing pass", n, err)
	}
	now := time.Now()
	if n, err := s.EvalTrialsStartedBetween(ctx, "presets", now.Add(-time.Hour), now.Add(time.Hour)); err != nil || n != 4 {
		t.Fatalf("started = %d, %v; want every pass but the skipped one", n, err)
	}
	if n, err := s.EvalTrialsStartedBetween(ctx, "other", now.Add(-time.Hour), now.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("another eval's = %d, %v", n, err)
	}
}

// A shadow pass an earlier process left starting (made before the sweep's
// time), or reviewing with no reviewer still running, is failed by the
// sweep and holds no place; one starting since, one whose reviewer runs,
// and one that ended, are left alone.
func TestSweepFailsShadowPassesLeftByAnEarlierProcess(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	reviewShadowTrial(t, s, "et-1", "presets", "rl-1", "scoped")
	now := time.Now().UTC()
	for _, e := range []Execution{
		{ID: "ex-live", Kind: ExecutionInteractive, Status: ExecutionRunning, StartedAt: now},
		{ID: "ex-done", Kind: ExecutionInteractive, Status: ExecutionSucceeded, StartedAt: now, EndedAt: &now},
	} {
		if err := s.CreateExecution(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	rows := []ReviewShadowPass{
		{ID: "rsp-starting", State: ReviewShadowStarting},
		{ID: "rsp-no-reviewer", State: ReviewShadowReviewing},
		{ID: "rsp-ended", State: ReviewShadowReviewing, ExecutionID: "ex-done"},
		{ID: "rsp-gone", State: ReviewShadowReviewing, ExecutionID: "ex-missing"},
		{ID: "rsp-live", State: ReviewShadowReviewing, ExecutionID: "ex-live"},
		{ID: "rsp-captured", State: ReviewShadowCaptured},
		{ID: "rsp-ours", State: ReviewShadowStarting, CreatedMs: now.Add(time.Minute).UnixMilli()},
	}
	for i, p := range rows {
		p.TrialID, p.LoopID, p.Pass, p.VariantName = "et-1", "rl-1", i+1, "scoped"
		if p.CreatedMs == 0 {
			p.CreatedMs = now.Add(-time.Minute).UnixMilli()
		}
		if err := s.InsertReviewShadowPass(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.FailInterruptedReviewShadowPasses(ctx, "interrupted", now)
	if err != nil || n != 4 {
		t.Fatalf("swept = %d, %v; want 4", n, err)
	}
	want := map[string]string{"rsp-starting": ReviewShadowFailed, "rsp-no-reviewer": ReviewShadowFailed, "rsp-ended": ReviewShadowFailed,
		"rsp-gone": ReviewShadowFailed, "rsp-live": ReviewShadowReviewing, "rsp-captured": ReviewShadowCaptured, "rsp-ours": ReviewShadowStarting}
	for id, state := range want {
		p, err := s.GetReviewShadowPass(ctx, id)
		if err != nil || p.State != state {
			t.Fatalf("%s = %+v, %v; want %s", id, p, err, state)
		}
		if state == ReviewShadowFailed && p.Reason != "interrupted" {
			t.Fatalf("%s reason = %q", id, p.Reason)
		}
	}
	if n, err := s.ActiveEvalTrials(ctx); err != nil || n != 2 {
		t.Fatalf("active = %d, %v; want the live reviewer's and the one starting since", n, err)
	}
}

// A shadow reviewer's submission finds its shadow pass by the reviewer's
// execution (LEG-1092); an execution that reviews no shadow pass finds
// none.
func TestAShadowPassIsFoundByItsReviewersExecution(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	reviewShadowTrial(t, s, "et-1", "presets", "rl-1", "scoped")
	for i, p := range []ReviewShadowPass{{ID: "rsp-1", ExecutionID: "ex-1"}, {ID: "rsp-2", ExecutionID: "ex-2"}} {
		p.TrialID, p.LoopID, p.Pass, p.VariantName, p.State = "et-1", "rl-1", i+1, "scoped", ReviewShadowReviewing
		if err := s.InsertReviewShadowPass(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ReviewShadowPassOfExecution(ctx, "ex-2")
	if err != nil || got.ID != "rsp-2" {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, none := range []string{"ex-9", ""} {
		if _, err := s.ReviewShadowPassOfExecution(ctx, none); !errors.Is(err, ErrNotFound) {
			t.Fatalf("execution %q: %v", none, err)
		}
	}
}

// A shadow reviewer's tokens count against its eval's budget (LEG-1092):
// its execution's spans, which name no run, are its shadow review's.
func TestAShadowReviewersTokensCountAgainstItsEval(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	reviewShadowTrial(t, s, "et-1", "presets", "rl-1", "scoped")
	p := ReviewShadowPass{ID: "rsp-1", TrialID: "et-1", LoopID: "rl-1", Pass: 1, VariantName: "scoped", State: ReviewShadowReviewing,
		ExecutionID: "ex-shadow"}
	if err := s.InsertReviewShadowPass(ctx, p); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	for _, execution := range []string{"ex-shadow", "ex-real"} {
		if err := s.AddUsageSpan(ctx, UsageSpan{ExecutionID: execution, StartedAt: at.Add(-time.Minute), Role: UsageRoleReviewer, Tool: "claude-code"}); err != nil {
			t.Fatal(err)
		}
		if err := s.RecordUsageEvents(ctx, []UsageEvent{{ExecutionID: execution, At: at, Tool: "claude-code", Model: "m", RequestID: execution,
			InputTokens: 60, OutputTokens: 40}}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.EvalTrialTokensBetween(ctx, "presets", at.Add(-time.Hour), at.Add(time.Hour)); err != nil || n != 100 {
		t.Fatalf("tokens = %d, %v; want the shadow reviewer's 100 alone", n, err)
	}
	if n, err := s.EvalTrialTokensBetween(ctx, "other", at.Add(-time.Hour), at.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("another eval's tokens = %d, %v", n, err)
	}
}
