package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// A trial's agent (LEG-921, spec LEG-905 § Shadow): an execution with an
// eval mark, a shadow's (store.ExecutionEvalShadow) or a pure trial's
// (store.ExecutionEvalTrial). It fails closed: it uses a credential only
// for a read whose rule is auto. Anything else is refused at once, never
// asked: a trial raises no approval. Each refusal is audited as any is,
// which is where the trace counts it (broker_refusals).

// credentialReadOperations are the last parts of the operation names that
// only read: a profile's own (Jira's search and read) and Legato's
// (git.read, api.read, actions.read, http.read, mcp.read). Any other
// operation, ssh.login among them (a login could carry a push past
// Legato's proxy), is not a read.
var credentialReadOperations = map[string]bool{"read": true, "search": true}

// credentialRead says an operation only reads.
func credentialRead(operation string) bool {
	last := operation
	if i := strings.LastIndex(operation, "."); i >= 0 {
		last = operation[i+1:]
	}
	return credentialReadOperations[last]
}

// trialMark is an execution's eval mark, "" for one that is no trial's.
// One whose mark cannot be read is taken as a shadow's: it is refused too
// much rather than allowed too much.
func (b *CredentialBroker) trialMark(ctx context.Context, executionID string) string {
	if executionID == "" {
		return ""
	}
	mark, err := b.db.ExecutionEvalMark(ctx, executionID)
	if err != nil {
		return store.ExecutionEvalShadow
	}
	return mark
}

// trialAgent names a trial's agent for a refusal.
func trialAgent(mark string) string {
	if mark == store.ExecutionEvalShadow {
		return "this agent is a shadow run's"
	}
	return "this agent is an eval trial's"
}

// trialOperationRefusal is why a trial's agent is refused an operation
// before any rule is read: it is not a read. "" when it is no trial's, or
// the operation reads.
func (b *CredentialBroker) trialOperationRefusal(ctx context.Context, executionID, operation string) string {
	mark := b.trialMark(ctx, executionID)
	if mark == "" || credentialRead(operation) {
		return ""
	}
	return fmt.Sprintf("%s, which may use a credential only to read, so %s is refused without asking", trialAgent(mark), operation)
}

// trialRuleRefusal is why a trial's agent is refused a read whose rule
// would ask the operator: a trial never asks. "" when it is no trial's,
// or the rule is auto.
func (b *CredentialBroker) trialRuleRefusal(ctx context.Context, executionID, name, operation, resource string, r *config.CredentialRule) string {
	mark := b.trialMark(ctx, executionID)
	if mark == "" || r == nil || r.Approve == "auto" {
		return ""
	}
	return fmt.Sprintf("%s, which never asks the operator: the rule of %s for %s on %s would ask the operator (approve: %s), so it is refused",
		trialAgent(mark), name, operation, orAll(resource), r.Approve)
}
