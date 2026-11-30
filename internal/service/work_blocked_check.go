package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/store"
)

// AnswerBlockedCheck answers that a failing check fails because of another
// pull request, which must merge first (on: merged:owner/name#12): the answer
// is the reply, and the card of the pull request the check fails on is
// declared to wait for it, by the steward of the loop (by the operator when
// the operator answers). Nothing is read from the reply but the reason. One
// that cannot be declared answers nothing.
func (e *WorkEngine) AnswerBlockedCheck(ctx context.Context, who ReviewAnswerer, id, note, on string) (loopTask string, declared *DeclaredCondition, err error) {
	if loopTask, err = answerableLoop(ctx, e.db, who); err != nil {
		return "", nil, err
	}
	item, err := answerableItem(ctx, e.db, loopTask, id, AnswerReplied, note)
	if err != nil {
		return "", nil, err
	}
	if item.Kind != ItemCheck || !strings.HasPrefix(strings.TrimSpace(on), WorkPredicateMerged+":") {
		return "", nil, fmt.Errorf("%w: a failing check waits for another pull request, as merged:owner/name#12 says; %s is %s", ErrConditionInvalid, id, item.Kind)
	}
	loop, card, err := e.checksCard(ctx, loopTask, item)
	if err != nil {
		return "", nil, err
	}
	by := WorkCaller{Kind: WorkFromSteward, Name: loop}
	if who.Operator {
		by = OperatorCaller()
	}
	if declared, err = e.DeclareCondition(ctx, by, card, on, shortReason(note)); err != nil {
		return "", nil, err
	}
	return loopTask, declared, AnswerReviewItem(ctx, e.db, loopTask, id, AnswerReplied, note, e.opts.Now())
}

// checksCard is the loop a check's item is of, and the card of the pull
// request it fails on, which must be one of the loop's.
func (e *WorkEngine) checksCard(ctx context.Context, loopTask string, item *store.HandoffReviewItem) (loop, card string, err error) {
	rec, err := e.db.CurrentReviewLoop(ctx, loopTask)
	if err != nil {
		return "", "", err
	}
	if rec == nil {
		return "", "", fmt.Errorf("%w: %s hosts no review loop", ErrConditionNotAllowed, loopTask)
	}
	layers, err := e.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return "", "", err
	}
	if !slices.ContainsFunc(layers, func(layer store.ReviewLoopPR) bool { return layer.Number == item.PR }) {
		return "", "", fmt.Errorf("%w: #%d is not of the review loop %s", ErrConditionNotAllowed, item.PR, rec.ID)
	}
	link, err := e.db.GetWorkLink(ctx, store.WorkLinkPR, WorkPRID(rec.Repo, item.PR))
	if errors.Is(err, store.ErrNotFound) || (err == nil && link.TaskID == "") {
		return "", "", fmt.Errorf("%w: #%d is of no card", ErrConditionInvalid, item.PR)
	}
	if err != nil {
		return "", "", err
	}
	return rec.ID, link.TaskID, nil
}

// shortReason is a reply as a condition's reason: one line, cut to the length
// a reason may have.
func shortReason(note string) string {
	note = strings.Join(strings.Fields(note), " ")
	if len(note) <= maxConditionReason {
		return note
	}
	cut := maxConditionReason - len("…")
	for !utf8.RuneStart(note[cut]) {
		cut--
	}
	return note[:cut] + "…"
}
