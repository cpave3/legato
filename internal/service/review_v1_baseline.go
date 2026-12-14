package service

import (
	"context"
	"encoding/json"

	"github.com/cpave3/legato/internal/engine/store"
)

// lastPostedPassBaseline is legato-v1's Baseline module (LEG-1067): a pass
// reviews the changes since the last earlier pass whose review was posted;
// with none posted (the reviewer was unable, or the pass was discarded) it
// reviews in full.
type lastPostedPassBaseline struct{}

func (lastPostedPassBaseline) Baseline(_ context.Context, in ReviewBaselineInput) (ReviewBaseline, error) {
	return ReviewBaseline{Pass: lastPostedBefore(in.Passes, in.Pass)}, nil
}

// lastPostedBefore is the last of passes before pass whose review was
// posted; 0 when none was.
func lastPostedBefore(passes []store.HandoffReviewPass, pass int) int {
	last := 0
	for _, p := range passes {
		if p.Pass < pass && p.State == ReviewPassPosted && p.Pass > last {
			last = p.Pass
		}
	}
	return last
}

// recordedBaseline is the baseline pass recorded when the pass started;
// for a pass recorded before baselines were (NULL), it is computed as
// legato-v1 decides it, from the loop's passes.
func recordedBaseline(pass store.HandoffReviewPass, passes []store.HandoffReviewPass) int {
	if pass.BaselinePass != nil {
		return *pass.BaselinePass
	}
	return lastPostedBefore(passes, pass.Pass)
}

// decideBaseline runs the loop's Baseline module as a pass starts.
// fingerprints are the ones this pass records.
func (s *ReviewPassService) decideBaseline(ctx context.Context, preset ResolvedReviewPreset, in ReviewStageInput, fingerprints []store.ReviewPassFingerprint) (ReviewBaseline, error) {
	module, err := stageModule[ReviewBaseliner](preset, ReviewBaselineStage)
	if err != nil {
		return ReviewBaseline{}, err
	}
	passes, err := s.db.ListHandoffReviewPasses(ctx, in.Loop.TaskID)
	if err != nil {
		return ReviewBaseline{}, err
	}
	return module.Baseline(ctx, ReviewBaselineInput{ReviewStageInput: in, Passes: passes, Fingerprints: fingerprints, Recorded: s.db})
}

// reviewedSince is the baseline a pass reviews the changes since, which
// its prompt and its submission's D3 check read: the baseline recorded
// when it started (recordedBaseline; passes are the loop's, read only for
// a pass from before), with the changed set its manifest records (the
// fingerprints module's, LEG-1097), unless a Widening module widened the
// pass, which is then reviewed in full (no baseline, so no changed set)
// for the reasons its manifest records. The one place a pass's effective
// baseline is decided.
func reviewedSince(pass store.HandoffReviewPass, passes []store.HandoffReviewPass) (ReviewBaseline, ReviewWidening) {
	m := passManifest(pass)
	if w := manifestWidening(m); w.Full {
		return ReviewBaseline{}, w
	}
	since := ReviewBaseline{Pass: recordedBaseline(pass, passes)}
	if m != nil && m.Baseline.Pass == since.Pass {
		since.Changed, since.Uncompared = m.Baseline.Changed, m.Baseline.Uncompared
		if since.Changed == nil && len(since.Uncompared) > 0 {
			// It compared none: an empty set, so the prompt says so.
			since.Changed = []ReviewChangedFiles{}
		}
	}
	return since, ReviewWidening{}
}

// passManifest is a pass's manifest; nil for a pass with none or one that
// does not decode.
func passManifest(pass store.HandoffReviewPass) *ReviewPassManifest {
	if pass.Manifest == nil {
		return nil
	}
	var m ReviewPassManifest
	// codeeval-ignore lost-errors/fallback: a manifest that does not decode records no widening and no changed set, and the pass reviews since its recorded baseline as legato-v1 does
	if json.Unmarshal([]byte(*pass.Manifest), &m) != nil {
		return nil
	}
	return &m
}

// manifestWidening is the widening a pass's manifest records, its modules'
// reasons joined as the Widening stage joins them; none for a pass with no
// manifest.
func manifestWidening(m *ReviewPassManifest) ReviewWidening {
	if m == nil || !m.Widening.Full {
		return ReviewWidening{}
	}
	widenings := make([]ReviewWidening, 0, len(m.Widening.Reasons))
	for _, r := range m.Widening.Reasons {
		widenings = append(widenings, ReviewWidening{Full: true, Reason: r.Reason})
	}
	w := combineReviewWidenings(widenings)
	w.Full = true
	return w
}

// passBaseline is what a pass reviews since (reviewedSince), which its
// brief and its re-brief read. No baseline when the loop has no such pass.
func (s *ReviewPassService) passBaseline(ctx context.Context, taskID string, pass int) (ReviewBaseline, ReviewWidening, error) {
	passes, err := s.db.ListHandoffReviewPasses(ctx, taskID)
	if err != nil {
		return ReviewBaseline{}, ReviewWidening{}, err
	}
	for _, p := range passes {
		if p.Pass == pass {
			since, widening := reviewedSince(p, passes)
			return since, widening, nil
		}
	}
	return ReviewBaseline{Pass: lastPostedBefore(passes, pass)}, ReviewWidening{}, nil
}
