package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// refineCommand is how an agent runs a workflow step command: Legato's own
// binary when it is known.
func (r *RefineSteps) refineCommand() string {
	if r.binaryPath == "" {
		return "legato"
	}
	return shellWorkflowCommand(r.binaryPath)
}

// workflowEnv is the environment that names an agent's step, so that its
// `legato workflow step complete` completes it.
func workflowEnv(taskID string, step ResolvedWorkflowStep) map[string]string {
	return map[string]string{"LEGATO_TASK_ID": taskID, "LEGATO_WORKFLOW_RUN_ID": step.RunID, "LEGATO_WORKFLOW_STEP_ID": step.StepID, "LEGATO_WORKFLOW_ATTEMPT_ID": step.AttemptID}
}

// repositoryNote tells an agent where the repository's cache is, which it
// reads, and readies it; "" without a repository or a cache.
func (r *RefineSteps) repository(ctx context.Context, repo string) (path, note string, err error) {
	if repo == "" || r.repos == nil {
		return "", "", nil
	}
	path, err = r.repos.Ensure(ctx, repo)
	if err != nil {
		return "", "", fmt.Errorf("readying the repository %s: %w", repo, err)
	}
	return path, fmt.Sprintf("The repository %s is at %s, a bare git repository, read-only, as GitHub has it. To read its files, clone it into /tmp first: git clone %s /tmp/repo.", repo, path, path), nil
}

// refineDraft starts a new author to draft the artifact.
type refineDraft struct{ r *RefineSteps }

func (e *refineDraft) Type() string { return refineDraftStep }

func (e *refineDraft) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	r := e.r
	id, err := refineID(step)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	state, err := r.load(id)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	if !state.NewAuthor {
		return WorkflowExecutionResult{}, errors.New("this refinement's artifact has an author: nothing to draft")
	}
	if _, err := r.agents.AgentSessionInSlot(ctx, state.AuthorTask, state.AuthorSlot); err == nil {
		return WorkflowExecutionResult{}, fmt.Errorf("task %s already has an agent in its %s slot: it must end first", state.AuthorTask, state.AuthorSlot)
	}
	_, repoNote, err := r.repository(ctx, state.Repo)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	if err := r.startsAgents(step, id); err != nil {
		return WorkflowExecutionResult{}, err
	}
	folder := filepath.Dir(state.Artifact)
	assignment := refineMessageTag + "Draft the artifact the brief asks for.\n\n" +
		"The brief is brief.md in your working folder. Write the artifact to " + state.Artifact + ". " +
		"A critic will then read it in rounds, and you will be asked to answer each of its findings by changing the artifact, so keep running after the step completes.\n" +
		joinPromptSections(repoNote) + "\n" +
		"When the artifact is written, complete the step: " + r.refineCommand() + " workflow step complete\n" +
		"If you cannot write it, fail the step with the reason: " + r.refineCommand() + " workflow step fail \"<reason>\""
	session, err := r.agents.SpawnWorkflowAgent(ctx, state.AuthorTask, "Author", AgentSpawnOptions{
		Start: StartWorkflow, AgentKind: state.AuthorAgent, Tier: state.AuthorTier, WorkingDir: folder, Slot: state.AuthorSlot,
		Assignment: assignment, SessionPolicy: "new", ExecutionKind: store.ExecutionWorkflowAgent, AttributionTaskID: state.TaskID,
		WorkflowRunID: step.RunID, WorkflowAttemptID: step.AttemptID, ExtraEnv: workflowEnv(state.AuthorTask, step),
	})
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	return WorkflowExecutionResult{Status: "waiting_agent", AgentSession: session, WorkingDir: folder, TaskID: state.AuthorTask}, nil
}

// CheckCompletion refuses a draft with no artifact written.
func (e *refineDraft) CheckCompletion(_ context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any) (map[string]any, error) {
	state, err := e.r.stateOfAttempt(attempt)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(state.Artifact); err != nil || info.Size() == 0 {
		return nil, &WorkflowCompletionRefused{Reason: "the artifact is not written: write it to " + state.Artifact + " first"}
	}
	outputs["artifact"], outputs["task"] = state.Artifact, state.AuthorTask
	return outputs, nil
}

// Cancel stops the new author.
func (e *refineDraft) Cancel(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	state, err := e.r.stateOfAttempt(attempt)
	if err != nil {
		return nil
	}
	e.r.stopSlot(ctx, state.AuthorTask, state.AuthorSlot)
	return nil
}

// stateOfAttempt is the refinement a step's attempt acts on, as its start
// recorded (markAttempt).
func (r *RefineSteps) stateOfAttempt(attempt store.WorkflowStepAttempt) (*refineState, error) {
	if !scratchName.MatchString(attempt.ID) {
		return nil, fmt.Errorf("attempt %q: not a plain name", attempt.ID)
	}
	raw, err := os.ReadFile(filepath.Join(r.dataDir, RefineFolder, "attempts", attempt.ID))
	if err != nil {
		return nil, fmt.Errorf("finding the refinement of attempt %s: %w", attempt.ID, err)
	}
	return r.load(strings.TrimSpace(string(raw)))
}

// markAttempt records which refinement an attempt acts on, for its
// completion: an attempt does not keep its inputs.
func (r *RefineSteps) markAttempt(attemptID, refineID string) error {
	return r.index("attempts", attemptID, refineID)
}

// startsAgents records, before a step starts an agent, the attempt's
// refinement and that its run may leave agents running: a run that failed
// let the run go (RunEnded), and a Retry starts agents again.
func (r *RefineSteps) startsAgents(step ResolvedWorkflowStep, refineID string) error {
	if err := r.markAttempt(step.AttemptID, refineID); err != nil {
		return err
	}
	return r.holdRun(step.RunID, refineID)
}

// index records a refinement's ID under a plain name in one of the
// refinements' indexes (attempts, runs).
func (r *RefineSteps) index(kind, name, refineID string) error {
	if !scratchName.MatchString(name) {
		return fmt.Errorf("%q: not a plain name", name)
	}
	dir := filepath.Join(r.dataDir, RefineFolder, kind)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), []byte(refineID), 0o600)
}

// refineCritique starts a fresh critic on the round's copy of the artifact.
type refineCritique struct{ r *RefineSteps }

func (e *refineCritique) Type() string { return refineCritiqueStep }

func (e *refineCritique) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	r := e.r
	id, err := refineID(step)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	number, err := refineRoundNumber(step)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	state, err := r.load(id)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	if err := r.startsAgents(step, id); err != nil {
		return WorkflowExecutionResult{}, err
	}
	artifact, err := os.ReadFile(state.Artifact)
	if err != nil {
		return WorkflowExecutionResult{}, fmt.Errorf("reading the artifact: %w", err)
	}
	// A fresh critic every round: the one before is stopped, and nothing
	// of its conversation is resumed.
	r.stopSlot(ctx, state.TaskID, state.CriticSlot)
	folder := r.scratch(step.AttemptID)
	if err := os.RemoveAll(folder); err != nil {
		return WorkflowExecutionResult{}, err
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return WorkflowExecutionResult{}, err
	}
	name := filepath.Base(state.Artifact)
	if err := os.WriteFile(filepath.Join(folder, name), artifact, 0o600); err != nil {
		return WorkflowExecutionResult{}, err
	}
	goldfish := state.Critic == workflowengine.RefineCriticGoldfish
	repoPath, repoNote := "", ""
	if !goldfish || state.RepoAccess {
		if repoPath, repoNote, err = r.repository(ctx, state.Repo); err != nil {
			return WorkflowExecutionResult{}, err
		}
	}
	if !goldfish {
		// The informed critic sees the brief and the rounds before.
		if raw, err := os.ReadFile(filepath.Join(r.dir(id), "brief.md")); err == nil {
			if err := os.WriteFile(filepath.Join(folder, "brief.md"), raw, 0o600); err != nil {
				return WorkflowExecutionResult{}, err
			}
		}
		if raw, err := os.ReadFile(filepath.Join(r.dir(id), "log.md")); err == nil && len(state.Rounds) > 0 {
			if err := os.WriteFile(filepath.Join(folder, "earlier-rounds.md"), raw, 0o600); err != nil {
				return WorkflowExecutionResult{}, err
			}
		}
	}
	if _, err := r.update(id, func(s *refineState) error {
		round := s.round(number)
		if round == nil {
			s.Rounds = append(s.Rounds, refineRound{Number: number})
			round = &s.Rounds[len(s.Rounds)-1]
		}
		*round = refineRound{Number: number, CritiqueAttempt: step.AttemptID, ArtifactSHA: fileSHA(filepath.Join(folder, name))}
		return nil
	}); err != nil {
		return WorkflowExecutionResult{}, err
	}
	prompt := refineCriticPrompt(goldfish, name, repoNote, r.refineCommand())
	opts := AgentSpawnOptions{
		Start: StartWorkflow, AgentKind: state.CriticAgent, Tier: state.CriticTier, WorkingDir: folder, Slot: state.CriticSlot,
		LaunchPrompt: prompt, Prompt: refineMessageTag + "Critique " + name + " now, as your instructions say.",
		SessionPolicy: "new", Unattended: true, Blind: goldfish, ExecutionKind: store.ExecutionWorkflowAgent, AttributionTaskID: state.TaskID,
		WorkflowRunID: step.RunID, WorkflowAttemptID: step.AttemptID, ExtraEnv: workflowEnv(state.TaskID, step),
	}
	if goldfish {
		opts.BlindRepository = repoPath
	}
	critic := "Critic"
	if goldfish {
		critic = "Goldfish"
	}
	session, err := r.agents.SpawnWorkflowAgent(ctx, state.TaskID, fmt.Sprintf("%s · round %d", critic, number), opts)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	return WorkflowExecutionResult{Status: "waiting_agent", AgentSession: session, WorkingDir: folder, TaskID: state.TaskID}, nil
}

// refineCriticPrompt is a critic's whole launch prompt. A goldfish is told
// nothing of the artifact's purpose, its author or earlier rounds.
func refineCriticPrompt(goldfish bool, name, repoNote, command string) string {
	var p strings.Builder
	if goldfish {
		p.WriteString("You are given one document, " + name + ", in your working folder, and nothing else: no brief, no conversation, no earlier versions. " +
			"Read it as the person who must act on it alone, such as an agent that must build what it describes without asking anyone. " +
			"List everything that person would have to ask: what is unclear, ambiguous, missing, contradictory or assumed but not stated.\n")
	} else {
		p.WriteString("You are the critic of the document " + name + " in your working folder. brief.md says what it is for; earlier-rounds.md, when it is there, lists the findings of earlier rounds and how they were resolved. " +
			"Judge whether the document is correct and complete against the brief and its context: what is wrong, missing or does not do what the brief asks.\n")
	}
	if repoNote != "" {
		p.WriteString("\n" + repoNote + "\n")
	}
	p.WriteString(`
Label each finding blocking (the document cannot be acted on, or is wrong, until it is fixed) or minor (worth fixing, but it can be acted on as it is). Only blocking findings send the document back to its author, so do not call a matter of taste blocking.

Write your findings to ` + refineFindingsFile + ` in your working folder, as a JSON list, empty when you have none:

[{"id": "f1", "severity": "blocking", "title": "One line", "detail": "What is wrong and what would settle it", "quote": "the document's own words it is about, when there are some"}]

Each id is unique, severity is blocking or minor, and title is not empty. Do not change the document.

Then complete the step: ` + command + ` workflow step complete
Legato reads ` + refineFindingsFile + ` then; when it cannot, it says why, and you fix the file and complete again.`)
	return p.String()
}

// CheckCompletion reads the critic's findings, and decides the round.
func (e *refineCritique) CheckCompletion(_ context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any) (map[string]any, error) {
	r := e.r
	state, err := r.stateOfAttempt(attempt)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(r.scratch(attempt.ID), refineFindingsFile))
	if err != nil {
		return nil, &WorkflowCompletionRefused{Reason: "there is no " + refineFindingsFile + " in your working folder: write your findings there"}
	}
	findings, err := parseRefineFindings(raw)
	if err != nil {
		return nil, &WorkflowCompletionRefused{Reason: refineFindingsFile + ": " + err.Error()}
	}
	var decided refineRound
	updated, err := r.update(state.ID, func(s *refineState) error {
		round := s.roundOf(attempt.ID)
		if round == nil {
			return fmt.Errorf("refinement %s has no round of the critique %s", s.ID, attempt.ID)
		}
		round.Findings = findings
		round.State, round.Reason = decideRefineRound(s, round)
		decided = *round
		return nil
	})
	if err != nil {
		return nil, err
	}
	_ = os.MkdirAll(filepath.Join(r.dir(state.ID), "rounds", fmt.Sprint(decided.Number)), 0o700)
	_ = os.WriteFile(filepath.Join(r.dir(state.ID), "rounds", fmt.Sprint(decided.Number), refineFindingsFile), raw, 0o600)
	blocking := len(decided.blocking())
	outputs["state"], outputs["blocking"], outputs["minor"] = decided.State, blocking, len(findings)-blocking
	outputs["findings"], outputs["open"] = jsonValue(findings), r.openMarkdown(updated)
	return outputs, nil
}

// decideRefineRound is a critiqued round's state: clean with no blocking
// finding; stuck when the artifact has not changed since the round before,
// whose blocking findings it should have answered; max_rounds at the last
// round; else changes, for the author.
func decideRefineRound(state *refineState, round *refineRound) (string, string) {
	if len(round.blocking()) == 0 {
		return workflowengine.RefineStateClean, ""
	}
	if before := state.round(round.Number - 1); before != nil && before.ArtifactSHA == round.ArtifactSHA && len(before.blocking()) > 0 {
		return workflowengine.RefineStateStuck, "The artifact did not change since the round before, and the critic still has blocking findings."
	}
	if round.Number >= state.MaxRounds {
		return workflowengine.RefineStateMaxRounds, fmt.Sprintf("The critic still has blocking findings after %d rounds, the most this refinement takes.", round.Number)
	}
	return workflowengine.RefineStateChanges, ""
}

// parseRefineFindings reads a critic's findings file.
func parseRefineFindings(raw []byte) ([]refineFinding, error) {
	var findings []refineFinding
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&findings); err != nil {
		return nil, fmt.Errorf("it must be a JSON list of findings (id, severity, title, detail, quote): %v", err)
	}
	seen := map[string]bool{}
	var problems []string
	for i, finding := range findings {
		finding.ID, finding.Title = strings.TrimSpace(finding.ID), strings.TrimSpace(finding.Title)
		findings[i] = finding
		switch {
		case finding.ID == "":
			problems = append(problems, fmt.Sprintf("finding %d has no id", i+1))
		case seen[finding.ID]:
			problems = append(problems, fmt.Sprintf("the id %s is used twice", finding.ID))
		}
		seen[finding.ID] = true
		if finding.Severity != "blocking" && finding.Severity != "minor" {
			problems = append(problems, fmt.Sprintf("finding %s: severity must be blocking or minor, not %q", orNumber(finding.ID, i), finding.Severity))
		}
		if finding.Title == "" {
			problems = append(problems, fmt.Sprintf("finding %s has no title", orNumber(finding.ID, i)))
		}
	}
	if len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "; "))
	}
	if findings == nil {
		findings = []refineFinding{}
	}
	return findings, nil
}

func orNumber(id string, i int) string {
	if id != "" {
		return id
	}
	return fmt.Sprint(i + 1)
}

// Finish stops the critic once its findings are in, and removes its folder.
func (e *refineCritique) Finish(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	if err := e.r.agents.FinishWorkflowAgent(ctx, attempt); err != nil {
		return err
	}
	if scratchName.MatchString(attempt.ID) {
		_ = os.RemoveAll(e.r.scratch(attempt.ID))
	}
	return nil
}

// Cancel stops the critic.
func (e *refineCritique) Cancel(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	return e.r.agents.FinishWorkflowAgent(ctx, attempt)
}
