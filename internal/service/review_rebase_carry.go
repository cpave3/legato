package service

import (
	"context"
	"fmt"
	"log"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// rebaseOnlyPrefix opens the summary of a pass the engine carried over a
// rebase only: a pass no reviewer ran (carriedPass).
const rebaseOnlyPrefix = "Rebase only"

// carriedPass says a pass carried an approval over a rebase only.
func carriedPass(pass *store.HandoffReviewPass) bool {
	return pass.ExecutionID == "" && strings.HasPrefix(pass.Summary, rebaseOnlyPrefix+":")
}

// carryRebase is ready's look, before a pass starts, at an approved loop
// whose heads moved (LEG-1039). Each layer that moved is read from GitHub
// again and its commits compared with those approved (Rebased). When every
// one only rebased, the approval is carried to the new heads (carry) and
// no pass starts: done. Otherwise the comparisons go to the pass's brief.
// A loop not approved at its last pass, a layer never approved, a head
// that moved since the checkout read it, or a comparison that could not be
// made leaves the pass to start as before. GitHub not answering waits for
// the next tick (done, the loop saved).
func (s *ReviewPassService) carryRebase(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, dir string, prs []ReviewGitHubPR) (done bool, compared map[int]RebaseComparison, err error) {
	approved, ok, err := s.approvedLayers(ctx, l, loop)
	if !ok || err != nil {
		return false, nil, err // not approved at its last pass: a pass reviews
	}
	compared = map[int]RebaseComparison{}
	for _, pr := range prs {
		c, verdict, err := s.compareLayer(ctx, l, dir, pr, approved)
		switch verdict {
		case layerUnread:
			s.setWaiting(l.TaskID, ReviewWaitingOnGitHub)
			s.logGitHubError(l.TaskID, err)
			return true, nil, s.save(ctx, loop)
		case layerUnjudged:
			return false, nil, nil
		case layerCompared:
			compared[pr.Number] = c
		}
	}
	if !allRebaseOnly(compared) {
		return false, compared, nil
	}
	return true, nil, s.carry(ctx, l, loop, approved.rec, dir, prs, approved.byNumber, compared)
}

// approvedLoop is a loop approved at its last pass, with its layers by
// number and by branch.
type approvedLoop struct {
	rec      *store.ReviewLoop
	byNumber map[int]store.ReviewLoopPR
	byBranch map[string]store.ReviewLoopPR
}

// approvedLayers is the loop and its layers when the loop is approved at
// its last pass (confirmed, CleanPass == Pass); false otherwise.
func (s *ReviewPassService) approvedLayers(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) (approvedLoop, bool, error) {
	rec, err := s.db.CurrentReviewLoop(ctx, l.TaskID)
	if err != nil || rec == nil || loop.Pass == 0 || rec.ID != loop.LoopID || rec.ConfirmedAt == "" || rec.CleanPass != loop.Pass {
		return approvedLoop{}, false, nil
	}
	layers, err := s.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return approvedLoop{}, false, err
	}
	a := approvedLoop{rec: rec, byNumber: map[int]store.ReviewLoopPR{}, byBranch: map[string]store.ReviewLoopPR{}}
	for _, layer := range layers {
		a.byNumber[layer.Number], a.byBranch[layer.Branch] = layer, layer
	}
	return a, true, nil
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
func (s *ReviewPassService) compareLayer(ctx context.Context, l ReviewLoop, dir string, pr ReviewGitHubPR, a approvedLoop) (RebaseComparison, layerVerdict, error) {
	layer, ok := a.byNumber[pr.Number]
	if !ok || layer.CleanHead == "" {
		return RebaseComparison{}, layerUnjudged, nil
	}
	if pr.HeadSHA == layer.CleanHead {
		return RebaseComparison{}, layerUnmoved, nil
	}
	fresh, state, err := s.opts.GitHub.PullRequest(ctx, l.Repo, pr.Number)
	if err != nil {
		return RebaseComparison{}, layerUnread, err
	}
	if state != "open" || fresh.HeadSHA != pr.HeadSHA {
		return RebaseComparison{}, layerUnjudged, nil // the pass's own checks take it
	}
	q := RebaseQuery{OldHead: layer.CleanHead, NewHead: pr.HeadSHA, Base: fresh.BaseSHA}
	if lower, ok := a.byBranch[pr.Base]; ok && lower.Number != pr.Number {
		q.OldBase = lower.CleanHead
	}
	c, err := s.opts.Checkout.Rebased(ctx, dir, q)
	if err != nil {
		log.Printf("review passes: %s: whether #%d only rebased could not be told, so a pass reviews it: %v", l.TaskID, pr.Number, err)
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

// carry records the next pass with no reviewer: pinned at the new heads,
// submitted clean with why, then posted and confirmed as a reviewer's clean
// pass is (post, then Confirm, which reads the heads from GitHub again), so
// ready and the steward go on as after any approval. A layer whose
// approval GitHub still counts keeps it (kept); one GitHub dismissed on the
// push, or that Legato cannot tell, is approved again by the reviewer App,
// saying so. The re-entry that brought a stewarding loop here is given
// back: it started no pass.
func (s *ReviewPassService) carry(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, rec *store.ReviewLoop, dir string, prs []ReviewGitHubPR,
	layers map[int]store.ReviewLoopPR, compared map[int]RebaseComparison) error {
	approved, err := s.db.GetHandoffReviewPass(ctx, l.TaskID, loop.Pass)
	if err != nil {
		return err
	}
	head, _, err := s.opts.Checkout.State(ctx, dir)
	if err != nil {
		return s.stuck(ctx, l, loop, "Legato could not read the author's checkout: "+err.Error())
	}
	pass := loop.Pass + 1
	pinned, moves, err := s.carriedPins(ctx, l, dir, pass, prs, layers, s.staleApprovals(rec, prs, layers, compared))
	if err != nil {
		return s.stuck(ctx, l, loop, err.Error())
	}
	summary := fmt.Sprintf("%s: %s. Every commit has the patch pass %d approved, on a newer base, so its approval is carried to the new heads without a new review: %s.",
		rebaseOnlyPrefix, rebaseOnlyWhy, loop.Pass, strings.Join(moves, "; "))
	record := store.HandoffReviewPass{TaskID: l.TaskID, Pass: pass, State: ReviewPassSubmitted, Verdict: VerdictClean, Summary: summary,
		ReviewerSettings: approved.ReviewerSettings, Checkout: dir, HeadSHA: head, StartedAt: s.now()}
	before := *loop
	loop.Pass, loop.Phase, loop.QueuedAt, loop.Reason = pass, ReviewPhaseReviewing, "", ""
	if l.CountChecks && loop.ChecksHeads != checkHeads(pinned) {
		s.readChecks(ctx, l, loop, pinned)
	}
	loop.UpdatedAt = s.now()
	// No reviewer runs: the pass takes no reviewer slot.
	if err := s.db.StartHandoffReviewPass(ctx, record, pinned, *loop, math.MaxInt32); err != nil {
		*loop = before
		return s.passRefused(ctx, l, loop, pass, err)
	}
	s.setWaiting(l.TaskID, "")
	s.recordFingerprints(ctx, l, dir, pass, pinned)
	s.giveBackReentry(ctx, l, rec)
	log.Printf("review passes: %s: pass %d carries pass %d's approval over a rebase only: %s", l.TaskID, pass, approved.Pass, strings.Join(moves, "; "))
	s.changed(l.TaskID)
	return s.post(ctx, l.TaskID)
}

// carriedPins pins a carried pass's heads, each layer kept unless its
// approval is stale, and says how each layer that moved did.
func (s *ReviewPassService) carriedPins(ctx context.Context, l ReviewLoop, dir string, pass int, prs []ReviewGitHubPR,
	layers map[int]store.ReviewLoopPR, stale map[int]bool) ([]store.HandoffReviewPR, []string, error) {
	var moves []string
	var pinned []store.HandoffReviewPR
	for _, pr := range prs {
		if err := s.opts.Checkout.Pin(ctx, dir, pinRef(l.TaskID, pass, pr.Number), pr.HeadSHA); err != nil {
			return nil, nil, fmt.Errorf("Legato could not pin the head of #%d: %w", pr.Number, err)
		}
		row := store.HandoffReviewPR{TaskID: l.TaskID, Pass: pass, Repo: l.Repo, Number: pr.Number, Branch: pr.Branch,
			Base: pr.Base, Title: pr.Title, Body: pr.Body, URL: pr.URL, HeadSHA: pr.HeadSHA, BaseSHA: s.pinBase(ctx, l, dir, pr),
			Author: pr.Author, LocalBranch: pr.LocalBranch, HeadRepo: pr.HeadRepo}
		if old := layers[pr.Number].CleanHead; old != pr.HeadSHA {
			moves = append(moves, fmt.Sprintf("#%d from %s to %s", pr.Number, old, pr.HeadSHA))
		}
		if !stale[pr.Number] {
			row.Event = ReviewKept // its approval stands on GitHub: nothing is posted
		}
		pinned = append(pinned, row)
	}
	return pinned, moves, nil
}

// giveBackReentry takes back the re-entry that brought a stewarding loop
// to a carried pass: it started no pass.
func (s *ReviewPassService) giveBackReentry(ctx context.Context, l ReviewLoop, rec *store.ReviewLoop) {
	if !stewarding(rec) || rec.Reentries == 0 {
		return
	}
	// codeeval-ignore lost-errors/log-and-continue: the pass is recorded; a re-entry not given back only brings max_reentries nearer
	if _, err := s.db.UpdateHostedReviewLoop(ctx, l.TaskID, func(t *store.ReviewLoopTx) error {
		t.Loop.Reentries = max(t.Loop.Reentries-1, 0)
		return nil
	}); err != nil {
		log.Printf("review passes: %s: %v", l.TaskID, err)
	}
}

// staleApprovals are the layers that moved whose approval GitHub no longer
// counts, as the steward's newest watch read them at the new head: the
// approval among the dismissed reviews (branch protection's "dismiss stale
// approvals"), or a review required again. A layer the watch did not read
// at its new head is taken as stale: approved again.
func (s *ReviewPassService) staleApprovals(rec *store.ReviewLoop, prs []ReviewGitHubPR, layers map[int]store.ReviewLoopPR, compared map[int]RebaseComparison) map[int]bool {
	w, ok := s.freshWatch(rec.ID)
	read := map[int]PRWatch{}
	if ok {
		for _, layer := range w.Layers {
			read[layer.Number] = layer
		}
	}
	stale := map[int]bool{}
	for _, pr := range prs {
		if _, moved := compared[pr.Number]; !moved {
			continue
		}
		layer := layers[pr.Number]
		now, seen := read[pr.Number]
		stale[pr.Number] = !seen || now.HeadSHA != pr.HeadSHA || layer.ReviewID == 0 ||
			slices.Contains(now.DismissedReviews, layer.ReviewID) || now.ReviewDecision == "REVIEW_REQUIRED"
	}
	return stale
}

// carriedFooter is the footer of a carried pass's approval.
func carriedFooter(pass int) string {
	return fmt.Sprintf("Review pass %d: pass %d's approval carried over a rebase only, posted by Legato. No reviewer ran.", pass, pass-1)
}

// rebaseBrief tells a pass's reviewer what the push since the approval did
// to each layer that moved: those that only rebased are not reviewed
// again, and each other's range-diff is what to review.
func rebaseBrief(b *strings.Builder, rebases map[int]RebaseComparison) {
	if len(rebases) == 0 {
		return
	}
	numbers := make([]int, 0, len(rebases))
	for n := range rebases {
		numbers = append(numbers, n)
	}
	sort.Ints(numbers)
	var only []string
	for _, n := range numbers {
		if rebases[n].Same {
			only = append(only, fmt.Sprintf("#%d", n))
		}
	}
	b.WriteString("## The push since the approval\n\n")
	if len(only) > 0 {
		verb := "only rebased: every commit has the patch the last approval reviewed, on a newer base, so do not review them again."
		if len(only) == 1 {
			verb = "only rebased: every commit has the patch the last approval reviewed, on a newer base, so do not review it again."
		}
		fmt.Fprintf(b, "%s %s\n\n", joinAnd(only), verb)
	}
	for _, n := range numbers {
		c := rebases[n]
		if c.Same {
			continue
		}
		fmt.Fprintf(b, "### #%d: %s\n\n", n, c.Why)
		b.WriteString("Review only the patches the range-diff shows changed (its `!` pairs) and the commits it shows added (`>`), not the rest of the pull request, which the last approval reviewed.\n\n")
		if diff := strings.TrimSpace(c.RangeDiff); diff != "" {
			b.WriteString("<range-diff>\n" + fenced(diff, "range-diff") + "\n</range-diff>\n\n")
		}
	}
}
