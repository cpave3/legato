package service

// The tiers of Attention's items (LEG-733): the Attention rail shows what
// needs the operator and the alerts; the rest is on the Attention page only.
const (
	// AttentionTierNeedsYou is an item only the operator can move on.
	AttentionTierNeedsYou = "needs_you"
	// AttentionTierAlert is something the operator must know of at once.
	AttentionTierAlert = "alert"
	// AttentionTierFYI is everything else.
	AttentionTierFYI = "fyi"
)

// attentionTiers are the signals that are not FYI: a decision of the work, as
// every decision is the operator's; what is asked with no work item to ask it
// of; and the alerts. What Legato did, and what a restart or an update can fix,
// is FYI, and so are the kinds that are made no more (LEG-747).
var attentionTiers = map[string]string{
	AttentionSignalWorkQuestion:  AttentionTierNeedsYou,
	AttentionSignalWorkApproval:  AttentionTierNeedsYou,
	AttentionSignalWorkPlan:      AttentionTierNeedsYou,
	AttentionSignalWorkDesign:    AttentionTierNeedsYou,
	AttentionSignalWorkBrief:     AttentionTierNeedsYou,
	AttentionSignalWorkGate:      AttentionTierNeedsYou,
	AttentionSignalWorkManual:    AttentionTierNeedsYou,
	AttentionSignalWorkStuck:     AttentionTierNeedsYou,
	AttentionSignalWorkMerge:     AttentionTierNeedsYou,
	AttentionSignalWorkReview:    AttentionTierNeedsYou,
	AttentionSignalWorkBringHome: AttentionTierNeedsYou,
	AttentionSignalWorkStall:     AttentionTierNeedsYou,
	AttentionSignalWorkCycle:     AttentionTierNeedsYou,
	AttentionSignalWorkAway:      AttentionTierNeedsYou,

	AttentionSignalApproval:         AttentionTierNeedsYou,
	AttentionSignalOperatorAction:   AttentionTierNeedsYou,
	AttentionSignalOperatorQuestion: AttentionTierNeedsYou,
	AttentionSignalReevePeer:        AttentionTierNeedsYou,
	AttentionSignalArgusNeedsYou:    AttentionTierNeedsYou,

	AttentionSignalWorkflowTriggerInput:        AttentionTierNeedsYou,
	AttentionSignalWorkflowTriggerConfirmation: AttentionTierNeedsYou,
	AttentionSignalWorkflowTriggerLoopStop:     AttentionTierNeedsYou,

	AttentionSignalWorkUntied:             AttentionTierAlert,
	AttentionSignalNativeSecurityIncident: AttentionTierAlert,
	AttentionSignalDevicesReset:           AttentionTierAlert,
	AttentionSignalWorkerUnreachable:      AttentionTierAlert,
	AttentionSignalWorkerNotAccepting:     AttentionTierAlert,
	AttentionSignalRestartRolledBack:      AttentionTierAlert,
	AttentionSignalSSHAgentUnserved:       AttentionTierAlert,
	AttentionSignalKnowledgeSync:          AttentionTierAlert,
}

// AttentionTierOf is the tier of a signal kind: FYI for one given none.
func AttentionTierOf(signal string) string {
	if tier, ok := attentionTiers[signal]; ok {
		return tier
	}
	return AttentionTierFYI
}

// PrimaryAction is the action that resolves an item: the one its producer
// marks primary.
func PrimaryAction(actions []AttentionAction) (AttentionAction, bool) {
	for _, action := range actions {
		if action.Intent == "primary" {
			return action, true
		}
	}
	return AttentionAction{}, false
}
