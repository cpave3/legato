package service

import (
	"context"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// railGroups maps each signal kind to the group of the needs-you rail it is
// switched with (config.RailConfig). A kind not here is Legato's; an FYI
// kind is never on the rail, whichever group it is in.
var railGroups = map[string]string{
	AttentionSignalNativeSecurityIncident: "legato",

	AttentionSignalOperatorAction:   "actions",
	AttentionSignalOperatorQuestion: "questions",

	AttentionSignalApproval: "approvals",

	AttentionSignalAgentWaiting:       "agents",
	AttentionSignalAgentError:         "agents",
	AttentionSignalManagedHookWarning: "agents",

	AttentionSignalWorkflowManualGate:          "workflows",
	AttentionSignalWorkflowAgentAsks:           "workflows",
	AttentionSignalWorkflowWaitingAgent:        "workflows",
	AttentionSignalWorkflowPaused:              "workflows",
	AttentionSignalWorkflowFailed:              "workflows",
	AttentionSignalWorkflowReviewStuck:         "workflows",
	AttentionSignalWorkflowReviewAuthor:        "workflows",
	AttentionSignalWorkflowReviewSteward:       "workflows",
	AttentionSignalWorkflowReviewIdle:          "workflows",
	AttentionSignalWorkflowReviewBrief:         "workflows",
	AttentionSignalWorkflowMergeWaiting:        "workflows",
	AttentionSignalWorkflowGate:                "workflows",
	AttentionSignalWorkflowCompletion:          "workflows",
	AttentionSignalWorkflowTriggerInput:        "workflows",
	AttentionSignalWorkflowTriggerConfirmation: "workflows",
	AttentionSignalWorkflowTriggerFailed:       "workflows",
	AttentionSignalWorkflowTriggerLoopStop:     "workflows",

	AttentionSignalPlanDecision: "plans",

	AttentionSignalReviewReady: "review",
	AttentionSignalHandoffDone: "review",

	AttentionSignalPRMergeBlocked: "merge",
	AttentionSignalPRNeedsYou:     "merge",
	AttentionSignalArgusCase:      "merge",
	AttentionSignalArgusNeedsYou:  "merge",
}

// RailGroupOf is the rail group of a signal kind: "legato" for one with no
// group of its own.
func RailGroupOf(signal string) string {
	if group, ok := railGroups[signal]; ok {
		return group
	}
	return "legato"
}

// RailAsks is what agents' executions already ask the operator, so the rail
// can show one item for one wait. The zero value asks nothing.
type RailAsks struct {
	// blocked is the executions with a pending approval or an open
	// operator item that asks something: their Waiting item says nothing
	// more.
	blocked map[string]bool
	// tasks is the tasks whose agents have one of those.
	tasks map[string]bool
	// questioned is the executions with a pending question approval: their
	// operator questions repeat it.
	questioned map[string]bool
	// operatorExecution is each open operator item's execution.
	operatorExecution map[string]string
}

// RailAsks reads what agents' executions ask now: their pending approvals
// and their open operator items.
func (s *AttentionService) RailAsks(ctx context.Context) (RailAsks, error) {
	approvals, err := s.store.ListApprovals(ctx, store.ApprovalFilter{Status: store.ApprovalPending})
	if err != nil {
		return RailAsks{}, err
	}
	items, err := s.store.ListOpenOperatorItems(ctx)
	if err != nil {
		return RailAsks{}, err
	}
	asks := RailAsks{blocked: map[string]bool{}, tasks: map[string]bool{}, questioned: map[string]bool{}, operatorExecution: map[string]string{}}
	for _, approval := range approvals {
		if approval.ExecutionID == "" {
			continue
		}
		asks.blocked[approval.ExecutionID] = true
		asks.tasks[approval.TaskID] = true
		if approval.Source == ApprovalSourceAgentQuestion {
			asks.questioned[approval.ExecutionID] = true
		}
	}
	for _, item := range items {
		// Only an item the rail shows stands for its agent's wait: a note
		// that is FYI does not.
		if item.ExecutionID == "" || AttentionTierOf(operatorItemSignals[item.Kind]) == AttentionTierFYI {
			continue
		}
		asks.blocked[item.ExecutionID] = true
		asks.tasks[item.TaskID] = true
		asks.operatorExecution[item.ID] = item.ExecutionID
	}
	return asks, nil
}

// repeats says whether the rail leaves item out because another item of
// the same wait says it: an agent's Waiting while it has an approval or an
// operator item, and its operator question while it asks one with its
// tool's own question prompt.
func (a RailAsks) repeats(item AttentionItem) bool {
	switch {
	case item.Producer == "agents" && item.SignalKind == AttentionSignalAgentWaiting:
		return a.blocked[item.SourceKey]
	case item.SignalKind == AttentionSignalWorkflowAgentAsks:
		return a.tasks[item.TaskID]
	case item.Producer == OperatorItemsAttentionProducer && item.SignalKind == AttentionSignalOperatorQuestion:
		execution, ok := a.operatorExecution[item.SourceKey]
		return ok && a.questioned[execution]
	}
	return false
}

// RailView is the items the rail shows under rail: those that need the
// operator or alert them (AttentionTierOf) and have a primary action, of the
// groups switched on, each with its group, less those that repeat another
// item of the same wait (asks) or of the same pull request. The items given
// are not changed.
func RailView(items []AttentionItem, rail config.RailConfig, asks RailAsks) []AttentionItem {
	// A pull request a run waits for the operator to merge is that item's.
	merging := map[string]bool{}
	for _, item := range items {
		if item.SignalKind == AttentionSignalWorkflowMergeWaiting {
			merging[pullRequestHref(item)] = true
		}
	}
	out := make([]AttentionItem, 0, len(items))
	for _, item := range items {
		group := RailGroupOf(item.SignalKind)
		if AttentionTierOf(item.SignalKind) == AttentionTierFYI || !rail.Shows(group) || asks.repeats(item) {
			continue
		}
		if _, ok := PrimaryAction(item.Actions); !ok {
			continue
		}
		if item.SignalKind == AttentionSignalPRNeedsYou && merging[pullRequestHref(item)] {
			continue
		}
		item.RailGroup = group
		out = append(out, item)
	}
	return out
}

// pullRequestHref is the pull request an item's open_pr action opens.
func pullRequestHref(item AttentionItem) string {
	for _, action := range item.Actions {
		if action.ID == "open_pr" {
			return action.Href
		}
	}
	return ""
}
