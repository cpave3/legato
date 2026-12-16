package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// The ready check's judgement of one layer (LEG-777). A layer counts as
// approved at a head when one of the loop's passes posted legato-reviews'
// APPROVE at that head (or kept one: the layer did not change), and nothing
// overrides it. A COMMENT never withdraws an approval, as on GitHub: a later
// pass that comments on an unchanged layer (a counted check failed then)
// leaves the earlier APPROVE standing. What still refuses, and says so: a
// dismissal on GitHub, a hold, a counted check that fails on the layer now,
// and an outsider's withheld approval (LEG-570). legato-reviews never
// requests changes, so a dismissal is the one override GitHub can show.
//
// The reviews are the loop's own pins, not GitHub's review list: GitHub also
// lists the empty COMMENT reviews a thread reply makes, which mean nothing.

// readyReview is one pass's review of a layer, as the pass pinned it.
type readyReview struct {
	Pass  int
	Head  string
	Event string // APPROVE, COMMENT, kept, or "" when nothing was posted
	// ReviewID is the posted review's, 0 when nothing was posted (kept).
	ReviewID int64
}

// readyLayerFacts is what the ready check knows of one open layer.
type readyLayerFacts struct {
	Number int
	// Head is the head the clean pass approved, which GitHub's head is.
	Head string
	// Reviews are the loop's reviews of the layer, newest pass first, from
	// the clean pass down.
	Reviews []readyReview
	// FailingCheck names a counted check that fails on the layer and is
	// not answered by a reply; "" for none.
	FailingCheck string
	// Outsider: a person-authored loop, whose clean pass's COMMENT is an
	// approval withheld from an author outside the repository.
	Outsider  bool
	Dismissed bool
	Held      bool
}

// readyLayerRefusal is why a layer is not approved at its head, naming the
// reason; "" when it is.
func readyLayerRefusal(f readyLayerFacts) string {
	head := short(f.Head)
	switch {
	case f.Held:
		return fmt.Sprintf("#%d's approval is held", f.Number)
	case f.Dismissed:
		return fmt.Sprintf("#%d's approval at %s was dismissed on GitHub", f.Number, head)
	case f.FailingCheck != "":
		return fmt.Sprintf("#%d's counted check %s fails at %s: its approval waits until the check passes or the author answers it", f.Number, f.FailingCheck, head)
	case f.Outsider && len(f.Reviews) > 0 && f.Reviews[0].Event == ReviewComment:
		return fmt.Sprintf("#%d's approval is withheld: its author is outside the repository", f.Number)
	}
	for _, r := range f.Reviews {
		if r.Head != f.Head {
			break // an approval at another head does not count
		}
		if r.Event == ReviewApprove || r.Event == ReviewKept {
			return ""
		}
	}
	return fmt.Sprintf("#%d has no approval from legato-reviews at %s", f.Number, head)
}

// layerFacts gathers what the ready check knows of a loop's layer: its
// reviews in the loop's passes from the clean pass down, its open counted
// check, and whether its approval is dismissed, held or withheld.
func (s *ReviewPassService) layerFacts(ctx context.Context, rec *store.ReviewLoop, layer store.ReviewLoopPR, items []store.ReviewLoopItem) readyLayerFacts {
	f := readyLayerFacts{Number: layer.Number, Head: layer.CleanHead, Outsider: !rec.AgentAuthor,
		Dismissed: layer.ApprovalDismissed, Held: s.approvalHeld(ctx, rec.ID, layer.Number),
		Reviews: s.layerReviews(ctx, rec, layer)}
	var failing []string
	for _, item := range items {
		if item.Kind == ItemCheck && item.PR == layer.Number && !item.Closed && item.Answer != AnswerReplied {
			failing = append(failing, checkName(item))
		}
	}
	f.FailingCheck = strings.Join(failing, ", ")
	return f
}

// layerReviews are a loop's reviews of a layer, newest pass first, from the
// clean pass down to the first at another head than its clean head.
func (s *ReviewPassService) layerReviews(ctx context.Context, rec *store.ReviewLoop, layer store.ReviewLoopPR) []readyReview {
	var reviews []readyReview
	for pass := rec.CleanPass; pass > 0; pass-- {
		pins, err := s.db.ListHandoffReviewPRs(ctx, rec.HostTask, pass)
		if err != nil {
			break
		}
		for _, pin := range pins {
			if pin.Number == layer.Number {
				reviews = append(reviews, readyReview{Pass: pass, Head: pin.HeadSHA, Event: pin.Event, ReviewID: pin.ReviewID})
			}
		}
		if n := len(reviews); n > 0 && reviews[n-1].Head != layer.CleanHead {
			break // nothing earlier is at this head
		}
	}
	return reviews
}

// countedApproval is the ID of the APPROVE the ready check counts for a
// layer (readyLayerRefusal): the newest of the loop's at its clean head, a
// kept one being the earlier APPROVE it kept: the one its pin names when
// it kept it across a push (LEG-1113), else the APPROVE below it at the
// same head. 0 when there is none. Its
// dismissal, not that of the layer's newest review (a later COMMENT,
// say), is the layer's approval_dismissed.
func countedApproval(reviews []readyReview, head string) int64 {
	for _, r := range reviews {
		if r.Head != head {
			return 0
		}
		if (r.Event == ReviewApprove || r.Event == ReviewKept) && r.ReviewID != 0 {
			return r.ReviewID
		}
	}
	return 0
}
