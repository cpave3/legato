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
// whose heads moved (LEG-1039). The loop's Skip modules decide
// (legato-v1's rebase-carry: each layer that moved is read from GitHub
// again and its commits compared with those approved). A skip carries the
// approval to the new heads (carry) and no pass starts: done. Otherwise
// the comparisons go to the pass's brief. GitHub not answering waits for
// the next tick (done, the loop saved); a Skip stage that fails makes the
// loop stuck, as the pass's other stages do.
func (s *ReviewPassService) carryRebase(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, dir string, prs []ReviewGitHubPR) (done bool, skip passSkip, err error) {
	skip, approved, ok, err := s.decideSkip(ctx, l, loop, dir, prs, nil)
	var unread *ReviewSkipUnreadError
	if errors.As(err, &unread) {
		s.setWaiting(l.TaskID, ReviewWaitingOnGitHub)
		s.logGitHubError(l.TaskID, unread.Err)
		return true, passSkip{}, s.save(ctx, loop)
	}
	var noApproval *approvalUnreadError
	if errors.As(err, &noApproval) {
		return false, passSkip{}, noApproval.err
	}
	if err != nil {
		return true, passSkip{}, s.stuck(ctx, l, loop, "Legato could not start the review pass: "+err.Error())
	}
	if !skip.Decision.Skip || !ok {
		return false, skip, nil // only an approval is carried: a loop not approved is reviewed
	}
	return true, passSkip{}, s.carry(ctx, l, loop, approved.rec, dir, prs, approved.byNumber, skip)
}

// passSkip is what the Skip stage decided, and the module that decided:
// the one that skipped, else every module's name, joined (the pass's
// manifest, LEG-1075).
type passSkip struct {
	Decision ReviewSkipDecision
	Module   string
	// preset is the loop's preset the Skip stage ran from.
	preset ResolvedReviewPreset
}

// approvalUnreadError is an approved loop's layers that could not be
// read: carryRebase returns it as it is, before any Skip module runs.
type approvalUnreadError struct{ err error }

func (e *approvalUnreadError) Error() string { return e.err.Error() }

// decideSkip runs the loop's Skip stage before a pass, under preset (nil:
// the loop's frozen preset), with the loop's approved layers when it is
// approved at its last pass (ok). It writes nothing: carryRebase and the
// scope preview (LEG-1078) act on what it decides.
func (s *ReviewPassService) decideSkip(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, dir string, prs []ReviewGitHubPR,
	preset *ResolvedReviewPreset) (skip passSkip, approved approvedLoop, ok bool, err error) {
	approved, ok, err = s.approvedLayers(ctx, l, loop)
	if err != nil {
		return passSkip{}, approvedLoop{}, false, &approvalUnreadError{err: err}
	}
	in := ReviewSkipInput{ReviewStageInput: s.stageInput(l, loop.Pass+1, nil, ReviewPassSettings{}, dir), PRs: prs, GitHub: s.github(ctx, l.Repo)}
	if ok {
		in.Approved = approved.byNumber
	}
	if preset == nil {
		p, err := s.passPreset(ctx, in.Loop.TaskID)
		if err != nil {
			return passSkip{}, approved, ok, err
		}
		preset = &p
	}
	skip, err = skipPassUnder(ctx, *preset, in)
	return skip, approved, ok, err
}

// skipPassUnder runs preset's Skip modules and combines what they decide.
func skipPassUnder(ctx context.Context, preset ResolvedReviewPreset, in ReviewSkipInput) (passSkip, error) {
	modules, err := stageModules[ReviewSkipper](preset, ReviewSkipStage)
	if err != nil {
		return passSkip{}, err
	}
	names := preset.Modules(ReviewSkipStage)
	var decisions []ReviewSkipDecision
	for i, m := range modules {
		d, err := m.Skip(ctx, in)
		if err != nil {
			return passSkip{}, err
		}
		if d.Skip {
			return passSkip{Decision: combineReviewSkips(append(decisions, d)), Module: names[i].Name, preset: preset}, nil
		}
		decisions = append(decisions, d)
	}
	return passSkip{Decision: combineReviewSkips(decisions), Module: stageModuleNames(preset, ReviewSkipStage), preset: preset}, nil
}

// approvedLoop is a loop approved at its last pass, with its layers by
// number.
type approvedLoop struct {
	rec      *store.ReviewLoop
	byNumber map[int]store.ReviewLoopPR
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
	a := approvedLoop{rec: rec, byNumber: map[int]store.ReviewLoopPR{}}
	for _, layer := range layers {
		a.byNumber[layer.Number] = layer
	}
	return a, true, nil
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
	layers map[int]store.ReviewLoopPR, skip passSkip) error {
	compared := skip.Decision.Rebases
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
	// It carries the approved pass's reviewer and configuration
	// fingerprint: a later pass whose baseline it is compares with what
	// reviewed the patches it carries (LEG-1082).
	record := store.HandoffReviewPass{TaskID: l.TaskID, Pass: pass, State: ReviewPassSubmitted, Verdict: VerdictClean, Summary: summary,
		ReviewerSettings: approved.ReviewerSettings, Checkout: dir, HeadSHA: head, StartedAt: s.now(), ConfigFingerprint: approved.ConfigFingerprint}
	// Its manifest says only that the Skip stage skipped it: no other
	// stage ran.
	m := newPassManifest(skip.preset)
	m.Skip = ReviewManifestSkip{Skipped: true, Module: skip.Module, Reason: skip.Decision.Reason}
	if record.Manifest, err = encodeManifest(m); err != nil {
		return err
	}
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
