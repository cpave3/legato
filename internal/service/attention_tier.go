package service

// The tiers of Attention's items (LEG-733): the needs-you rail shows what
// needs the operator and the alerts; the rest is on the Attention page only.
const (
	// AttentionTierNeedsYou is an item only the operator can move on.
	AttentionTierNeedsYou = "needs_you"
	// AttentionTierAlert is something the operator must know of at once.
	AttentionTierAlert = "alert"
	// AttentionTierFYI is everything else.
	AttentionTierFYI = "fyi"
)

// attentionTiers are the signals that are not FYI. Agents' passing states
// (idle or ended before a step is done, interrupted) are, and so are runs
// that ended, what Legato did, and what a restart or an update can fix.
var attentionTiers = map[string]string{
	AttentionSignalApproval:     AttentionTierNeedsYou,
	AttentionSignalPlanDecision: AttentionTierNeedsYou,
	AttentionSignalReviewReady:  AttentionTierNeedsYou,
	AttentionSignalReevePeer:    AttentionTierNeedsYou,

	AttentionSignalOperatorAction:    AttentionTierNeedsYou,
	AttentionSignalOperatorQuestion:  AttentionTierNeedsYou,
	AttentionSignalAgentWaiting:      AttentionTierNeedsYou,
	AttentionSignalWorkflowAgentAsks: AttentionTierNeedsYou,

	AttentionSignalWorkflowManualGate:          AttentionTierNeedsYou,
	AttentionSignalWorkflowGate:                AttentionTierNeedsYou,
	AttentionSignalWorkflowPaused:              AttentionTierNeedsYou,
	AttentionSignalWorkflowReviewBrief:         AttentionTierNeedsYou,
	AttentionSignalWorkflowReviewStuck:         AttentionTierNeedsYou,
	AttentionSignalWorkflowReviewAuthor:        AttentionTierNeedsYou,
	AttentionSignalWorkflowReviewSteward:       AttentionTierNeedsYou,
	AttentionSignalWorkflowMergeWaiting:        AttentionTierNeedsYou,
	AttentionSignalWorkflowTriggerInput:        AttentionTierNeedsYou,
	AttentionSignalWorkflowTriggerConfirmation: AttentionTierNeedsYou,
	AttentionSignalWorkflowTriggerLoopStop:     AttentionTierNeedsYou,

	AttentionSignalPRNeedsYou:    AttentionTierNeedsYou,
	AttentionSignalArgusNeedsYou: AttentionTierNeedsYou,

	AttentionSignalHandoffDone:        AttentionTierNeedsYou,
	AttentionSignalHandoffFailed:      AttentionTierNeedsYou,
	AttentionSignalHandoffLost:        AttentionTierNeedsYou,
	AttentionSignalHandoffReviewStuck: AttentionTierNeedsYou,
	AttentionSignalWorkerNotAccepting: AttentionTierNeedsYou,

	AttentionSignalNativeSecurityIncident: AttentionTierAlert,
	AttentionSignalDevicesReset:           AttentionTierAlert,
	AttentionSignalWorkerUnreachable:      AttentionTierAlert,
	AttentionSignalRestartRolledBack:      AttentionTierAlert,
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
