package service

import (
	"context"
	"errors"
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
	if loop.Pass == 0 {
		return false, nil, nil
	}
	rec, err := s.db.CurrentReviewLoop(ctx, l.TaskID)
	if err != nil || rec == nil || rec.ID != loop.LoopID || rec.ConfirmedAt == "" || rec.CleanPass != loop.Pass {
		return false, nil, nil // not approved at its last pass: a pass reviews
	}
	layers, err := s.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return false, nil, err
	}
	byNumber, byBranch := map[int]store.ReviewLoopPR{}, map[string]store.ReviewLoopPR{}
	for _, layer := range layers {
		byNumber[layer.Number], byBranch[layer.Branch] = layer, layer
	}
	compared = map[int]RebaseComparison{}
	all := true
	for _, pr := range prs {
		layer, ok := byNumber[pr.Number]
		if !ok || layer.CleanHead == "" {
			return false, nil, nil // never approved: reviewed in full
		}
		if pr.HeadSHA == layer.CleanHead {
			continue
		}
		// The head is read from GitHub again, as before a pass's post, with
		// the base's tip now.
		fresh, state, err := s.opts.GitHub.PullRequest(ctx, l.Repo, pr.Number)
		if err != nil {
			s.setWaiting(l.TaskID, ReviewWaitingOnGitHub)
			s.logGitHubError(l.TaskID, err)
			return true, nil, s.save(ctx, loop)
		}
		if state != "open" || fresh.HeadSHA != pr.HeadSHA {
			return false, nil, nil // moved on again: the pass's checks take it
		}
		q := RebaseQuery{OldHead: layer.CleanHead, NewHead: pr.HeadSHA, Base: fresh.BaseSHA}
		if lower, ok := byBranch[pr.Base]; ok && lower.Number != pr.Number {
			q.OldBase = lower.CleanHead
		}
		c, err := s.opts.Checkout.Rebased(ctx, dir, q)
		if err != nil {
			log.Printf("review passes: %s: whether #%d only rebased could not be told, so a pass reviews it: %v", l.TaskID, pr.Number, err)
			return false, nil, nil
		}
		compared[pr.Number] = c
		all = all && c.Same
	}
	if len(compared) == 0 || !all {
		return false, compared, nil
	}
	return true, nil, s.carry(ctx, l, loop, rec, dir, prs, byNumber, compared)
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
	stale := s.staleApprovals(rec, prs, layers, compared)
	var moves []string
	var pinned []store.HandoffReviewPR
	for _, pr := range prs {
		if err := s.opts.Checkout.Pin(ctx, dir, pinRef(l.TaskID, pass, pr.Number), pr.HeadSHA); err != nil {
			return s.stuck(ctx, l, loop, "Legato could not pin the head of #"+fmt.Sprint(pr.Number)+": "+err.Error())
		}
		row := store.HandoffReviewPR{TaskID: l.TaskID, Pass: pass, Repo: l.Repo, Number: pr.Number, Branch: pr.Branch,
			Base: pr.Base, Title: pr.Title, Body: pr.Body, URL: pr.URL, HeadSHA: pr.HeadSHA, Author: pr.Author, LocalBranch: pr.LocalBranch, HeadRepo: pr.HeadRepo}
		if _, moved := compared[pr.Number]; moved {
			moves = append(moves, fmt.Sprintf("#%d from %s to %s", pr.Number, layers[pr.Number].CleanHead, pr.HeadSHA))
		}
		if !stale[pr.Number] {
			row.Event = ReviewKept // its approval stands on GitHub: nothing is posted
		}
		pinned = append(pinned, row)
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
		var active *ReviewLoopActiveError
		if errors.As(s.refusal(ctx, err), &active) {
			return s.stuck(ctx, l, loop, fmt.Sprintf("another review loop reviews #%d: %s (%s)%s", active.PR, active.Name, active.Link, loopNamed(active.LoopID)))
		}
		return s.startRefused(ctx, loop, pass, err)
	}
	s.setWaiting(l.TaskID, "")
	if stewarding(rec) && rec.Reentries > 0 {
		// codeeval-ignore lost-errors/log-and-continue: the pass is recorded; a re-entry not given back only brings max_reentries nearer
		if _, err := s.db.UpdateHostedReviewLoop(ctx, l.TaskID, func(t *store.ReviewLoopTx) error {
			if t.Loop.Reentries > 0 {
				t.Loop.Reentries--
			}
			return nil
		}); err != nil {
			log.Printf("review passes: %s: %v", l.TaskID, err)
		}
	}
	log.Printf("review passes: %s: pass %d carries pass %d's approval over a rebase only: %s", l.TaskID, pass, approved.Pass, strings.Join(moves, "; "))
	s.changed(l.TaskID)
	return s.post(ctx, l.TaskID)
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
