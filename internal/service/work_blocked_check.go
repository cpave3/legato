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
// declared to wait for it, by the steward of the loop. An agent answers so of
// its own card's pull requests alone; the operator, whose declaration it then
// is, of any. Nothing is read from the reply but the reason. Both are kept, or
// neither.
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
	by, card, err := e.checksCard(ctx, who, loopTask, item)
	if err != nil {
		return "", nil, err
	}
	kept, before, err := e.declareCondition(ctx, by, card, on, shortReason(note))
	if err != nil {
		return "", nil, err
	}
	described, err := e.declared(ctx, []store.WorkConditionRow{kept})
	if err == nil {
		err = AnswerReviewItem(ctx, e.db, loopTask, id, AnswerReplied, note, e.opts.Now())
	}
	if err != nil {
		return "", nil, errors.Join(err, e.db.UndoWorkCondition(context.WithoutCancel(ctx), kept, before))
	}
	e.conditionsChanged(kept.TaskID)
	return loopTask, &described[0], nil
}

// checksCard is the card of the pull request a check fails on, which must be
// one of the loop's, and who declares what it waits for: the loop's steward,
// for an agent of that card, or the operator.
func (e *WorkEngine) checksCard(ctx context.Context, who ReviewAnswerer, loopTask string, item *store.HandoffReviewItem) (by WorkCaller, card string, err error) {
	loop, err := e.loopOfCheck(ctx, loopTask, item)
	if err != nil {
		return by, "", err
	}
	owners := newWorkOwners(e.db)
	card = owners.prByID(ctx, WorkPRID(loop.Repo, item.PR)).Task
	own := owners.answerers(ctx, who)
	switch {
	case owners.err != nil:
		return by, "", owners.err
	case card == "":
		return by, "", fmt.Errorf("%w: #%d is of no card", ErrConditionInvalid, item.PR)
	case who.Operator:
		return OperatorCaller(), card, nil
	case card != own:
		return by, "", fmt.Errorf("%w: #%d is another card's: an agent says what its own card's pull requests wait for; the operator says it of any", ErrConditionNotAllowed, item.PR)
	}
	return WorkCaller{Kind: WorkFromSteward, Name: loop.ID}, card, nil
}

// answerers is the card of the agent that answers.
func (o *workOwners) answerers(ctx context.Context, who ReviewAnswerer) string {
	if owner := o.agentByID(ctx, who.ExecutionID); owner.Task != "" {
		return owner.Task
	}
	return o.task(ctx, who.TaskID)
}

// loopOfCheck is the loop a task hosts, which must hold the pull request a
// check fails on.
func (e *WorkEngine) loopOfCheck(ctx context.Context, loopTask string, item *store.HandoffReviewItem) (*store.ReviewLoop, error) {
	loop, err := e.db.CurrentReviewLoop(ctx, loopTask)
	if err != nil {
		return nil, err
	}
	if loop == nil {
		return nil, fmt.Errorf("%w: %s hosts no review loop", ErrConditionNotAllowed, loopTask)
	}
	layers, err := e.db.ListReviewLoopPRs(ctx, loop.ID)
	if err == nil && !slices.ContainsFunc(layers, func(layer store.ReviewLoopPR) bool { return layer.Number == item.PR }) {
		err = fmt.Errorf("%w: #%d is not of the review loop %s", ErrConditionNotAllowed, item.PR, loop.ID)
	}
	return loop, err
}

// shortReason is a reply as a condition's reason: one line, cut to the length
// a reason may have.
func shortReason(note string) string {
	note = strings.Join(strings.Fields(plainText(note)), " ")
	if len(note) <= maxConditionReason {
		return note
	}
	cut := maxConditionReason - len("…")
	for !utf8.RuneStart(note[cut]) {
		cut--
	}
	return note[:cut] + "…"
}
