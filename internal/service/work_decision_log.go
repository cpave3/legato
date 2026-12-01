package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The decisions in the log of states (LEG-742): each that enters, and each
// that leaves, by whose act. A card away on a worker logs its own decision
// here (to bring it home); the worker logs the rest.

// logDecisions logs the decisions an item has that it had not, and those it
// had and has no more.
func (c *workCompute) logDecisions(ctx context.Context, f *WorkFacts, before store.WorkItemRow, now WorkState) {
	had, has := loggedDecisions(workOfRow(before).WorkState), loggedDecisions(now)
	for _, d := range has {
		if !hasDecision(had, d.ID) {
			c.logDecision(f.TaskID, now.State, d, store.WorkDecisionEntered)
		}
	}
	for _, d := range had {
		if !hasDecision(has, d.ID) {
			c.logDecision(f.TaskID, now.State, d, c.leftBy(ctx, f, d))
		}
	}
}

// loggedDecisions are those of a state that this Legato logs.
func loggedDecisions(state WorkState) []WorkDecision {
	if state.Decision == nil {
		return nil
	}
	all := append([]WorkDecision{*state.Decision}, state.Also...)
	away := state.Rule == WorkRuleAway || state.Rule == WorkRuleBringHome || strings.HasPrefix(state.Rule, WorkRuleOfWorker)
	return slices.DeleteFunc(all, func(d WorkDecision) bool { return away && d.Kind != WorkDecideBringHome })
}

func hasDecision(decisions []WorkDecision, id string) bool {
	return slices.ContainsFunc(decisions, func(d WorkDecision) bool { return d.ID == id })
}

func (c *workCompute) logDecision(taskID, state string, d WorkDecision, event string) {
	c.write.Log = append(c.write.Log, store.WorkStateChange{TaskID: taskID, FromState: state, ToState: state, Reason: d.Reason, Cause: c.cause,
		At: c.now.UTC().Format(time.RFC3339), Decision: d.ID, Event: event, Since: d.Since.UTC().Format(time.RFC3339)})
}

// leftBy says by whose act a decision left: the operator's, nobody's, or
// unknown where nothing says.
func (c *workCompute) leftBy(ctx context.Context, f *WorkFacts, d WorkDecision) string {
	parked, err := c.engine.parks(ctx, f.TaskID, d.ID)
	if err != nil {
		return store.WorkDecisionUnknown
	}
	if parked {
		return store.WorkDecisionParked
	}
	if f.Away != nil && d.Kind != WorkDecideBringHome {
		return store.WorkDecisionDecided // the operator handed the card off
	}
	acted, known, err := c.operatorActed(ctx, f, d)
	switch {
	case err != nil || !known:
		return store.WorkDecisionUnknown
	case acted:
		return store.WorkDecisionDecided
	}
	return store.WorkDecisionLeft
}

// operatorActed says whether a decision that left did by the operator's act,
// where that is known.
func (c *workCompute) operatorActed(ctx context.Context, f *WorkFacts, d WorkDecision) (acted, known bool, err error) {
	switch d.Kind {
	case WorkDecideQuestion, WorkDecideApproval:
		return c.answered(ctx, d.thread())
	case WorkDecideGate, WorkDecideManualStep:
		return c.stepActed(ctx, d.thread())
	case WorkDecideStuck:
		return c.unstuckBy(ctx, f, d.thread())
	case WorkDecidePlan:
		return f.planActed(d)
	}
	by := workActed[d.Kind]
	return by != nil && by(f, d), by != nil, nil
}

// workActed say whether the operator acted, where the facts tell.
var workActed = map[string]func(*WorkFacts, WorkDecision) bool{
	WorkDecideBrief:     (*WorkFacts).briefActed,
	WorkDecideMerge:     (*WorkFacts).mergeActed,
	WorkDecideReview:    (*WorkFacts).reviewActed,
	WorkDecideBringHome: func(f *WorkFacts, _ WorkDecision) bool { return f.Away == nil },
}

// planActed is of a plan's verdict. One whose plan is at a later revision may
// have had a verdict before that; a swarm's goes with its verdict and with its
// swarm: neither is known.
func (f *WorkFacts) planActed(d WorkDecision) (acted, known bool, err error) {
	for i := range f.Plans {
		plan := &f.Plans[i]
		if plan.thread() == d.thread() {
			return plan.Status != "proposed", true, nil
		}
		if id, _, _ := strings.Cut(d.thread(), "@"); id == plan.ID {
			return false, false, nil
		}
	}
	return false, !strings.HasPrefix(d.thread(), "swarm:"), nil
}

// reconciledLately is how long before a loop went on a fix of the
// reconciler's may be for it to have made it.
const reconciledLately = 2 * time.Minute

// unstuckBy says whether the operator had a stuck review go on, or end: not
// where the reconciler did, nor where its pull requests ended.
func (c *workCompute) unstuckBy(ctx context.Context, f *WorkFacts, loopID string) (acted, known bool, err error) {
	for _, loop := range f.Loops {
		if loop.ID != loopID {
			continue
		}
		if !loop.Open {
			return slices.Contains([]string{ReviewOutcomeStuck, ReviewOutcomeEnded, ReviewOutcomeCancelled}, loop.Outcome), true, nil
		}
		fixes, err := c.engine.db.ListReviewLoopFixes(ctx, loopID, 1)
		if err != nil {
			return false, false, err
		}
		return len(fixes) == 0 || c.now.Sub(storeTime(fixes[0].At)) > reconciledLately, true, nil
	}
	return false, false, nil
}

func (f *WorkFacts) briefActed(d WorkDecision) bool {
	return slices.ContainsFunc(f.Briefs, func(brief WorkBriefFact) bool { return brief.ID == d.thread() && brief.State == BriefReady })
}

func (f *WorkFacts) mergeActed(d WorkDecision) bool {
	pr := f.prNamed(d.thread())
	return pr != nil && pr.State == PRMerged
}

func (f *WorkFacts) reviewActed(d WorkDecision) bool {
	pr := f.prNamed(d.thread())
	return pr != nil && (pr.State == PRMerged || f.operatorsWord(pr) || pr.Verdict.Has(PRChangesRequested))
}

// answered says whether the operator answered an approval or an operator
// item. An agent that asked in its own terminal says nothing of who answered
// it, nor does a request settled there.
func (c *workCompute) answered(ctx context.Context, id string) (acted, known bool, err error) {
	if item, err := c.engine.db.GetOperatorItem(ctx, id); err == nil {
		by := []string{store.OperatorItemDone, store.OperatorItemAnswered, store.OperatorItemOperatorTurn}
		return slices.Contains(by, item.CloseReason), true, nil
	}
	approval, err := c.engine.db.GetApproval(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return false, false, nil // an agent's own prompt
	}
	if err != nil {
		return false, false, err
	}
	return approval.DecidedBy != "", approval.DecidedBy != "" || approval.Status != store.ApprovalWithdrawn, nil
}

// stepActed says whether a step that waited for the operator went on.
func (c *workCompute) stepActed(ctx context.Context, thread string) (acted, known bool, err error) {
	runID, path, _ := strings.Cut(thread, ":")
	run, err := c.engine.db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return false, false, err
	}
	for _, step := range run.Steps {
		if step.Path == path {
			return !slices.Contains([]string{"cancelled", "waiting", "waiting_manual"}, step.Status), true, nil
		}
	}
	return false, false, nil
}
