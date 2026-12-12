package store

import (
	"context"
	"testing"
)

var testPreset = ReviewLoopPreset{Name: "legato-v1", Digest: "sha256:abc", Resolved: `{"name":"legato-v1"}`}

func frozenOf(t *testing.T, l *ReviewLoop) ReviewLoopPreset {
	t.Helper()
	p, ok := l.FrozenPreset()
	if !ok {
		t.Fatalf("loop %s froze no preset", l.ID)
	}
	return p
}

func TestALoopKeepsThePresetItOpenedWith(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	open := runLoop(t, s, "run-1", "o/r", 7)
	open.Loop.FreezePreset(testPreset)
	loop := mustOpen(t, s, open)
	read, err := s.GetReviewLoop(ctx, loop.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := frozenOf(t, read); got != testPreset {
		t.Fatalf("preset = %+v, want %+v", got, testPreset)
	}
	// A transition never rewrites it.
	if _, err := s.UpdateHostedReviewLoop(ctx, loop.HostTask, func(t *ReviewLoopTx) error {
		t.Loop.Preset, t.Loop.PresetDigest = nil, nil
		t.Loop.Phase = "reviewing"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	read, _ = s.GetReviewLoop(ctx, loop.ID)
	if got := frozenOf(t, read); got != testPreset {
		t.Fatalf("after a transition preset = %+v", got)
	}
}

func TestALoopOpenedWithNoPresetTakesTheStoresOrNone(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	plain := mustOpen(t, s, runLoop(t, s, "run-1", "o/r", 7))
	if _, ok := plain.FrozenPreset(); ok {
		t.Fatalf("loop froze %+v with no preset set", plain)
	}
	s.SetReviewLoopPreset(testPreset)
	loop := mustOpen(t, s, runLoop(t, s, "run-2", "o/r", 8))
	if got := frozenOf(t, loop); got != testPreset {
		t.Fatalf("preset = %+v", got)
	}
}

func TestAHandoffLoopFreezesTheStoresPreset(t *testing.T) {
	t.Parallel()
	s := twoReviewLoops(t)
	s.SetReviewLoopPreset(testPreset)
	ctx := context.Background()
	if err := s.SaveHandoffReview(ctx, HandoffReview{TaskID: "widget-card", UpdatedAt: loopAt}); err != nil {
		t.Fatal(err)
	}
	loop, err := s.CurrentReviewLoop(ctx, "widget-card")
	if err != nil || loop == nil {
		t.Fatal(loop, err)
	}
	if got := frozenOf(t, loop); got != testPreset {
		t.Fatalf("preset = %+v", got)
	}
}

func TestAPassRecordsItsLoopsDigestAndItsBaseline(t *testing.T) {
	t.Parallel()
	s := twoReviewLoops(t)
	s.SetReviewLoopPreset(testPreset)
	ctx := context.Background()
	baseline := 0
	if err := s.InsertHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "widget-card", Pass: 1, State: ReviewLoopPassReviewing,
		BaselinePass: &baseline, StartedAt: loopAt}, nil); err != nil {
		t.Fatal(err)
	}
	loop, _ := s.CurrentReviewLoop(ctx, "widget-card")
	p, err := s.GetReviewLoopPass(ctx, loop.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if p.PresetDigest == nil || *p.PresetDigest != testPreset.Digest || p.BaselinePass == nil || *p.BaselinePass != 0 {
		t.Fatalf("pass = %+v", p)
	}
	passes, _ := s.ListHandoffReviewPasses(ctx, "widget-card")
	if len(passes) != 1 || passes[0].PresetDigest == nil || *passes[0].PresetDigest != testPreset.Digest || passes[0].BaselinePass == nil {
		t.Fatalf("handoff passes = %+v", passes)
	}
	if err := s.SetReviewLoopPassBaseline(ctx, loop.ID, 1, 3); err != nil {
		t.Fatal(err)
	}
	p, _ = s.GetReviewLoopPass(ctx, loop.ID, 1)
	if p.BaselinePass == nil || *p.BaselinePass != 3 {
		t.Fatalf("baseline = %v", p.BaselinePass)
	}
	if err := s.SetReviewLoopPassBaseline(ctx, loop.ID, 9, 1); err != ErrNotFound {
		t.Fatalf("missing pass: %v", err)
	}
}

func TestARunLoopsPassRecordsItsLoopsDigest(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	open := runLoop(t, s, "run-1", "o/r", 7)
	open.Loop.FreezePreset(testPreset)
	loop := mustOpen(t, s, open)
	if _, err := s.UpdateHostedReviewLoop(ctx, loop.HostTask, func(t *ReviewLoopTx) error {
		return t.StartPass(ReviewLoopPass{Pass: 1}, 4)
	}); err != nil {
		t.Fatal(err)
	}
	p, err := s.GetReviewLoopPass(ctx, loop.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if p.PresetDigest == nil || *p.PresetDigest != testPreset.Digest || p.BaselinePass != nil {
		t.Fatalf("pass = %+v", p)
	}
}

func TestRowsFromBeforePresetsReadAsNone(t *testing.T) {
	t.Parallel()
	s := twoReviewLoops(t)
	olderPassesOffLoop(t, s, "widget-card")
	mustExec(t, s, `INSERT INTO review_loop_passes (loop_id, pass, state, started_at) VALUES ('rl-000000000001', 1, 'posted', ?)`, loopAt)
	loop, err := s.GetReviewLoop(context.Background(), "rl-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := loop.FrozenPreset(); ok {
		t.Fatalf("an older loop froze a preset: %+v", loop)
	}
	p, err := s.GetReviewLoopPass(context.Background(), loop.ID, 1)
	if err != nil || p.PresetDigest != nil || p.BaselinePass != nil {
		t.Fatalf("pass = %+v, %v", p, err)
	}
}
