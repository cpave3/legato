package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// Scoring shadow reviews (LEG-1093): the pushes read while a real loop
// runs, and each shadow review scored once its loop closed and its shadow
// passes settled (scoreShadowReview, review_shadow_outcomes.go).

// ReviewShadowSettleWait is how long after its loop closed a shadow review
// waits for a shadow pass still starting or reviewing. Past it the shadow
// review is scored without that pass's findings, its state in the
// evidence: a shadow reviewer has no time limit of its own.
const ReviewShadowSettleWait = time.Hour

// recordPush keeps what the author's push before this real pass changed:
// the lines of the previous pass's pinned heads it changed, read from the
// real pass's checkout now, while it is there (the clone may go when the
// loop closes). A pull request the previous pass did not pin, or whose
// head did not move, has no change; one whose change cannot be read is
// listed unread.
func (r *ReviewShadows) recordPush(ctx context.Context, start ReviewShadowStart) {
	if start.Pass <= 1 || start.changed == nil {
		return
	}
	prev, err := r.db.GetReviewLoopPass(ctx, start.LoopID, start.Pass-1)
	if err != nil {
		log.Printf("evals: the push before pass %d of loop %s: %v", start.Pass, start.LoopID, err)
		return
	}
	push := readPush(ctx, prev.Pins, start)
	if err := r.db.PutReviewShadowPush(ctx, push); err != nil {
		log.Printf("evals: the push before pass %d of loop %s: %v", start.Pass, start.LoopID, err)
	}
}

// readPush reads what changed in each pull request from the previous
// pass's head to this one's, as lines of the previous head: the diff is
// read from this head to that one, so its new side is the earlier head.
func readPush(ctx context.Context, prev store.ReviewLoopPins, start ReviewShadowStart) store.ReviewShadowPush {
	before := map[int]string{}
	for _, pin := range prev {
		before[pin.Number] = pin.HeadSHA
	}
	changed := map[string]map[string][][2]int{}
	unread := []string{}
	for _, pin := range start.Pins {
		from := before[pin.Number]
		if from == "" || from == pin.HeadSHA {
			continue
		}
		lines, err := start.changed(ctx, pin.HeadSHA, from)
		if err != nil {
			unread = append(unread, fmt.Sprintf("#%d: %v", pin.Number, err))
			continue
		}
		changed[strconv.Itoa(pin.Number)] = lines
	}
	return store.ReviewShadowPush{LoopID: start.LoopID, Pass: start.Pass - 1, Changed: encodeShadow(changed), Unread: encodeShadow(unread)}
}

// LoopClosed scores the shadow reviews of a real loop that closed, those
// whose shadow passes settled; Watch scores the rest later. It never makes
// the close wait.
func (r *ReviewShadows) LoopClosed(ctx context.Context, loopID string) {
	ctx = context.WithoutCancel(ctx)
	score := func() {
		if err := r.Score(ctx); err != nil {
			log.Printf("evals: scoring the shadow reviews of loop %s: %v", loopID, err)
		}
	}
	if r.opts.Run != nil {
		r.opts.Run(score)
		return
	}
	score()
}

// Score scores each shadow review whose real loop closed and that has no
// outcome yet, once its shadow passes settled (none starting or reviewing,
// or ReviewShadowSettleWait past the close). A shadow review is scored
// once: the first outcome written stands.
func (r *ReviewShadows) Score(ctx context.Context) error {
	due, err := r.db.ReviewShadowTrialsToScore(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range due {
		if err := r.scoreTrial(ctx, d); err != nil {
			errs = append(errs, fmt.Errorf("shadow review %s: %w", d.Trial.ID, err))
		}
	}
	return errors.Join(errs...)
}

// scoreTrial scores one shadow review when its passes settled.
func (r *ReviewShadows) scoreTrial(ctx context.Context, d store.ReviewShadowTrialToScore) error {
	h, err := r.history(ctx, d.Trial)
	if err != nil {
		return err
	}
	if !r.settled(h.Passes, d.ClosedAt) {
		return nil
	}
	score := scoreShadowReview(h)
	evidence, err := json.Marshal(score.Evidence)
	if err != nil {
		return err
	}
	c := score.Counts
	written, err := r.db.InsertReviewShadowOutcome(ctx, store.ReviewShadowOutcome{TrialID: d.Trial.ID, EvalName: d.Trial.EvalName,
		VariantName: d.Trial.VariantName, LoopID: d.Trial.ReviewLoopID, LoopOutcome: d.LoopOutcome,
		ConfirmedByReviewer: c.ConfirmedByReviewer, FixedByAuthor: c.FixedByAuthor, RaisedByPerson: c.RaisedByPerson,
		Unconfirmed: c.Unconfirmed, Matched: c.Matched, Missed: c.Missed, EvidenceJSON: string(evidence), ScoredMs: r.now().UnixMilli()})
	if err == nil && written && r.opts.Bus != nil {
		r.opts.Bus.Publish(events.Event{Type: events.EventEvalScoresChanged, At: r.now(),
			Payload: events.EvalScoresChangedPayload{Evals: []string{d.Trial.EvalName}}})
	}
	return err
}

// history reads what a shadow review is scored from.
func (r *ReviewShadows) history(ctx context.Context, trial store.EvalTrial) (shadowReviewHistory, error) {
	var h shadowReviewHistory
	loopID := trial.ReviewLoopID
	shadows, err := r.db.ReviewShadowPassesOfLoop(ctx, loopID)
	if err != nil {
		return h, err
	}
	for _, p := range shadows {
		if p.TrialID == trial.ID {
			h.Passes = append(h.Passes, p)
		}
	}
	passes, err := r.db.ListReviewLoopPasses(ctx, loopID)
	if err != nil {
		return h, err
	}
	for _, p := range passes {
		h.RealPasses = append(h.RealPasses, p.Pass)
	}
	if h.Findings, err = r.db.ListReviewLoopFindings(ctx, loopID); err != nil {
		return h, err
	}
	if h.Comments, err = r.db.ListReviewLoopItems(ctx, loopID); err != nil {
		return h, err
	}
	h.Pushes, err = r.db.ReviewShadowPushesOfLoop(ctx, loopID)
	return h, err
}

// settled says a shadow review's passes settled: none still starting or
// reviewing, or its loop closed ReviewShadowSettleWait ago (or when, it
// cannot tell).
func (r *ReviewShadows) settled(passes []store.ReviewShadowPass, closedAt string) bool {
	waiting := false
	for _, p := range passes {
		waiting = waiting || holdsPlace(p.State)
	}
	if !waiting {
		return true
	}
	closed, err := time.Parse(time.RFC3339, closedAt)
	return err != nil || !r.now().Before(closed.Add(ReviewShadowSettleWait))
}

func (r *ReviewShadows) now() time.Time {
	if r.opts.Now != nil {
		return r.opts.Now()
	}
	return time.Now()
}
