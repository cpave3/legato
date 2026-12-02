package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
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
	var current refineRound
	state, err := r.update(id, func(s *refineState) error {
		round := s.round(number)
		if round == nil || round.State != workflowengine.RefineStateChanges {
			return fmt.Errorf("round %d of refinement %s has nothing for its author to answer", number, s.ID)
		}
		round.AnswerAttempt, round.Refusals = step.AttemptID, 0
		current = *round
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
	message := refineAnswerMessage(state, current, step, r.refineCommand())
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

// refineAnswerMessage is what the author is told: the findings, how each
// may be resolved, and how to complete the step. The rules for contesting
// and declining are adapted from the Elephant-Goldfish Model's egm-resolve
// skill (refine_prompts/NOTICE.md).
func refineAnswerMessage(state *refineState, round refineRound, step ResolvedWorkflowStep, command string) string {
	blocking := round.blocking()
	var m strings.Builder
	fmt.Fprintf(&m, "%sRound %d: a critic read %s and has %d blocking finding(s). Resolve every one in the artifact itself, or contest it. An answer only in this conversation does not count.\n\n", refineMessageTag, round.Number, state.Artifact, len(blocking))
	writeFinding := func(finding refineFinding) {
		fmt.Fprintf(&m, "- %s: %s", finding.ID, finding.Title)
		if finding.Detail != "" {
			fmt.Fprintf(&m, ". %s", finding.Detail)
		}
		if finding.Quote != "" {
			fmt.Fprintf(&m, " (about: %q)", finding.Quote)
		}
		if len(state.Lenses) > 1 && finding.Lens != "" {
			fmt.Fprintf(&m, " [%s lens]", finding.Lens)
		}
		m.WriteString("\n")
	}
	for _, finding := range blocking {
		writeFinding(finding)
	}
	if len(blocking) < len(round.Findings) {
		m.WriteString("\nMinor findings: they do not send the artifact back. Fix one when the fix is worth it, or decline it; you need not answer them.\n\n")
		for _, finding := range round.Findings {
			if !finding.blocking() {
				writeFinding(finding)
			}
		}
	}
	if state.Template != workflowengine.RefineTemplateNone && len(state.Sections) > 0 {
		fmt.Fprintf(&m, "\nThe artifact follows a template, with the sections %s. Put each change in the section it belongs to, and say each thing once: do not add a section, or a paragraph elsewhere, only to answer a finding.\n", strings.Join(state.Sections, ", "))
	}
	m.WriteString(`
Resolve each finding one way (how):
- edited: you changed the artifact to resolve it.
- out_of_scope: the artifact now says the matter is out of scope, and why.
- contested: the critic is wrong. Give evidence the critic could read and check: a file and symbol, or the artifact's own text (quote it). "This was intentional" is not evidence, and wanting to contest is not evidence the critic is wrong: if you have no checkable evidence, edit instead.
- declined: for a minor finding only, which you leave as it is.

Do not contest a comprehension gap: if a fresh reader could not follow the artifact, it is missing context, so add it. But do not add context only to satisfy a reviewer with no context: add it when a person reading the artifact needs it, and otherwise contest with the evidence.
`)
	encoded, _ := json.Marshal([]refineResolution{{Finding: blocking[0].ID, How: refineEdited, Quote: "words now in the artifact that resolve it"}, {Finding: "f9", How: refineContested, Evidence: "internal/store/rows.go: SaveRows already batches; or the artifact's own words", Quote: "optional: words in the artifact"}})
	fmt.Fprintf(&m, "\nThen complete this step with how you resolved each: quote is text now in the artifact, copied exactly (needed for edited and out_of_scope), and evidence is needed for contested. Legato checks each quote is in the artifact, and that an edited artifact changed:\n\n%s workflow step complete --run %s --step %s --attempt %s --output resolutions='%s'\n",
		command, step.RunID, step.StepID, step.AttemptID, encoded)
	return m.String()
}

// CheckCompletion refuses an answer that is not in the artifact: a
// finding with no resolution, a quote the artifact does not hold, or an
// edit that changed nothing. After refineMaxRefusals refusals the round
// goes stuck instead.
func (e *refineAnswer) CheckCompletion(ctx context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any) (map[string]any, error) {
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
	if round := updated.roundOf(attempt.ID); round.State == workflowengine.RefineStateAnswered {
		r.planAnswered(ctx, updated, *round)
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

// checkRefineAnswer is what is wrong with an answer, "" when nothing is:
// each blocking finding needs a resolution, each resolution must hold
// (checkResolution), and an edit must have changed the artifact.
func checkRefineAnswer(round *refineRound, resolutions []refineResolution, artifact, sha string) string {
	byFinding := map[string]refineResolution{}
	for _, resolution := range resolutions {
		resolution.Finding = strings.TrimSpace(resolution.Finding)
		byFinding[resolution.Finding] = resolution
	}
	text := collapseSpace(artifact)
	var problems []string
	edited := false
	for _, finding := range round.Findings {
		resolution, ok := byFinding[finding.ID]
		delete(byFinding, finding.ID)
		switch {
		case !ok && finding.blocking():
			problems = append(problems, fmt.Sprintf("%s has no resolution", finding.ID))
		case ok:
			if problem := checkResolution(finding, resolution, text); problem != "" {
				problems = append(problems, problem)
			}
			edited = edited || resolution.How == refineEdited
		}
	}
	for id := range byFinding {
		problems = append(problems, fmt.Sprintf("this round has no finding %s", id))
	}
	if edited && sha == round.ArtifactSHA {
		problems = append(problems, "the artifact has not changed since the critic read it, yet a finding is marked edited")
	}
	slices.Sort(problems)
	return strings.Join(problems, "; ")
}

// checkResolution is what is wrong with how one finding was resolved, ""
// when nothing is: edited and out_of_scope quote the artifact; contested
// gives evidence and never contests a comprehension gap; declined is for
// minor findings only. A quote given must be in the artifact (text, white
// space collapsed).
func checkResolution(finding refineFinding, resolution refineResolution, text string) string {
	quote := strings.TrimSpace(resolution.Quote)
	if problem := resolutionRule(finding, resolution, quote); problem != "" {
		return problem
	}
	if resolution.How != refineDeclined && quote != "" && !strings.Contains(text, collapseSpace(quote)) {
		return fmt.Sprintf("%s's quote is not in the artifact: answer it in the artifact itself, then quote the artifact exactly", finding.ID)
	}
	return ""
}

// resolutionRule is the rule of its kind a resolution breaks, "" when none.
func resolutionRule(finding refineFinding, resolution refineResolution, quote string) string {
	switch resolution.How {
	case refineEdited, refineOutOfScope:
		if quote == "" {
			return fmt.Sprintf("%s has no quote from the artifact", finding.ID)
		}
	case refineContested:
		if finding.Lens == workflowengine.RefineLensComprehension {
			return fmt.Sprintf("%s is a comprehension gap, which is not contested: if a fresh reader could not follow the artifact, add what it is missing", finding.ID)
		}
		if strings.TrimSpace(resolution.Evidence) == "" {
			return fmt.Sprintf("%s is contested without evidence: give evidence the critic could check, a file and symbol or the artifact's own text", finding.ID)
		}
	case refineDeclined:
		if finding.blocking() {
			return fmt.Sprintf("%s is blocking: declined is for minor findings only; edit, mark out of scope, or contest it", finding.ID)
		}
	default:
		return fmt.Sprintf("%s: how must be edited, out_of_scope, contested or declined, not %q", finding.ID, resolution.How)
	}
	return ""
}

// collapseSpace is text with each run of white space one space.
func collapseSpace(text string) string { return strings.Join(strings.Fields(text), " ") }
