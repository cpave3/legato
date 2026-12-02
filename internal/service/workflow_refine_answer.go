package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// refineAnswer sends the round's blocking findings to the author's agent
// and waits for it to answer each in the artifact.
type refineAnswer struct{ r *RefineSteps }

func (e *refineAnswer) Type() string { return refineAnswerStep }

// Cancel leaves the author: it is the task's, or the refinement's to stop.
func (e *refineAnswer) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

func (e *refineAnswer) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	r := e.r
	id, err := refineID(step)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	number, err := refineRoundNumber(step)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	if err := r.markAttempt(step.AttemptID, id); err != nil {
		return WorkflowExecutionResult{}, err
	}
	var blocking []refineFinding
	state, err := r.update(id, func(s *refineState) error {
		round := s.round(number)
		if round == nil || round.State != workflowengine.RefineStateChanges {
			return fmt.Errorf("round %d of refinement %s has nothing for its author to answer", number, s.ID)
		}
		round.AnswerAttempt, round.Refusals = step.AttemptID, 0
		blocking = round.blocking()
		return nil
	})
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	// The author is messaged where it runs, else brought back from its
	// saved conversation. One that cannot be reached leaves the round
	// stuck, for the operator, rather than failing the run.
	session, err := r.agents.AgentSessionInSlot(ctx, state.AuthorTask, state.AuthorSlot)
	if err != nil {
		if session, err = r.agents.ResumeAgentInSlot(ctx, state.AuthorTask, state.AuthorSlot); err != nil {
			return r.stuck(id, number, fmt.Sprintf("The author, the agent in task %s's %s slot, could not be reached: %v", state.AuthorTask, state.AuthorSlot, err))
		}
	}
	message := refineAnswerMessage(state, number, blocking, step, r.refineCommand())
	if err := r.agents.PromptAgent(ctx, AgentSlotKey(state.AuthorTask, state.AuthorSlot), message); err != nil {
		return r.stuck(id, number, fmt.Sprintf("The author, the agent in task %s's %s slot, could not be messaged: %v", state.AuthorTask, state.AuthorSlot, err))
	}
	return WorkflowExecutionResult{Status: "waiting_agent", AgentSession: session, TaskID: state.AuthorTask}, nil
}

// stuck ends an answer the author never got, with why.
func (r *RefineSteps) stuck(id string, number int, reason string) (WorkflowExecutionResult, error) {
	state, err := r.update(id, func(s *refineState) error {
		if round := s.round(number); round != nil {
			round.State, round.Reason = workflowengine.RefineStateStuck, reason
		}
		return nil
	})
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{"state": workflowengine.RefineStateStuck, "resolutions": []any{}, "open": r.openMarkdown(state)}}, nil
}

// refineAnswerMessage is what the author is told: the findings, that each
// is answered in the artifact, and how to complete the step.
func refineAnswerMessage(state *refineState, number int, blocking []refineFinding, step ResolvedWorkflowStep, command string) string {
	var m strings.Builder
	fmt.Fprintf(&m, "%sRound %d: a critic read %s and has %d blocking finding(s). Answer every one in the artifact itself, by editing it, or by stating in it that the matter is out of scope and why. An answer only in this conversation does not count.\n\n", refineMessageTag, number, state.Artifact, len(blocking))
	for _, finding := range blocking {
		fmt.Fprintf(&m, "- %s: %s", finding.ID, finding.Title)
		if finding.Detail != "" {
			fmt.Fprintf(&m, ". %s", finding.Detail)
		}
		if finding.Quote != "" {
			fmt.Fprintf(&m, " (about: %q)", finding.Quote)
		}
		m.WriteString("\n")
	}
	encoded, _ := json.Marshal([]refineResolution{{Finding: blocking[0].ID, How: "edited", Quote: "words now in the artifact that resolve it"}})
	fmt.Fprintf(&m, "\nThen complete this step with how you resolved each: how is edited or out_of_scope, and quote is text now in the artifact that shows it, copied exactly. Legato checks each quote is in the artifact, and that an edited artifact changed:\n\n%s workflow step complete --run %s --step %s --attempt %s --output resolutions='%s'\n",
		command, step.RunID, step.StepID, step.AttemptID, encoded)
	return m.String()
}

// CheckCompletion refuses an answer that is not in the artifact: a
// finding with no resolution, a quote the artifact does not hold, or an
// edit that changed nothing. After refineMaxRefusals refusals the round
// goes stuck instead.
func (e *refineAnswer) CheckCompletion(_ context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any) (map[string]any, error) {
	r := e.r
	state, err := r.stateOfAttempt(attempt)
	if err != nil {
		return nil, err
	}
	resolutions, problem := readRefineResolutions(outputs["resolutions"])
	artifact, readErr := os.ReadFile(state.Artifact)
	if readErr != nil {
		return nil, fmt.Errorf("reading the artifact: %w", readErr)
	}
	var refused error
	_, err = r.update(state.ID, func(s *refineState) error {
		round := s.roundOf(attempt.ID)
		if round == nil {
			return fmt.Errorf("refinement %s has no round of the answer %s", s.ID, attempt.ID)
		}
		if problem == "" {
			problem = checkRefineAnswer(round, resolutions, string(artifact), fileSHA(state.Artifact))
		}
		if problem == "" {
			round.State, round.Resolutions = workflowengine.RefineStateAnswered, resolutions
			return nil
		}
		round.Refusals++
		if round.Refusals > refineMaxRefusals {
			round.State = workflowengine.RefineStateStuck
			round.Reason = "The author kept answering outside the artifact: " + problem
			return nil
		}
		refused = &WorkflowCompletionRefused{Reason: problem}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return nil, refused
	}
	updated, err := r.load(state.ID)
	if err != nil {
		return nil, err
	}
	outputs["state"], outputs["open"] = updated.roundOf(attempt.ID).State, r.openMarkdown(updated)
	return outputs, nil
}

// readRefineResolutions reads the resolutions output.
func readRefineResolutions(value any) ([]refineResolution, string) {
	raw, err := json.Marshal(value)
	if err != nil || value == nil {
		return nil, "resolutions must be a JSON list: [{\"finding\": \"f1\", \"how\": \"edited\", \"quote\": \"…\"}]"
	}
	var resolutions []refineResolution
	if err := json.Unmarshal(raw, &resolutions); err != nil {
		return nil, "resolutions must be a JSON list of {finding, how, quote}"
	}
	return resolutions, ""
}

// checkRefineAnswer is what is wrong with an answer, "" when nothing is.
func checkRefineAnswer(round *refineRound, resolutions []refineResolution, artifact, sha string) string {
	byFinding := map[string]refineResolution{}
	for _, resolution := range resolutions {
		byFinding[strings.TrimSpace(resolution.Finding)] = resolution
	}
	text := collapseSpace(artifact)
	var problems []string
	edited := false
	for _, finding := range round.blocking() {
		resolution, ok := byFinding[finding.ID]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s has no resolution", finding.ID))
		case resolution.How != "edited" && resolution.How != "out_of_scope":
			problems = append(problems, fmt.Sprintf("%s: how must be edited or out_of_scope, not %q", finding.ID, resolution.How))
		case strings.TrimSpace(resolution.Quote) == "":
			problems = append(problems, fmt.Sprintf("%s has no quote from the artifact", finding.ID))
		case !strings.Contains(text, collapseSpace(resolution.Quote)):
			problems = append(problems, fmt.Sprintf("%s's quote is not in the artifact: answer it in the artifact itself, then quote the artifact exactly", finding.ID))
		}
		if ok && resolution.How == "edited" {
			edited = true
		}
	}
	if edited && sha == round.ArtifactSHA {
		problems = append(problems, "the artifact has not changed since the critic read it, yet a finding is marked edited")
	}
	return strings.Join(problems, "; ")
}

// collapseSpace is text with each run of white space one space.
func collapseSpace(text string) string { return strings.Join(strings.Fields(text), " ") }
