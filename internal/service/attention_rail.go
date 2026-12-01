package service

import "github.com/cpave3/legato/config"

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
	if group, ok := workSignalGroups[signal]; ok {
		return group
	}
	return "legato"
}

// RailView is the items the rail shows under rail, in the order given: those
// that need the operator or alert them (AttentionTierOf) and have a primary
// action, of the groups switched on, each with its group. The items given are
// not changed.
func RailView(items []AttentionItem, rail config.RailConfig) []AttentionItem {
	out := make([]AttentionItem, 0, len(items))
	for _, item := range items {
		group := RailGroupOf(item.SignalKind)
		if AttentionTierOf(item.SignalKind) == AttentionTierFYI || !rail.Shows(group) {
			continue
		}
		if _, ok := PrimaryAction(item.Actions); !ok {
			continue
		}
		item.RailGroup = group
		out = append(out, item)
	}
	return out
}
