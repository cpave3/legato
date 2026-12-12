package service

import (
	"context"
	"fmt"
	"log"
	"slices"

	"github.com/cpave3/legato/internal/engine/store"
)

// Draft until approved (LEG-712). An agent-authored review loop that marks
// its stack ready (agent_author and ready) keeps GitHub's draft state as
// its signal, so "ready for review" means approved at the head: it turns
// its open pull requests into drafts as the author App when it opens, and
// again whenever they go back to review (a pass starts, the author has
// feedback, a counted check fails after approval). Only github.pr.ready,
// after a confirmed approval at the heads, marks them ready.
//
// A refusal never fails the loop: it is recorded on the layer
// (ReviewLoopPR.DraftProblem), shown on the run and Shipping pages, and
// tried again at the next return to review.

// ReviewDraftGitHub turns a pull request back into a draft as the author
// App (ReviewPublisher.MarkDraft): false when it was a draft already.
type ReviewDraftGitHub interface {
	MarkDraft(ctx context.Context, repo string, number int) (bool, error)
}

// Why a loop keeps its pull requests drafts, for the log.
const (
	draftWhyOpened = "the review loop opened"
	draftWhyPass   = "a review pass started"
	draftWhyAuthor = "the author has feedback"
	draftWhyCheck  = "a counted check failed after approval"
	draftWhyPushed = "a push after approval"
)

// keepsDraft says whether a loop keeps its pull requests drafts under
// review: an open loop on an agent's pull requests that marks them ready
// once approved. A loop without ready would leave them drafts for good,
// and a person's pull request is theirs to mark.
func keepsDraft(rec *store.ReviewLoop) bool {
	return rec != nil && rec.State == store.ReviewLoopOpenState && rec.AgentAuthor && rec.Ready
}

// keepDraft turns a loop's open layers (numbers, or all when nil) back
// into drafts as it goes back to review, when the loop keeps drafts and
// still owns its pull requests.
func (s *ReviewPassService) keepDraft(ctx context.Context, l ReviewLoop, numbers []int, why string) {
	rec, err := s.db.CurrentReviewLoop(ctx, l.TaskID)
	if err != nil || !keepsDraft(rec) {
		return
	}
	if err := s.db.CheckHandoffReviewWrite(ctx, l.TaskID, 0, l.Owner); err != nil {
		return // no longer the owner's to write to GitHub for
	}
	s.draftLayers(ctx, rec, numbers, why)
}

// draftLayers turns each open, ready layer of rec named in numbers (all
// when nil) into a draft, recording what became of each.
func (s *ReviewPassService) draftLayers(ctx context.Context, rec *store.ReviewLoop, numbers []int, why string) {
	if !keepsDraft(rec) {
		return
	}
	layers, err := s.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		log.Printf("review passes: %s: the layers to keep drafts: %v", rec.ID, err)
		return
	}
	for _, layer := range layers {
		if (numbers == nil || slices.Contains(numbers, layer.Number)) && layer.State != "merged" && layer.State != "closed" {
			s.draftLayer(ctx, rec, layer, why)
		}
	}
}

// draftLayer turns one open layer into a draft unless GitHub has it as one
// already, recording what became of it.
func (s *ReviewPassService) draftLayer(ctx context.Context, rec *store.ReviewLoop, layer store.ReviewLoopPR, why string) {
	gh := s.github(ctx, rec.Repo)
	drafts, ok := gh.(ReviewDraftGitHub)
	if !ok {
		s.draftProblem(rec, layer, "this Legato cannot turn pull requests into drafts")
		return
	}
	pr, state, err := gh.PullRequest(ctx, rec.Repo, layer.Number)
	if err != nil {
		log.Printf("review passes: %s: reading #%d to keep it a draft (%s): %v", rec.ID, layer.Number, why, err)
		return
	}
	if state != "open" {
		return
	}
	at := ""
	if !pr.Draft {
		if _, err := drafts.MarkDraft(ctx, rec.Repo, layer.Number); err != nil {
			s.draftProblem(rec, layer, fmt.Sprintf("the author App cannot turn #%d into a draft: %v", layer.Number, err))
			return
		}
		log.Printf("review passes: %s: turned %s#%d into a draft: %s", rec.ID, rec.Repo, layer.Number, why)
		at = s.now()
	} else if layer.DraftProblem == "" {
		return // a draft already, nothing to record
	}
	// Drafted now, or a draft already: either way no problem stands; a
	// draft Legato did not make records no conversion.
	// codeeval-ignore lost-errors/log-and-continue: GitHub holds the draft, which observePRState below reports; a record not written loses only the mark restoreReady acts on, so the operator marks that layer ready on GitHub
	if err := s.db.SetReviewLoopPRDraft(ctx, rec.ID, layer.Number, true, at, ""); err != nil {
		log.Printf("review passes: %s: recording #%d as a draft: %v", rec.ID, layer.Number, err)
	}
	observePRState(ctx, s.db, s.opts.Bus, rec.Repo, s.opts.Now(), &store.PRMeta{PRNumber: layer.Number, State: "OPEN", IsDraft: true})
	s.changed(rec.HostTask)
}

// restoreReady marks ready again, as the author App, the layers of an
// approved, stewarding loop that Legato turned into drafts after the
// approval (a counted check that failed), once nothing fails and the
// approval still stands at GitHub's heads. Only those drafted after the
// approval: they were ready then, so no gate of the ready step (a brief to
// work) is skipped.
//
// A check fails again at a head the steward marked ready again at (a flaky
// check, or one that only fails on a ready pull request): past
// stewardReadyAgainBudget times at one head the steward stops and the loop
// is stuck, for the operator to decide, rather than flip the pull request
// for ever (LEG-1038). A push starts the count again; Watch again forgets
// it.
func (s *ReviewPassService) restoreReady(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) {
	rec, drafted, ready := s.readyAgain(ctx, l, loop)
	if ready == nil {
		return
	}
	open, err := s.approvedOpenLayers(ctx, rec, s.github(ctx, rec.Repo))
	if err != nil || s.db.CheckHandoffReviewWrite(ctx, l.TaskID, 0, l.Owner) != nil {
		return // not approved at the heads now, or no longer the owner's
	}
	for _, layer := range open {
		was, ok := drafted[layer.number]
		if !layer.draft || !ok {
			continue
		}
		if was.ReadyAgainHead == was.CleanHead && was.ReadyAgainCount >= stewardReadyAgainBudget {
			// codeeval-ignore lost-errors/log-and-continue: the loop is read again on the next tick, which finds the same count and tries again
			if err := s.stuck(ctx, l, loop, fmt.Sprintf(readyAgainBudgetReason, layer.number, was.ReadyAgainCount, short(was.CleanHead))); err != nil {
				log.Printf("review passes: %s: %v", rec.ID, err)
			}
			return
		}
		s.markReadyAgain(ctx, rec, ready, layer.number, was.CleanHead)
	}
}

// stewardReadyAgainBudget is how many times the steward marks a layer
// ready again at one head after a counted check failed there.
const stewardReadyAgainBudget = 2

// readyAgainBudgetReason is a steward stuck at its ready-again budget: the
// layer, the times it was marked ready again and the head.
const readyAgainBudgetReason = "a counted check of #%d failed again after the steward marked it ready again %d times at %s, so it stays a draft: " +
	"re-run the failing check, or have the author push a fix; Watch again lets the steward mark it ready again, End ends the steward"

// readyAgain gives the loop's record, the layers drafted since its
// approval and the App that marks them ready, when restoreReady may act:
// an approved, stewarding loop that keeps drafts, with some layer drafted
// since the approval and no counted check failing. ready is nil otherwise.
func (s *ReviewPassService) readyAgain(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) (*store.ReviewLoop, map[int]store.ReviewLoopPR, ReviewReadyGitHub) {
	rec, err := s.db.CurrentReviewLoop(ctx, l.TaskID)
	if err != nil || !keepsDraft(rec) || !rec.Steward || loop.Phase != ReviewPhaseClean || !approvedAtConfirm(rec) {
		return nil, nil, nil
	}
	ready, ok := s.github(ctx, rec.Repo).(ReviewReadyGitHub)
	if !ok {
		return nil, nil, nil
	}
	drafted := s.draftedSinceApproval(ctx, rec)
	if len(drafted) == 0 || s.failingChecks(ctx, l.TaskID) {
		return nil, nil, nil
	}
	return rec, drafted, ready
}

// markReadyAgain marks one layer ready as the author App at head and
// records it, counting it against the ready-again budget.
func (s *ReviewPassService) markReadyAgain(ctx context.Context, rec *store.ReviewLoop, ready ReviewReadyGitHub, number int, head string) {
	if _, err := ready.MarkReady(ctx, rec.Repo, number); err != nil {
		log.Printf("review passes: %s: marking #%d ready again: %v", rec.ID, number, err)
		return
	}
	log.Printf("review passes: %s: marked %s#%d ready again at %s: its checks settled", rec.ID, rec.Repo, number, short(head))
	// codeeval-ignore lost-errors/log-and-continue: a count not written lets one more ready-again through before the budget stops it
	if err := s.db.CountReviewLoopPRReadyAgain(ctx, rec.ID, number, head); err != nil {
		log.Printf("review passes: %s: counting #%d marked ready again: %v", rec.ID, number, err)
	}
	// codeeval-ignore lost-errors/log-and-continue: GitHub has the layer ready, which observePRState below reports; a stale draft mark makes restoreReady find it ready and do nothing
	if err := s.db.SetReviewLoopPRDraft(ctx, rec.ID, number, false, "", ""); err != nil {
		log.Printf("review passes: %s: recording #%d as ready: %v", rec.ID, number, err)
	}
	observePRState(ctx, s.db, s.opts.Bus, rec.Repo, s.opts.Now(), &store.PRMeta{PRNumber: number, State: "OPEN"})
	s.changed(rec.HostTask)
}

// draftedSinceApproval are the open layers the record has as drafts that
// Legato turned into drafts after the loop's approval was confirmed, and
// whose approval no one has dismissed since (the watch's
// approval_dismissed): a dismissed approval does not stand.
func (s *ReviewPassService) draftedSinceApproval(ctx context.Context, rec *store.ReviewLoop) map[int]store.ReviewLoopPR {
	layers, err := s.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return nil
	}
	out := map[int]store.ReviewLoopPR{}
	for _, layer := range layers {
		if layer.State == "open" && layer.Draft && layer.LegatoDraftedAt > rec.ConfirmedAt && !layer.ApprovalDismissed {
			out[layer.Number] = layer
		}
	}
	return out
}

// draftProblem records why a layer could not be turned into a draft,
// logging it once per change of reason.
func (s *ReviewPassService) draftProblem(rec *store.ReviewLoop, layer store.ReviewLoopPR, problem string) {
	if layer.DraftProblem == problem {
		return
	}
	log.Printf("review passes: %s: %s", rec.ID, problem)
	if err := s.db.SetReviewLoopPRDraft(context.Background(), rec.ID, layer.Number, true, "", problem); err != nil {
		log.Printf("review passes: %s: recording #%d's draft problem: %v", rec.ID, layer.Number, err)
		return
	}
	s.changed(rec.HostTask)
}

// backToAuthor tells the loop's caller the author has feedback, and keeps
// its pull requests drafts while they work on it.
func (s *ReviewPassService) backToAuthor(ctx context.Context, l ReviewLoop) {
	l.stage(ctx, ReviewStageAuthor)
	s.keepDraft(ctx, l, nil, draftWhyAuthor)
}
