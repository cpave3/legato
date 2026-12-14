package service

import (
	"context"
	"log"

	"github.com/cpave3/legato/internal/engine/store"
)

// rebaseCarry is legato-v1's Skip module (LEG-1067, the decision of
// LEG-1039): an approved loop whose every layer that moved only rebased
// skips its pass, and the review pass carries the approval. Each layer
// that moved is read from GitHub again and its commits compared with those
// approved (ReviewCheckout.Rebased). A loop not approved at its last pass,
// a layer never approved, a head that moved since the checkout read it,
// or a comparison that could not be made leaves the pass to start, with
// no comparisons; GitHub not answering is a *ReviewSkipUnreadError.
type rebaseCarry struct{}

func (rebaseCarry) Skip(ctx context.Context, in ReviewSkipInput) (ReviewSkipDecision, error) {
	if in.Approved == nil {
		return ReviewSkipDecision{}, nil
	}
	byBranch := map[string]store.ReviewLoopPR{}
	for _, layer := range in.Approved {
		byBranch[layer.Branch] = layer
	}
	compared := map[int]RebaseComparison{}
	for _, pr := range in.PRs {
		c, verdict, err := compareLayer(ctx, in, pr, byBranch)
		switch verdict {
		case layerUnread:
			return ReviewSkipDecision{}, &ReviewSkipUnreadError{PR: pr.Number, Err: err}
		case layerUnjudged:
			return ReviewSkipDecision{}, nil
		case layerCompared:
			compared[pr.Number] = c
		}
	}
	if !allRebaseOnly(compared) {
		return ReviewSkipDecision{Rebases: compared}, nil
	}
	return ReviewSkipDecision{Skip: true, Reason: rebaseOnlyWhy, Rebases: compared}, nil
}

// What compareLayer found of one layer.
type layerVerdict int

const (
	// layerUnmoved: at the head the approval was confirmed at.
	layerUnmoved layerVerdict = iota
	// layerCompared: moved, and its commits compared.
	layerCompared
	// layerUnjudged: never approved, moved on again, or not comparable:
	// a pass reviews it.
	layerUnjudged
	// layerUnread: GitHub did not answer.
	layerUnread
)

// compareLayer compares a layer that moved since its approval with what was
// approved: its head read from GitHub again, as before a pass's post, with
// its base's tip now; a stacked layer's old base is the lower layer's
// approved head.
func compareLayer(ctx context.Context, in ReviewSkipInput, pr ReviewGitHubPR, byBranch map[string]store.ReviewLoopPR) (RebaseComparison, layerVerdict, error) {
	layer, ok := in.Approved[pr.Number]
	if !ok || layer.CleanHead == "" {
		return RebaseComparison{}, layerUnjudged, nil
	}
	if pr.HeadSHA == layer.CleanHead {
		return RebaseComparison{}, layerUnmoved, nil
	}
	fresh, state, err := in.GitHub.PullRequest(ctx, in.Loop.Repo, pr.Number)
	if err != nil {
		return RebaseComparison{}, layerUnread, err
	}
	if state != "open" || fresh.HeadSHA != pr.HeadSHA {
		return RebaseComparison{}, layerUnjudged, nil // the pass's own checks take it
	}
	q := RebaseQuery{OldHead: layer.CleanHead, NewHead: pr.HeadSHA, Base: fresh.BaseSHA}
	if lower, ok := byBranch[pr.Base]; ok && lower.Number != pr.Number {
		q.OldBase = lower.CleanHead
	}
	c, err := in.Checkout.Rebased(ctx, in.Dir, q)
	if err != nil {
		log.Printf("review passes: %s: whether #%d only rebased could not be told, so a pass reviews it: %v", in.Loop.TaskID, pr.Number, err)
		return RebaseComparison{}, layerUnjudged, nil
	}
	return c, layerCompared, nil
}

// allRebaseOnly says some layer moved and every one that did only rebased.
func allRebaseOnly(compared map[int]RebaseComparison) bool {
	for _, c := range compared {
		if !c.Same {
			return false
		}
	}
	return len(compared) > 0
}
