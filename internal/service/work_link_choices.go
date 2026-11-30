package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/cpave3/legato/internal/engine/store"
)

// The card the operator chooses for a thread that nothing ties to one
// (LEG-743): a run, a review loop or an agent. The rules of work_links.go
// come first, so a thread that names a card later is that card's.

// WorkViaChosen is the rule of a card that was chosen.
const WorkViaChosen = "chosen"

// ErrThreadInvalid: no thread of that kind is tied to a card by choice. A
// pull request is linked to its card instead (PRTrackingService.LinkPR).
var ErrThreadInvalid = errors.New("no thread of this kind can be tied to a card by choice")

// ChooseCard ties a thread that is tied to no work, or to a card by choice, to
// a card; store.ErrNotFound for no such card, and for another thread. Choosing
// again corrects a choice.
func (e *WorkEngine) ChooseCard(ctx context.Context, by WorkCaller, taskID, kind, threadID string) error {
	if by.Kind != WorkFromOperator && by.Kind != WorkFromReeve {
		return fmt.Errorf("%w: the operator ties a thread to a card", ErrConditionNotAllowed)
	}
	switch kind {
	case store.WorkLinkRun, store.WorkLinkLoop, store.WorkLinkAgent:
	default:
		return fmt.Errorf("%w: %q", ErrThreadInvalid, plainText(kind))
	}
	card, err := e.conditionCard(ctx, taskID)
	if err != nil {
		return err
	}
	if err := RefuseAway(ctx, e.db, card.ID); err != nil {
		return err
	}
	choice := store.WorkLinkChoice{Kind: kind, ThreadID: threadID, TaskID: card.ID, ChosenBy: nameOr(by.Name, by.Kind)}
	before, err := e.db.ChooseWorkLink(ctx, choice, WorkViaChosen, e.opts.Now())
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no %s %q is tied to no work: %w", kind, plainText(threadID), err)
	}
	if err != nil {
		return err
	}
	if before != "" && before != card.ID {
		e.conditionsChanged(before)
	}
	e.conditionsChanged(card.ID)
	return nil
}

// chosen is the card chosen for a thread.
func (o *workOwners) chosen(ctx context.Context, kind, id string) workOwner {
	if o.choices == nil {
		choices, err := o.db.ListWorkLinkChoices(ctx)
		if o.failed(err) {
			return workOwner{}
		}
		o.choices = map[threadKey]string{}
		for _, choice := range choices {
			o.choices[threadKey{choice.Kind, choice.ThreadID}] = choice.TaskID
		}
	}
	return o.named(ctx, WorkViaChosen, o.choices[threadKey{kind, id}])
}
