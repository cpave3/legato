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
	if f.Park != nil {
		return store.WorkDecisionParked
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
	case WorkDecidePlan:
		// A swarm's plan goes with its verdict and with its swarm.
		return f.planActed(d), !strings.HasPrefix(d.thread(), "swarm:"), nil
	}
	by := workActed[d.Kind]
	return by != nil && by(f, d), by != nil, nil
}

// workActed say whether the operator acted, where the facts tell.
var workActed = map[string]func(*WorkFacts, WorkDecision) bool{
	WorkDecideBrief:     (*WorkFacts).briefActed,
	WorkDecideStuck:     func(_ *WorkFacts, d WorkDecision) bool { return !strings.Contains(d.Reason, reviewAuthorUntold) },
	WorkDecideMerge:     (*WorkFacts).mergeActed,
	WorkDecideReview:    (*WorkFacts).reviewActed,
	WorkDecideBringHome: func(f *WorkFacts, _ WorkDecision) bool { return f.Away == nil },
}

func (f *WorkFacts) planActed(d WorkDecision) bool {
	return slices.ContainsFunc(f.Plans, func(plan WorkPlanFact) bool { return plan.ID == d.thread() && plan.Status != "proposed" })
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
