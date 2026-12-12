package service

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// ReviewLoopBlock is a review loop in brief, as a handoff's summary row and a
// run's review step say it: the
// pass, its phase (reviewing, waiting_for_reviewer, waiting_for_author,
// clean, stuck), the items open, the comments skipped, why it is stuck,
// and each pull request's latest Legato review. A main that predates it
// ignores it.
type ReviewLoopBlock struct {
	Pass         int    `json:"pass"`
	Phase        string `json:"phase"`
	BlockingOpen int    `json:"blocking_open"`
	CommentsOpen int    `json:"comments_open"`
	ChecksOpen   int    `json:"checks_open"`
	// ChecksPending are counted checks not finished on the reviewed
	// heads; ChecksReplied failing ones the author answered by a reply.
	ChecksPending   int          `json:"checks_pending,omitempty"`
	ChecksReplied   int          `json:"checks_replied,omitempty"`
	SkippedComments int          `json:"skipped_comments"`
	Reason          string       `json:"reason,omitempty"`
	Links           []ReviewLink `json:"links,omitempty"`
	// WaitingOn is what a pass that has not started waits on
	// (ReviewWaitingOn*): the author, GitHub, a reviewer slot. Phase then
	// stays reviewing or waiting_for_reviewer, as a main that predates the
	// field reads it.
	WaitingOn string `json:"waiting_on,omitempty"`
	// Preset and PresetDigest are the review preset the loop froze, by
	// the name and digest of the instance that runs it (on a handoff, the
	// worker's): what a main shows of what ran. A loop from before review
	// presets reads as legato-v1. Empty from an older worker.
	Preset       string `json:"preset,omitempty"`
	PresetDigest string `json:"preset_digest,omitempty"`
}

// ReviewLink is a pull request's latest review by Legato.
type ReviewLink struct {
	PR  int    `json:"pr"`
	URL string `json:"url"`
}

// InReview says the review is under way: a pass runs, waits for a
// reviewer, waits for the author, or is clean and waits for checks.
func (b *ReviewLoopBlock) InReview() bool {
	if b == nil {
		return false
	}
	switch b.Phase {
	case ReviewPhaseReviewing, ReviewPhaseWaitingForReviewer, ReviewPhaseWaitingForAuthor:
		return true
	case ReviewPhaseClean:
		return b.ChecksPending > 0
	}
	return false
}

// Stuck says the review needs the person.
func (b *ReviewLoopBlock) Stuck() bool { return b != nil && b.Phase == ReviewPhaseStuck }

// reviewWaitingWords are what a loop waits on, in a few words; one that is
// said by its phase (a reviewer slot) has none.
var reviewWaitingWords = map[string]string{
	ReviewWaitingOnAuthorWorking: "Waiting for the author · working",
	ReviewWaitingOnAuthorWaiting: "Waiting for the author · it waits for an answer",
	ReviewWaitingOnAuthorPush:    "Waiting for the author to push",
	ReviewWaitingOnAuthorReturn:  authorAwaySummary,
	ReviewWaitingOnGitHub:        "Waiting for GitHub",
	ReviewWaitingOnStart:         "Starting the next pass",
}

// Summary is the block in a few words: "Reviewing · pass 2", "Waiting for
// the author · working", "Author fixing · 3 blocking, 1 comment", "Done ·
// approved".
func (b *ReviewLoopBlock) Summary() string {
	if b == nil {
		return ""
	}
	// What the loop waits on, with what is still open beside it.
	waiting := reviewWaitingWords[b.WaitingOn]
	if waiting != "" {
		if counts := b.openCounts(); counts != "" {
			return waiting + " · " + counts
		}
		return waiting
	}
	switch b.Phase {
	case ReviewPhaseReviewing:
		return fmt.Sprintf("Reviewing · pass %d", b.Pass)
	case ReviewPhaseWaitingForReviewer:
		return fmt.Sprintf("Waiting for a reviewer · pass %d", b.Pass+1)
	case ReviewPhaseWaitingForAuthor:
		if counts := b.openCounts(); counts != "" {
			return "Author fixing · " + counts
		}
		return "Author fixing"
	case ReviewPhaseClean:
		summary := "Done · approved"
		if b.ChecksPending > 0 {
			summary = fmt.Sprintf("Approved · waiting for %d %s", b.ChecksPending, plural(b.ChecksPending, "check", "checks"))
		}
		if b.ChecksReplied > 0 {
			summary += fmt.Sprintf(" · %d %s answered by reply", b.ChecksReplied, plural(b.ChecksReplied, "check", "checks"))
		}
		return summary
	case ReviewPhaseStuck:
		return "Review stuck: " + b.Reason
	case ReviewPhaseEnded:
		return "Review ended"
	}
	return ""
}

// openCounts is what the author still has to answer: "3 blocking, 1
// comment, 1 check"; "" for nothing.
func (b *ReviewLoopBlock) openCounts() string {
	var parts []string
	for _, c := range []struct {
		n         int
		one, many string
	}{{b.BlockingOpen, "blocking", "blocking"}, {b.CommentsOpen, "comment", "comments"}, {b.ChecksOpen, "check", "checks"}} {
		if c.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", c.n, plural(c.n, c.one, c.many)))
		}
	}
	return strings.Join(parts, ", ")
}

// ReviewBlock is a card's review as its summary row says it; nil when it
// has none (yet, or no pull request to review).
func (s *ReviewPassService) ReviewBlock(ctx context.Context, taskID string) *ReviewLoopBlock {
	block, _ := s.ReadReviewBlock(ctx, taskID)
	return block
}

// ReadReviewBlock is ReviewBlock, telling a review that could not be read
// from none.
func (s *ReviewPassService) ReadReviewBlock(ctx context.Context, taskID string) (*ReviewLoopBlock, error) {
	loop, err := s.db.GetHandoffReview(ctx, taskID)
	if err != nil || loop == nil {
		return nil, err
	}
	return s.reviewBlock(ctx, taskID, loop), nil
}

func (s *ReviewPassService) reviewBlock(ctx context.Context, taskID string, loop *store.HandoffReview) *ReviewLoopBlock {
	block := &ReviewLoopBlock{Pass: loop.Pass, Phase: loop.Phase, Reason: loop.Reason}
	switch loop.Phase {
	case ReviewPhaseAuthor, ReviewPhaseSkipped:
		if loop.Pass == 0 {
			return nil
		}
		block.Phase = ReviewPhaseWaitingForAuthor
	case ReviewPhaseReady:
		block.Phase = ReviewPhaseReviewing
		if loop.Pass == 0 {
			block.Pass = 1
		}
		block.WaitingOn = s.waitingOn(taskID)
		if loop.Mismatches > 0 {
			block.WaitingOn = ReviewWaitingOnAuthorPush
		}
		if block.WaitingOn == "" {
			block.WaitingOn = ReviewWaitingOnStart
		}
	case ReviewPhaseWaitingForReviewer:
		block.WaitingOn = ReviewWaitingOnReviewerSlot
	case ReviewPhaseClean:
		switch {
		case confirmed(loop):
		case loop.Closed:
			// Closed clean before Confirm read GitHub's heads: it ended,
			// never approved (invariant 9).
			block.Phase = ReviewPhaseEnded
		default:
			// Clean, and not approved until GitHub confirms the heads
			// (invariant 9): the pass is still under way, as a main reads
			// it.
			block.Phase, block.WaitingOn = ReviewPhaseReviewing, ReviewWaitingOnGitHub
		}
	}
	if loop.AwaySince != "" && !loop.Closed {
		block.WaitingOn = ReviewWaitingOnAuthorReturn
	}
	if items, err := currentItems(ctx, s.db, loop); err == nil {
		for _, item := range items {
			if item.Answer != "" {
				continue
			}
			switch item.Kind {
			case ItemBlocking, ItemBrief:
				block.BlockingOpen++
			case ItemComment:
				block.CommentsOpen++
			case ItemCheck:
				block.ChecksOpen++
			}
		}
	}
	block.SkippedComments, block.ChecksPending = loop.SkippedComments, loop.ChecksPending
	if all, err := s.db.ListHandoffReviewItems(ctx, taskID); err == nil {
		for _, item := range all {
			if item.Kind == ItemCheck && !item.Closed && item.Answer == AnswerReplied {
				block.ChecksReplied++
			}
		}
	}
	block.Links = s.latestReviews(ctx, taskID, loop.Pass)
	block.Preset, block.PresetDigest = s.frozenPresetOf(ctx, taskID)
	return block
}

// frozenPresetOf is the name and digest of the review preset the loop
// taskID hosts froze: legato-v1's for one from before review presets,
// none when its record cannot be read.
func (s *ReviewPassService) frozenPresetOf(ctx context.Context, taskID string) (string, string) {
	l, err := s.db.CurrentReviewLoop(ctx, taskID)
	if err != nil || l == nil {
		return "", ""
	}
	if frozen, ok := l.FrozenPreset(); ok {
		return frozen.Name, frozen.Digest
	}
	v1 := legatoV1Resolved()
	return v1.Name, v1.Digest()
}

// latestReviews are the latest Legato review of each pull request of a
// loop's last pass with one, in its order: a pass that posted nothing on a
// pull request (an approval kept) links the earlier review.
func (s *ReviewPassService) latestReviews(ctx context.Context, taskID string, last int) []ReviewLink {
	var order []int
	urls := map[int]string{}
	for pass := last; pass >= 1; pass-- {
		prs, _ := s.db.ListHandoffReviewPRs(ctx, taskID, pass)
		if order == nil {
			for _, pr := range prs {
				if pr.ReviewURL != "" || pr.Event == ReviewKept {
					order = append(order, pr.Number)
				}
			}
			if len(order) == 0 {
				continue
			}
		}
		for _, pr := range prs {
			if _, ok := urls[pr.Number]; !ok && pr.ReviewURL != "" {
				urls[pr.Number] = pr.ReviewURL
			}
		}
	}
	var out []ReviewLink
	for _, n := range order {
		if url := urls[n]; url != "" {
			out = append(out, ReviewLink{PR: n, URL: url})
		}
	}
	return out
}

// StopReview ends a card's review: its handoff ended (Return or Recall,
// Drop, Leave, unpair) or its run was cancelled. The reviewer stops, a pass
// in flight is discarded so nothing more is posted, and a loop that a pass
// runs on or waits to run on ends (ReviewPhaseEnded), so it holds no
// max_concurrent reviewer slot and the next queued loop may start. Ending
// it is one transaction, and repeating it changes nothing.
//
// The loop ends in the store before StopReview waits for the engine: a post
// under way holds it, and finds the loop ended at its next check before a
// GitHub write (mayWrite). It ends again once the engine is free, in case
// that tick saved the loop as it had read it.
func (s *ReviewPassService) StopReview(ctx context.Context, taskID string) {
	end := func() (bool, error) {
		return s.db.EndHandoffReview(ctx, taskID, ReviewOutcomeClosed, "the review loop ended before the pass was posted", s.now())
	}
	endedFirst, err := end()
	// codeeval-ignore lost-errors/log-and-continue: end runs again below, once the engine is free, and that failure ends StopReview
	if err != nil {
		log.Printf("review passes: ending the loop of %s: %v", taskID, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.opts.Agents.KillAgentInSlot(ctx, s.reviewerTask(ctx, taskID), SlotReviewer)
	ended, err := end()
	if err != nil {
		log.Printf("review passes: ending the loop of %s: %v", taskID, err)
		return
	}
	s.setWaiting(taskID, "")
	if ended || endedFirst {
		for _, caller := range s.callers {
			caller.Changed(taskID)
		}
	}
}

// ReviewNote sums up a card's passes and open items for the notes a Return
// or Recall brings back; "" when it had no pass.
func (s *ReviewPassService) ReviewNote(ctx context.Context, taskID string) string {
	block := s.ReviewBlock(ctx, taskID)
	if block == nil {
		return ""
	}
	return reviewNoteText(block, s.openItemTitles(ctx, taskID))
}

func (s *ReviewPassService) openItemTitles(ctx context.Context, taskID string) []string {
	loop, err := s.db.GetHandoffReview(ctx, taskID)
	if err != nil || loop == nil {
		return nil
	}
	items, _ := currentItems(ctx, s.db, loop)
	var out []string
	for _, item := range items {
		if item.Answer == "" && item.Kind != ItemNit {
			out = append(out, fmt.Sprintf("%s on #%d: %s", item.Kind, item.PR, item.Title))
		}
	}
	return out
}

// reviewNoteText is a review block as a note.
func reviewNoteText(block *ReviewLoopBlock, open []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Review passes: %d pass(es); %s.", block.Pass, strings.TrimSuffix(block.Summary(), "."))
	for _, link := range block.Links {
		fmt.Fprintf(&b, "\n- Legato's review of #%d: %s", link.PR, link.URL)
	}
	if len(open) > 0 {
		b.WriteString("\n\nOpen items:")
		for _, item := range open {
			b.WriteString("\n- " + item)
		}
	}
	return b.String()
}

// ReviewBlockNote is a review block as the note a Take back leaves, from
// what the main last heard.
func ReviewBlockNote(block *ReviewLoopBlock) string {
	if block == nil {
		return ""
	}
	return "Last heard of its review: " + reviewNoteText(block, nil)
}
