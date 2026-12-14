package store

import (
	"context"
	"testing"
)

// LEG-1075: each pass records its manifest when it starts, and its prompt
// once written; both are kept as written by every later write of the pass.
func TestAPassKeepsItsManifestAndPrompt(t *testing.T) {
	t.Parallel()
	s := twoReviewLoops(t)
	ctx := context.Background()
	manifest := `{"preset":"legato-v1"}`
	if err := s.InsertHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "widget-card", Pass: 1, State: ReviewLoopPassReviewing,
		Manifest: &manifest, StartedAt: loopAt}, nil); err != nil {
		t.Fatal(err)
	}
	p, err := s.GetHandoffReviewPass(ctx, "widget-card", 1)
	if err != nil {
		t.Fatal(err)
	}
	if p.Manifest == nil || *p.Manifest != manifest || p.Prompt != nil {
		t.Fatalf("pass = manifest %v, prompt %v", p.Manifest, p.Prompt)
	}
	prompt := "# Review pass 1\n\nbytes kept, with “unicode” and trailing space \n"
	later := `{"preset":"legato-v1","prompt":{"bytes":3}}`
	if err := s.SetHandoffReviewPassManifest(ctx, "widget-card", 1, later, &prompt); err != nil {
		t.Fatal(err)
	}
	// An ordinary write of the pass leaves both as they are.
	p.State = ReviewLoopPassSubmitted
	if err := s.UpdateHandoffReviewPass(ctx, *p); err != nil {
		t.Fatal(err)
	}
	p, _ = s.GetHandoffReviewPass(ctx, "widget-card", 1)
	if p.Manifest == nil || *p.Manifest != later || p.Prompt == nil || *p.Prompt != prompt {
		t.Fatalf("pass = manifest %v, prompt %q", p.Manifest, deref(p.Prompt))
	}
	// Without a prompt only the manifest changes.
	if err := s.SetHandoffReviewPassManifest(ctx, "widget-card", 1, manifest, nil); err != nil {
		t.Fatal(err)
	}
	p, _ = s.GetHandoffReviewPass(ctx, "widget-card", 1)
	if *p.Manifest != manifest || p.Prompt == nil || *p.Prompt != prompt {
		t.Fatalf("pass = manifest %v, prompt %q", p.Manifest, deref(p.Prompt))
	}
	loop, _ := s.CurrentReviewLoop(ctx, "widget-card")
	rp, err := s.GetReviewLoopPass(ctx, loop.ID, 1)
	if err != nil || rp.Manifest == nil || rp.Prompt == nil || *rp.Prompt != prompt {
		t.Fatalf("loop pass = %+v, %v", rp, err)
	}
	if err := s.SetHandoffReviewPassManifest(ctx, "widget-card", 9, manifest, nil); err != ErrNotFound {
		t.Fatalf("missing pass: %v", err)
	}
}

func TestAPassFromBeforeManifestsHasNone(t *testing.T) {
	t.Parallel()
	s := twoReviewLoops(t)
	olderPassesOffLoop(t, s, "widget-card")
	mustExec(t, s, `INSERT INTO review_loop_passes (loop_id, pass, state, started_at) VALUES ('rl-000000000001', 1, 'posted', ?)`, loopAt)
	p, err := s.GetReviewLoopPass(context.Background(), "rl-000000000001", 1)
	if err != nil || p.Manifest != nil || p.Prompt != nil {
		t.Fatalf("pass = %+v, %v", p, err)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// LEG-1082: each pass records its configuration fingerprint when it
// starts, kept by every later write of the pass; NULL on a pass from
// before.
func TestAPassKeepsItsConfigFingerprint(t *testing.T) {
	t.Parallel()
	s := twoReviewLoops(t)
	ctx := context.Background()
	fingerprint := `{"preset_digest":"sha256:aa","agent":"claude-code","skill":"review","skill_hash":"sha256:bb"}`
	if err := s.InsertHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "widget-card", Pass: 1, State: ReviewLoopPassReviewing,
		ConfigFingerprint: &fingerprint, StartedAt: loopAt}, nil); err != nil {
		t.Fatal(err)
	}
	p, err := s.GetHandoffReviewPass(ctx, "widget-card", 1)
	if err != nil || p.ConfigFingerprint == nil || *p.ConfigFingerprint != fingerprint {
		t.Fatalf("pass = %+v, %v", p, err)
	}
	p.State = ReviewLoopPassSubmitted
	if err := s.UpdateHandoffReviewPass(ctx, *p); err != nil {
		t.Fatal(err)
	}
	if p, _ = s.GetHandoffReviewPass(ctx, "widget-card", 1); p.ConfigFingerprint == nil || *p.ConfigFingerprint != fingerprint {
		t.Fatalf("an ordinary write lost the fingerprint: %v", p.ConfigFingerprint)
	}
	if err := s.InsertHandoffReviewPass(ctx, HandoffReviewPass{TaskID: "widget-card", Pass: 2, State: ReviewLoopPassReviewing, StartedAt: loopAt}, nil); err == nil {
		if p, _ := s.GetHandoffReviewPass(ctx, "widget-card", 2); p != nil && p.ConfigFingerprint != nil {
			t.Fatalf("a pass with none recorded %q", *p.ConfigFingerprint)
		}
	}
}
