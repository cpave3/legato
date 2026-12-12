package service

import (
	"context"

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
func (s *ReviewPassService) decideBaseline(ctx context.Context, preset ResolvedReviewPreset, in ReviewStageInput) (ReviewBaseline, error) {
	module, err := stageModule[ReviewBaseliner](preset, ReviewBaselineStage)
	if err != nil {
		return ReviewBaseline{}, err
	}
	passes, err := s.db.ListHandoffReviewPasses(ctx, in.Loop.TaskID)
	if err != nil {
		return ReviewBaseline{}, err
	}
	return module.Baseline(ctx, ReviewBaselineInput{ReviewStageInput: in, Passes: passes})
}

// passBaseline is the baseline a pass recorded when it started (computed
// for a pass from before), which its brief, its re-brief and its
// submission's checks read. 0 when the loop has no such pass.
func (s *ReviewPassService) passBaseline(ctx context.Context, taskID string, pass int) (int, error) {
	passes, err := s.db.ListHandoffReviewPasses(ctx, taskID)
	if err != nil {
		return 0, err
	}
	for _, p := range passes {
		if p.Pass == pass {
			return recordedBaseline(p, passes), nil
		}
	}
	return lastPostedBefore(passes, pass), nil
}
