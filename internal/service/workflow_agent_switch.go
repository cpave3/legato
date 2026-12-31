package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Switching a step's agent mid-step (LEG-1134). The operator's antigravity
// agent ran out of quota with unpublished work: four commits and seven dirty
// files no retry could keep, since a retry of a repo step starts a new
// clone. A switch stops the old writer, starts a fresh session of another
// tool in the same checkout, and points the same attempt — the same run,
// step, inputs, declared outputs and completion contract — at it, before the
// replacement's launch command is typed. No provider changes anything on
// its own: every switch is the operator's explicit request.

// switchClaimStale is how long an open switch row is another Legato's: a
// step still suspended that long after the row was made was left by a
// process that died, and the operator's next request finishes it.
const switchClaimStale = 2 * time.Minute

// WorkflowSwitchError refuses a switch with its code, which the API answers
// 409 with and the run page shows beside the choice.
type WorkflowSwitchError struct {
	Code    string
	Message string
	Err     error
}

func (e *WorkflowSwitchError) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *WorkflowSwitchError) Unwrap() error { return e.Err }

// The reasons a switch is refused, before anything is stopped or started.
const (
	// WorkflowSwitchNotWaiting: the step no longer waits on an agent
	// (completed, failed, cancelled, or never an agent step at all).
	WorkflowSwitchNotWaiting = "step_not_waiting"
	// WorkflowSwitchNotSwitchable: the step's executor cannot switch the
	// agent it waits on (only agent.run can).
	WorkflowSwitchNotSwitchable = "step_not_switchable"
	// WorkflowSwitchInProgress: another switch of the same attempt is under
	// way, on this Legato or another.
	WorkflowSwitchInProgress = "switch_in_progress"
	// WorkflowSwitchSuspended: the step is suspended with no switch to
	// finish: Legato stopped while the agent worked (resume or retry it).
	WorkflowSwitchSuspended = "step_suspended"
	// WorkflowSwitchUnknownTool: no agent tool of that name is configured.
	WorkflowSwitchUnknownTool = "unknown_tool"
	// WorkflowSwitchSameTool: the tool named is the one already running, and
	// no model or tier change was asked for.
	WorkflowSwitchSameTool = "same_tool"
	// WorkflowSwitchToolCannotStart: the tool cannot start a session here.
	WorkflowSwitchToolCannotStart = "tool_cannot_start"
	// WorkflowSwitchAgentActive: the old agent's turn is still active; the
	// operator's confirmation stops it mid-turn.
	WorkflowSwitchAgentActive = "agent_active"
	// WorkflowSwitchTrial: an eval trial's run is never switched.
	WorkflowSwitchTrial = "trial_run"
	// WorkflowSwitchCheckoutGone: the checkout the work is in no longer
	// exists; there is nothing to carry over (retry the step).
	WorkflowSwitchCheckoutGone = "checkout_gone"
)

// SwitchAgentRequest names the replacement for a step's agent.
type SwitchAgentRequest struct {
	// Tool is the agent tool to switch to, an adapter's name.
	Tool string
	// Model is an optional model of that tool, passed to its launch.
	Model string
	// Confirm says the operator meant to stop an agent whose turn is still
	// active. A quota-limited or idle agent needs no confirmation.
	Confirm bool
	// RequestedBy names who asked, kept on the switch's record.
	RequestedBy string
}

// SwitchAgentOptions is what switching a step's agent would be: the agent
// at work now, the checkout the replacement works in, what carries over,
// and the tools a switch can start. Refusal says why the step cannot be
// switched, "" when it can.
type SwitchAgentOptions struct {
	RunID     string `json:"run_id"`
	StepID    string `json:"step_id"`
	AttemptID string `json:"attempt_id"`
	// Current is the agent at work now.
	Current SwitchAgentCurrent `json:"current"`
	// Checkout is where the replacement works, and what the old agent left
	// there.
	Checkout SwitchAgentCheckout `json:"checkout"`
	// Carries are the lines of what the replacement receives (the dialog
	// lists them verbatim).
	Carries []string `json:"carries"`
	// Tools are the agent tools a switch can start, the current one
	// included (a model or tier change on the same tool is a switch too).
	Tools []string `json:"tools"`
	// Switching is the switch still under way for the attempt, nil when
	// none is.
	Switching *store.WorkflowAgentSwitch `json:"switching"`
	// Refusal is why the step cannot be switched, "" when it can.
	Refusal string `json:"refusal"`
}

// SwitchAgentCurrent is the agent a switch would stop.
type SwitchAgentCurrent struct {
	Agent      string `json:"agent"`
	Activity   string `json:"activity"`
	WorkingDir string `json:"working_dir"`
	// NeedsConfirm says the agent's turn is active, so a switch asks first.
	NeedsConfirm bool `json:"needs_confirm"`
}

// SwitchAgentCheckout is where a step's replacement agent works.
type SwitchAgentCheckout struct {
	Dir     string `json:"dir"`
	Branch  string `json:"branch"`
	Repo    string `json:"repo"`
	CloneID int64  `json:"clone_id"`
	// Commits and Uncommitted are what the checkout holds: the commits on
	// the branch, and the files not committed, untracked included.
	Commits     int `json:"commits"`
	Uncommitted int `json:"uncommitted"`
}

// workflowAgentSwitcher is an executor whose steps wait on an agent the
// operator can switch: it knows the tools (its runner's adapters), how to
// stop the step's agent as the workflow's own control does, and how to
// start a replacement with the step's assignment.
type workflowAgentSwitcher interface {
	// SwitchOptions says what a switch of the step's agent would be, and,
	// with req naming a tool, refuses one that cannot start (the preflight,
	// before anything is stopped).
	SwitchOptions(ctx context.Context, step ResolvedWorkflowStep, attempt store.WorkflowStepAttempt, old *store.AgentSession, req *SwitchAgentRequest) (SwitchAgentOptions, error)
	// SwitchAgent stops old (when one runs) and starts req's replacement on
	// the same attempt and checkout, calling bind with the new session
	// before its launch command is typed. The attempt has been suspended;
	// bind puts it back to waiting on the replacement.
	SwitchAgent(ctx context.Context, step ResolvedWorkflowStep, attempt store.WorkflowStepAttempt, old *store.AgentSession, req SwitchAgentRequest, bind func(store.AgentSession) error) (*store.AgentSession, error)
}

// switchState is a step's attempt as a switch sees it.
type switchState struct {
	at      *runAt
	step    ResolvedWorkflowStep
	attempt store.WorkflowStepAttempt
	// old is the agent the switch stops, nil when none runs.
	old *store.AgentSession
	// reentry says the attempt is suspended with a switch to finish: the
	// old agent is already gone.
	reentry bool
}

// switchRefusal is a typed refusal of a switch.
func switchRefusal(code, message string) *WorkflowSwitchError {
	return &WorkflowSwitchError{Code: code, Message: message}
}

// readSwitchState loads the attempt a switch would act on, and refuses what
// cannot be switched. req nil only asks what a switch would be: refusals are
// returned the same, and the caller turns them into the view's Refusal.
func (s *WorkflowService) readSwitchState(ctx context.Context, runID, path string, req *SwitchAgentRequest) (*switchState, *WorkflowSwitchError, error) {
	at, err := s.loadExecution(ctx, runID, path)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, err
		}
		return nil, nil, err
	}
	view := at.view
	var attempt *store.WorkflowStepAttempt
	for i := range view.Attempts {
		candidate := &view.Attempts[i]
		if candidate.Path == path && candidate.AttemptNumber == at.row.LatestAttempt {
			attempt = candidate
			break
		}
	}
	if attempt == nil {
		return nil, switchRefusal(WorkflowSwitchNotWaiting, fmt.Sprintf("step %q has no attempt to switch", path)), nil
	}
	if _, ok := s.executors[attempt.ExecutorType].(workflowAgentSwitcher); !ok {
		return nil, switchRefusal(WorkflowSwitchNotSwitchable, fmt.Sprintf("step %q runs %q, whose agent Legato cannot switch; retry the step instead", path, attempt.ExecutorType)), nil
	}

	// The step as its attempt started it: the assignment the replacement
	// receives is built from these resolved inputs.
	var with map[string]any
	if err := json.Unmarshal([]byte(at.row.ResolvedInputsJSON), &with); err != nil {
		return nil, nil, fmt.Errorf("step %s: %w", path, err)
	}
	step := ResolvedWorkflowStep{
		RunID: runID, AttemptID: attempt.ID, TaskID: view.Run.TaskID, RelatedTaskID: view.Run.RelatedTaskID,
		StepID: path, Title: at.step.Title, Type: at.step.Type, With: with, Outputs: at.step.Outputs,
		SchemaVersion: at.definition.SchemaVersion, WaitFor: workflowengine.EffectiveWaitFor(*at.step),
		WorkflowHooksOff: at.definition.HooksOff(), TrialMode: view.Run.TrialMode, DefinitionSource: view.Run.DefinitionSource,
	}

	state := &switchState{at: at, step: step, attempt: *attempt}
	if session, err := s.switchOldAgent(ctx, *attempt); err != nil {
		return nil, nil, err
	} else {
		state.old = session
	}

	// A switch under way, or one a crashed Legato left half-done.
	open, err := s.store.OpenWorkflowAgentSwitch(ctx, attempt.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, nil, err
	}
	last, err := s.store.LastWorkflowAgentSwitch(ctx, attempt.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, nil, err
	}

	switch attempt.Status {
	case "waiting_agent":
		if view.Run.Status != "running" {
			return nil, switchRefusal(WorkflowSwitchNotWaiting, fmt.Sprintf("run %s is %s; its step cannot be switched", runID, view.Run.Status)), nil
		}
		if open != nil && !open.Stale(time.Now(), switchClaimStale) {
			return nil, switchRefusal(WorkflowSwitchInProgress, "a switch of this attempt is already under way"), nil
		}
		if open != nil {
			// A stale open row beside a step that waits on a live agent: the
			// switch finished and only this record was left behind. Close it
			// and go on.
			if err := s.store.FinishWorkflowAgentSwitch(ctx, open.ID, store.WorkflowSwitchDone, "closed by a later request: its replacement runs"); err != nil {
				return nil, nil, err
			}
			open = nil
		}
		if state.old == nil {
			return nil, switchRefusal(WorkflowSwitchNotWaiting, "the step's agent has ended; retry the step to start the work again"), nil
		}
	case store.WorkflowSuspended:
		// A switch finishes only its own half-done work: a step Legato
		// suspended when it stopped is resumed or retried instead.
		if last == nil {
			return nil, switchRefusal(WorkflowSwitchSuspended, "the step is suspended with no switch to finish; resume its agent or retry the step"), nil
		}
		if open != nil && !open.Stale(time.Now(), switchClaimStale) {
			return nil, switchRefusal(WorkflowSwitchInProgress, "a switch of this attempt is under way on another Legato; ask again a little later"), nil
		}
		if state.old != nil {
			return nil, switchRefusal(WorkflowSwitchNotWaiting, "the step's slot has an agent again; resume the step instead"), nil
		}
		state.reentry = true
	default:
		return nil, switchRefusal(WorkflowSwitchNotWaiting, fmt.Sprintf("the attempt is %s; a switch needs the step waiting on its agent", attempt.Status)), nil
	}

	// Refusals that need no agent to exist.
	if view.Run.TrialMode != "" {
		return nil, switchRefusal(WorkflowSwitchTrial, "an eval trial's step is never switched; the trial ends and the eval says why"), nil
	}
	if state.old != nil && state.old.Activity == store.ActivityWorking && (req == nil || !req.Confirm) {
		return nil, switchRefusal(WorkflowSwitchAgentActive, fmt.Sprintf("the %s agent's turn is still active; confirm the switch to stop it mid-turn (its work stays in the checkout)", state.old.AgentKind)), nil
	}
	return state, nil, nil
}

// switchOldAgent is the running agent the attempt waits on, nil when it has
// none.
func (s *WorkflowService) switchOldAgent(ctx context.Context, attempt store.WorkflowStepAttempt) (*store.AgentSession, error) {
	if attempt.AgentSessionID == nil {
		return nil, nil
	}
	session, err := s.store.GetAgentSessionByID(ctx, *attempt.AgentSessionID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if session.Status != "running" {
		return nil, nil
	}
	return session, nil
}

// SwitchStepAgentOptions says what switching the step's agent would be, for
// the run page's choice: the current agent, the checkout, what carries
// over, and the tools a switch can start.
func (s *WorkflowService) SwitchStepAgentOptions(ctx context.Context, runID, path string) (SwitchAgentOptions, error) {
	state, refusal, err := s.readSwitchState(ctx, runID, path, nil)
	if err != nil {
		return SwitchAgentOptions{}, err
	}
	if refusal != nil {
		return SwitchAgentOptions{RunID: runID, StepID: path, Refusal: refusal.Message}, nil
	}
	switcher := s.executors[state.attempt.ExecutorType].(workflowAgentSwitcher)
	options, err := switcher.SwitchOptions(ctx, state.step, state.attempt, state.old, nil)
	if err != nil {
		return SwitchAgentOptions{}, err
	}
	options.RunID, options.StepID, options.AttemptID = runID, path, state.attempt.ID
	return options, nil
}

// SwitchStepAgent stops the step's agent and starts a fresh session of
// req's tool on the same attempt, in the same checkout, under the same
// completion contract. The step keeps its run, its attempt and its
// declared outputs; only the agent writing changes. Nothing is retried or
// re-cloned, and a switch that cannot start its replacement leaves the
// attempt suspended and recoverable, its checkout intact.
func (s *WorkflowService) SwitchStepAgent(ctx context.Context, runID, path string, req SwitchAgentRequest) (*store.WorkflowRunView, error) {
	req.Tool, req.Model = strings.TrimSpace(req.Tool), strings.TrimSpace(req.Model)
	state, refusal, err := s.readSwitchState(ctx, runID, path, &req)
	if err != nil {
		return nil, err
	}
	if refusal != nil {
		return nil, refusal
	}
	attempt := state.attempt
	switcher := s.executors[attempt.ExecutorType].(workflowAgentSwitcher)

	// The preflight, before anything is stopped: the tool must be one Legato
	// can start, and not the one already running with nothing changed.
	if _, err := switcher.SwitchOptions(ctx, state.step, attempt, state.old, &req); err != nil {
		return nil, err
	}
	// The checkout the work is in must still be there: its loss is a retry,
	// not a switch.
	workingDir := ""
	if state.old != nil {
		workingDir = state.old.WorkingDir
	} else if execution, err := s.store.AttemptExecution(ctx, attempt.ID, attempt.AgentSessionID); err == nil {
		workingDir = execution.WorkingDir
	}
	if workingDir != "" && !checkoutThere(workingDir) {
		return nil, switchRefusal(WorkflowSwitchCheckoutGone, fmt.Sprintf("the checkout %s is gone; retry the step to start the work again", workingDir))
	}

	// The claim: the attempt is suspended to this switch, in one CAS with
	// the run. Whatever ends the attempt instead — a completion the old
	// agent squeezed in, a cancel, another switch — fails here and nothing
	// has been stopped.
	fromAgent, fromExecution, fromSession := "", "", (*int)(nil)
	if state.old != nil {
		fromAgent, fromExecution = state.old.AgentKind, state.old.ExecutionID
		fromSession = &state.old.ID
	} else if execution, err := s.store.AttemptExecution(ctx, attempt.ID, attempt.AgentSessionID); err == nil {
		fromAgent, fromExecution = execution.AgentKind, execution.ID
	}
	if !state.reentry {
		if err := s.store.SuspendWorkflowStep(ctx, runID, path, attempt.ID, WorkflowSwitchingReason(req)); err != nil {
			if errors.Is(err, store.ErrWorkflowStateConflict) {
				return nil, switchRefusal(WorkflowSwitchNotWaiting, "the step changed while the switch was starting; ask again")
			}
			return nil, err
		}
	}
	switchID, err := s.store.BeginWorkflowAgentSwitch(ctx, store.WorkflowAgentSwitch{
		RunID: runID, Path: path, AttemptID: attempt.ID,
		FromAgent: fromAgent, FromExecution: fromExecution, FromSession: fromSession,
		ToAgent: req.Tool, Model: req.Model, RequestedBy: req.RequestedBy,
	})
	if err != nil {
		return nil, err
	}

	bind := func(session store.AgentSession) error {
		// The replacement is bound to the attempt before its launch command
		// is typed: the attempt, the step and the run go back to waiting on
		// it, and the wait record follows the new session.
		if err := s.store.ResumeWorkflowStep(ctx, runID, path, attempt.ID, session); err != nil {
			return fmt.Errorf("the attempt no longer takes the replacement: %w", err)
		}
		return s.store.BindWorkflowWait(ctx, runID, path, attempt.ID, SessionPlace(session), session.ID)
	}
	newSession, err := switcher.SwitchAgent(ctx, state.step, attempt, state.old, req, bind)
	if err != nil || newSession == nil {
		// The old writer is stopped and no replacement runs: the attempt
		// goes back to suspended and recoverable, its checkout intact — even
		// when the bind had already put it back to waiting, since the launch
		// that failed unwound the session it pointed at. The operator
		// switches again (this path takes the suspended attempt up), or
		// retries the step.
		reason := fmt.Sprintf("switching its agent to %s did not finish: %s. The checkout is untouched: switch again with a tool that starts, or retry the step.", toolOf(req), switchErrText(err))
		writeErr := s.store.SetSuspendedWorkflowStepReason(ctx, runID, path, attempt.ID, reason)
		if errors.Is(writeErr, store.ErrWorkflowStateConflict) {
			writeErr = s.store.SuspendWorkflowStep(ctx, runID, path, attempt.ID, reason)
		}
		if writeErr != nil && !errors.Is(writeErr, store.ErrWorkflowStateConflict) {
			log.Printf("workflow run %s step %s: recording why the switch did not finish: %v", runID, path, writeErr)
		}
		if finishErr := s.store.FinishWorkflowAgentSwitch(ctx, switchID, store.WorkflowSwitchFailed, switchErrText(err)); finishErr != nil {
			log.Printf("workflow run %s step %s: recording the failed switch: %v", runID, path, finishErr)
		}
		s.changed(ctx, runID, path, WorkflowChangeAgentSwitched)
		return nil, &WorkflowSwitchError{
			Code:    WorkflowSwitchToolCannotStart,
			Message: fmt.Sprintf("the switch to %s did not finish, and the step is left recoverable with its checkout; ask again with a tool that starts, or retry the step", toolOf(req)),
			Err:     err,
		}
	}
	if err := s.store.FinishWorkflowAgentSwitch(ctx, switchID, store.WorkflowSwitchDone, ""); err != nil {
		log.Printf("workflow run %s step %s: recording the finished switch: %v", runID, path, err)
	}
	s.changed(ctx, runID, path, WorkflowChangeAgentSwitched)
	return s.Show(ctx, runID)
}

// switchErrText is an error's message, "" for none.
func switchErrText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// WorkflowChangeAgentSwitched is the change a finished switch publishes.
const WorkflowChangeAgentSwitched = "agent_switched"

// WorkflowSwitchingReason is why a switch suspends the attempt it acts on.
func WorkflowSwitchingReason(req SwitchAgentRequest) string {
	return "switching its agent to " + toolOf(req)
}

func toolOf(req SwitchAgentRequest) string {
	if req.Model != "" {
		return req.Tool + " (" + req.Model + ")"
	}
	return req.Tool
}

func checkoutThere(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}
