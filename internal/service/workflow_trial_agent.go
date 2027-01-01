package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// SupportsEvalSession requires the adapter to honor the complete contract.
func SupportsEvalSession(adapter AIToolAdapter) bool {
	a, ok := adapter.(interface{ SupportsEvalSession() bool })
	return ok && a.SupportsEvalSession()
}

// trialSpawnOptions makes an agent a trial run starts a trial's agent
// (LEG-921, spec LEG-905 § Shadow): a shadow run's is unattended, on a
// read-only, throwaway checkout, its execution marked shadow; a pure
// trial's is unattended and marked eval, working in its own clone or
// scratch folder. A run that is no trial's changes nothing. The spawn
// refuses a trial's agent it cannot contain (agentSpawn.checkTrial).
func trialSpawnOptions(trialMode string, opts *AgentSpawnOptions) {
	switch trialMode {
	case store.TrialShadow:
		opts.EvalMark, opts.Unattended, opts.ReadOnlyCheckout, opts.ThrowawayCheckout = store.ExecutionEvalShadow, true, true, true
	case store.TrialPure:
		opts.EvalMark, opts.Unattended = store.ExecutionEvalTrial, true
	}
}

// The codes a trial's step fails with when infrastructure refused its
// agent (LEG-919): a trial whose run fails with one ends unscored: infra,
// and its scores are unknown (infra) (EvalInfraCodes).
const (
	WorkflowStepSandboxOff   = "sandbox_off"
	WorkflowStepNoBroker     = "no_broker"
	WorkflowStepSpawnRefused = "spawn_refused"
	// WorkflowStepInterrupted: a trial's agent whose tmux was lost when
	// Legato stopped (LEG-930). A trial's step is never suspended to be
	// resumed: it fails with this code.
	WorkflowStepInterrupted = "interrupted"
	// WorkflowStepAgentError: a trial's agent whose tool reported an error
	// (activity error, such as Claude Code's StopFailure model_not_found
	// for a model it does not take), or exited, before its step completed
	// (LEG-1031). A trial's agent is unattended: no one answers
	// it, so the trial ends unscored: infra instead of waiting for ever or
	// counting as the subject's fail.
	WorkflowStepAgentError = "agent_error"
)

// trialAgentFailure is the failure of a trial's step whose agent its tool
// left in error before the step completed; nil for a run that is no
// trial's, or an agent that is not in error.
func (s *WorkflowService) trialAgentFailure(ctx context.Context, step store.WorkflowStep, live *store.AgentSession) (*WorkflowStepError, error) {
	if live == nil || live.Activity != store.ActivityError {
		return nil, nil
	}
	run, err := s.store.GetWorkflowRun(ctx, step.RunID)
	if err != nil || run.Run.TrialMode == "" {
		return nil, err
	}
	message := live.AgentKind + ": the agent's tool reported an error before the step completed"
	if variant, err := parseRunVariant(run.Run.VariantJSON); err == nil && variant != nil && variant.Variant.Model != "" {
		message += fmt.Sprintf(" (variant %s asks for model %q, which the tool may not take)", variant.Variant.Name, variant.Variant.Model)
	}
	return &WorkflowStepError{Code: WorkflowStepAgentError, Message: WorkflowStepAgentError + ": " + message, Final: true}, nil
}

// trialSpawnError is a trial's refused spawn as its step's failure, coded
// for its cause and final, so the step's on_failure never keeps the trial's
// run going without its agent (LEG-930); a run that is no trial's keeps the
// error as it is.
func trialSpawnError(trialMode string, err error) error {
	if trialMode == "" || err == nil {
		return err
	}
	code := WorkflowStepSpawnRefused
	switch {
	case errors.Is(err, ErrTrialNeedsSandbox):
		code = WorkflowStepSandboxOff
	case errors.Is(err, ErrSandboxNoBroker):
		code = WorkflowStepNoBroker
	}
	return &WorkflowStepError{Code: code, Err: err, Final: true}
}

// addTrialRefusals says, on each step of a trial run it shows, what the
// step's agents were refused without asking (LEG-921): each refusal the
// credential broker and the host broker audited for the executions of the
// step's attempts, so a shadow's read its rule would have asked for shows
// as refused, never as a silent gap. A run that is no trial's is left as
// it is. What cannot be read is left out: the trace still counts it.
func (s *WorkflowService) addTrialRefusals(ctx context.Context, view *store.WorkflowRunView) {
	if view.Run.TrialMode == "" {
		return
	}
	byPath := map[string][]string{}
	for _, attempt := range view.Attempts {
		execution, err := s.store.AttemptExecution(ctx, attempt.ID, attempt.AgentSessionID)
		if err != nil {
			continue
		}
		entries, err := s.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "refuse", ExecutionID: execution.ID})
		if err != nil {
			continue
		}
		// Oldest first, as they happened.
		for i := len(entries) - 1; i >= 0; i-- {
			byPath[attempt.Path] = append(byPath[attempt.Path], trialRefusalLine(entries[i]))
		}
	}
	for i := range view.Steps {
		step := &view.Steps[i]
		step.TrialRefusals = byPath[step.Path]
		view.Run.TrialRefusals += len(step.TrialRefusals)
	}
}

// trialRefusalLine is one refusal as a step says it: what was refused, and
// why.
func trialRefusalLine(e store.CredentialAuditEntry) string {
	what := strings.TrimSpace(e.Credential + " " + e.Operation)
	if e.Resource != "" {
		what += " on " + e.Resource
	}
	line := what + " was refused without asking"
	if e.Detail != "" {
		line += ": " + e.Detail
	}
	return line
}
