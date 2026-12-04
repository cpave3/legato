package service

import (
	"fmt"
	"slices"
	"strings"
)

// Conditions (LEG-740): what a work item waits for, each a predicate over a
// target. The predicates answer from the facts alone, as Derive does, which
// is where what they answer counts. Facts are read by work_conditions_read.go.

// The predicates. WorkPredicateWaits is never declared: it is a wait Legato
// itself records (WorkWaitFact), its target the wait's reason.
const (
	WorkPredicateClosed     = "closed"
	WorkPredicateMerged     = "merged"
	WorkPredicateDecided    = "decided"
	WorkPredicateRunning    = "running"
	WorkPredicateReviewedBy = "reviewed_by"
	WorkPredicateWaits      = "waits"
	// WorkPredicateMergedBy is never declared either: the merge of a pull
	// request of the item that is ready, and another person's to merge.
	WorkPredicateMergedBy = "merged_by"
)

// What a predicate answers. Unknown neither clears a condition nor blocks
// anything by itself.
const (
	WorkMet     = "met"
	WorkUnmet   = "unmet"
	WorkUnknown = "unknown"
)

// Who says an item waits: those that are worked out from facts each time,
// then those that are declared, by who.
const (
	WorkFromTicket = "ticket"
	WorkFromStack  = "stack"
	WorkFromLoop   = "shared_loop"
	WorkFromReview = "review"
	WorkFromWait   = "wait"
	WorkFromMerge  = "merge"

	WorkFromAgent    = "agent"
	WorkFromSteward  = "steward"
	WorkFromReeve    = "reeve"
	WorkFromOperator = "operator"
)

// What a target may be, besides a pull request's states and an item's.
const (
	WorkTargetOpen   = "open"
	WorkTargetClosed = "closed"
)

// workPredicates answer each predicate.
var workPredicates = map[string]func(*WorkTargetFact) string{
	WorkPredicateClosed: workClosed, WorkPredicateMerged: workMerged, WorkPredicateDecided: workDecided,
	WorkPredicateRunning: workRunning, WorkPredicateReviewedBy: workReviewed, WorkPredicateWaits: workClosed,
	WorkPredicateMergedBy: workMergedBy,
}

// workClosed is met once the target is closed.
func workClosed(target *WorkTargetFact) string {
	return target.met(target.State == WorkTargetClosed)
}

// workMerged is met once a pull request merged, which nothing undoes. One
// closed instead never meets it.
func workMerged(target *WorkTargetFact) string {
	if target.State == PRMerged {
		return WorkMet
	}
	return target.met(false)
}

// workDecided is met while an item waits for no decision of its own.
func workDecided(target *WorkTargetFact) string {
	return target.met(target.State != WorkNeedsDecision)
}

// workRunning is met once every pull request of an item merged and the
// instance runs a commit that contains them.
func workRunning(target *WorkTargetFact) string {
	switch {
	case target.State != PRMerged:
		return target.met(false)
	case target.Contains == nil:
		return WorkUnknown
	}
	return target.met(*target.Contains)
}

// prSettling says GitHub works out whether a pull request merges: it has
// not said (PRUnknown), or it said and is checking again (PRRechecking).
func prSettling(state string) bool { return state == PRUnknown || state == PRRechecking }

// workReviewed is met once a pull request's merge waits for no required
// review. One that was not read since a push, or whose merge GitHub works
// out, says nothing.
func workReviewed(target *WorkTargetFact) string {
	if target.State == PRUnread || prSettling(target.State) {
		return WorkUnknown
	}
	return target.met(target.State != PRNeedsReview)
}

// workMergedBy is met once a pull request is ready no more: it merged, or it
// is its author's agent's again.
func workMergedBy(target *WorkTargetFact) string {
	if target.State == PRUnread || prSettling(target.State) {
		return WorkUnknown
	}
	return target.met(target.State != PRReady)
}

// met is an answer of a target that is known, and read within its source's
// budget.
func (target *WorkTargetFact) met(met bool) string {
	switch {
	case target.State == "" || target.Behind:
		return WorkUnknown
	case met:
		return WorkMet
	}
	return WorkUnmet
}

// answer is what the condition's predicate says of its target.
func (c *WorkConditionFact) answer() string {
	answer := workPredicates[c.Predicate]
	if answer == nil {
		return WorkUnknown
	}
	return answer(&c.Known)
}

// unmet says the condition is. One whose answer is not known is as it was
// when last known.
func (c *WorkConditionFact) unmet() bool {
	answer := c.answer()
	return answer == WorkUnmet || (answer == WorkUnknown && c.Last == WorkUnmet)
}

// condition is what the item waits for, as it is kept and served.
func (c *WorkConditionFact) condition() WorkCondition {
	out := WorkCondition{ID: c.ID, Predicate: c.Predicate, Target: c.Target, Label: c.Label, Source: c.Source, DeclaredBy: c.DeclaredBy,
		Reason: c.Reason, On: c.On, Answer: c.answer()}
	if out.Answer == WorkUnknown && c.unmet() {
		out.Answer, out.LastKnown = WorkUnmet, true
	}
	if c.OfTask != "" {
		out.Of = &WorkConditionOf{TaskID: c.OfTask, Key: c.OfKey}
	}
	return out
}

// conditions are those of the item that are not met.
func (f *WorkFacts) conditions() []WorkCondition {
	out := []WorkCondition{}
	for i := range f.Conditions {
		if c := f.Conditions[i].condition(); c.Answer != WorkMet {
			out = append(out, c)
		}
	}
	return out
}

// waits are the item's unmet conditions.
func (f *WorkFacts) waits() []*WorkConditionFact {
	var out []*WorkConditionFact
	for i := range f.Conditions {
		if c := &f.Conditions[i]; c.unmet() {
			out = append(out, c)
		}
	}
	return out
}

// landable are the item's open pull requests that can land without any of
// what it waits for: a condition holds the whole item, or one pull request.
// Being stacked on one that waits holds a pull request too, but only its
// landing: one whose own work is not finished is as it would be without that.
func (f *WorkFacts) landable() []*WorkPRFact {
	open, held := f.openPRs(), map[*WorkPRFact]bool{}
	for range open {
		for _, pr := range open {
			base := func(base *WorkPRFact) bool { return held[base] && pr.stackedOn(base) }
			heldByReview := f.waitsFor(pr, true) || slices.ContainsFunc(open, base)
			held[pr] = held[pr] || f.waitsFor(pr, false) || (heldByReview && f.finished(pr))
		}
	}
	return slices.DeleteFunc(open, func(pr *WorkPRFact) bool { return held[pr] })
}

// waitsFor says an unmet condition holds a pull request: of a stack it stands
// in, or any other.
func (f *WorkFacts) waitsFor(pr *WorkPRFact, stack bool) bool {
	return slices.ContainsFunc(f.waits(), func(c *WorkConditionFact) bool {
		return (c.Source == WorkFromStack) == stack && (c.On == "" || c.On == pr.id())
	})
}

// finished says a pull request's own work is: its review loop approved it, or
// nothing but a review that someone is giving is left of its merge.
func (f *WorkFacts) finished(pr *WorkPRFact) bool {
	if f.loopOf(pr) != nil && f.loopAllows(pr) {
		return true
	}
	if pr.failing() != "" {
		return false
	}
	if pr.Verdict.State == PRReady {
		return true
	}
	return pr.onlyReviewLeft() && (len(pr.ApprovedBy) > 0 || f.reviewOwed(pr))
}

// reviewOwed says someone else owes a pull request its review.
func (f *WorkFacts) reviewOwed(pr *WorkPRFact) bool {
	return slices.ContainsFunc(f.waits(), func(c *WorkConditionFact) bool { return c.Source == WorkFromReview && c.On == pr.id() })
}

// stackedOn says a pull request is stacked on another.
func (pr *WorkPRFact) stackedOn(base *WorkPRFact) bool {
	return pr.BaseBranch != "" && pr.BaseBranch == base.HeadBranch && strings.EqualFold(pr.Repo, base.Repo)
}

// id names a pull request as WorkPRID does.
func (pr *WorkPRFact) id() string { return fmt.Sprintf("%s#%d", strings.ToLower(pr.Repo), pr.Number) }

// allHeld says the item waits, and nothing of it can land meanwhile.
func (f *WorkFacts) allHeld() bool {
	return len(f.waits()) > 0 && len(f.landable()) == 0
}

// moves says a thread of the item goes on by itself: an agent works, a step
// is under way, or a review loop reviews.
func (f *WorkFacts) moves() bool {
	working := func(agent WorkAgentFact) bool {
		return agent.running() && (agent.Activity == "working" || agent.Activity == "background")
	}
	underWay := func(step WorkStepFact) bool { return step.Status == "running" && step.Type != "" && !step.Moot }
	return slices.ContainsFunc(f.Agents, working) || f.reviewing() ||
		slices.ContainsFunc(f.Runs, func(run WorkRunFact) bool { return run.Live && slices.ContainsFunc(run.Steps, underWay) })
}

// reviewing says a loop that concerns the item is at its review, not
// stopped.
func (f *WorkFacts) reviewing() bool {
	for i := range f.Loops {
		if loop := &f.Loops[i]; loop.Open && loop.Phase != ReviewPhaseStuck && f.concerns(loop) && f.reviewState(loop) != nil {
			return true
		}
	}
	return false
}
