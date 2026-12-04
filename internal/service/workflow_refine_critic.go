package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/leaf/linediff"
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
	template := ""
	if state.Template != workflowengine.RefineTemplateNone {
		template = "Draft it to the template in " + refineTemplateFile + " in your working folder: its sections, in its order. The text in angle brackets says what each section holds; replace it, and leave out a section only where the template says it may be omitted. Put each fact in the one section it belongs to, and keep the overview short. "
	}
	assignment := refineMessageTag + "Draft the artifact the brief asks for.\n\n" +
		"The brief is brief.md in your working folder. Write the artifact to " + state.Artifact + ". " + template +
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
func (e *refineDraft) CheckCompletion(ctx context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any) (map[string]any, error) {
	state, err := e.r.stateOfAttempt(attempt)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(state.Artifact); err != nil || info.Size() == 0 {
		return nil, &WorkflowCompletionRefused{Reason: "the artifact is not written: write it to " + state.Artifact + " first"}
	}
	outputs["artifact"], outputs["task"] = state.Artifact, state.AuthorTask
	e.r.publishPlan(ctx, state)
	return outputs, nil
}

// Cancel stops the new author.
func (e *refineDraft) Cancel(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	state, err := e.r.stateOfAttempt(attempt)
	// codeeval-ignore lost-errors/error-to-success: an attempt with no refine state never started its author, so there is nothing to stop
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
	c, err := r.openCritique(step)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	if len(c.state.Lenses) > 1 && !c.lensOutput {
		return WorkflowExecutionResult{}, errors.New("this workflow's critique step must declare the output lens to run several lenses: copy it again from the built-in refine")
	}
	// A fresh critic every round: those before are stopped, and nothing
	// of their conversations is resumed.
	r.stopCritics(ctx, c.state)
	if err := r.keepRoundCopy(c); err != nil {
		return WorkflowExecutionResult{}, err
	}
	c.later = r.laterRound(c.state, c.number, c.name, c.artifact)
	if !c.goldfish || c.state.RepoAccess {
		if c.repoPath, c.repoNote, err = r.repository(ctx, c.state.Repo); err != nil {
			return WorkflowExecutionResult{}, err
		}
	}
	for _, lens := range c.state.Lenses {
		if err := r.writeLensFolder(c, lens); err != nil {
			return WorkflowExecutionResult{}, err
		}
	}
	if err := r.recordCritique(c); err != nil {
		return WorkflowExecutionResult{}, err
	}
	r.planRoundRead(ctx, c.state, c.number)
	first, err := r.spawnCritics(ctx, c)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	return WorkflowExecutionResult{Status: "waiting_agent", AgentSession: first, WorkingDir: r.lensFolder(c.state, step.AttemptID, c.state.Lenses[0]), TaskID: c.state.TaskID}, nil
}

// refineCritiqueRound is one critique as its step starts it.
type refineCritiqueRound struct {
	step               ResolvedWorkflowStep
	state              *refineState
	number             int
	name               string
	artifact           []byte
	goldfish           bool
	lensOutput         bool
	later              *refineLater
	repoPath, repoNote string
}

// openCritique reads a critique step's refinement, round and artifact.
func (r *RefineSteps) openCritique(step ResolvedWorkflowStep) (*refineCritiqueRound, error) {
	id, err := refineID(step)
	if err != nil {
		return nil, err
	}
	number, err := refineRoundNumber(step)
	if err != nil {
		return nil, err
	}
	state, err := r.load(id)
	if err != nil {
		return nil, err
	}
	if err := r.startsAgents(step, id); err != nil {
		return nil, err
	}
	artifact, err := os.ReadFile(state.Artifact)
	if err != nil {
		return nil, fmt.Errorf("reading the artifact: %w", err)
	}
	return &refineCritiqueRound{step: step, state: state, number: number, name: filepath.Base(state.Artifact), artifact: artifact,
		goldfish: state.Critic == workflowengine.RefineCriticGoldfish, lensOutput: step.Outputs["lens"].Type != ""}, nil
}

// keepRoundCopy keeps the artifact as this round reads it, for the next
// round's diff.
func (r *RefineSteps) keepRoundCopy(c *refineCritiqueRound) error {
	roundDir := filepath.Join(r.dir(c.state.ID), "rounds", fmt.Sprint(c.number))
	if err := os.MkdirAll(roundDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(roundDir, "artifact"+filepath.Ext(c.name)), c.artifact, 0o600)
}

// writeLensFolder makes a lens's critic its folder afresh, with what it
// may read.
func (r *RefineSteps) writeLensFolder(c *refineCritiqueRound, lens string) error {
	folder := r.lensFolder(c.state, c.step.AttemptID, lens)
	if err := os.RemoveAll(folder); err != nil {
		return err
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	files := map[string][]byte{c.name: c.artifact}
	if c.later != nil {
		files[refineChangesFile] = []byte(c.later.diff)
		files[refineEarlierFile] = []byte(c.later.earlier[lens])
	}
	if !c.goldfish {
		r.addInformedFiles(c.state, files)
	}
	for file, content := range files {
		if err := os.WriteFile(filepath.Join(folder, file), content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// addInformedFiles adds what an informed critic sees: the brief and the
// rounds before.
func (r *RefineSteps) addInformedFiles(state *refineState, files map[string][]byte) {
	if raw, err := os.ReadFile(filepath.Join(r.dir(state.ID), "brief.md")); err == nil {
		files["brief.md"] = raw
	}
	if raw, err := os.ReadFile(filepath.Join(r.dir(state.ID), "log.md")); err == nil && len(state.Rounds) > 0 {
		files["earlier-rounds.md"] = raw
	}
}

// recordCritique records the round, its critique and the artifact's SHA.
func (r *RefineSteps) recordCritique(c *refineCritiqueRound) error {
	_, err := r.update(c.state.ID, func(s *refineState) error {
		fresh := refineRound{Number: c.number, CritiqueAttempt: c.step.AttemptID, ArtifactSHA: fileSHA(filepath.Join(r.lensFolder(s, c.step.AttemptID, s.Lenses[0]), c.name))}
		if round := s.round(c.number); round != nil {
			*round = fresh
		} else {
			s.Rounds = append(s.Rounds, fresh)
		}
		return nil
	})
	return err
}

// spawnCritics starts every lens's critic, side by side, and returns the
// first lens's, the step's agent; the last to complete its part decides
// the round. A failed start stops those already started.
//
// Only the first lens's critic's execution names the attempt, since the
// store lets one execution only do so (executions.workflow_attempt_id is
// unique). The others name it in their environment alone, which is all
// completing their part needs.
func (r *RefineSteps) spawnCritics(ctx context.Context, c *refineCritiqueRound) (*store.AgentSession, error) {
	var first *store.AgentSession
	for _, lens := range c.state.Lenses {
		opts := r.criticOptions(c, lens)
		opts.Start = StartWorkflow
		if first != nil {
			opts.WorkflowAttemptID = ""
		}
		session, err := r.agents.SpawnWorkflowAgent(ctx, c.state.TaskID, criticTitle(c, lens), opts)
		if err != nil {
			r.stopCritics(ctx, c.state)
			return nil, err
		}
		if first == nil {
			first = session
		}
	}
	return first, nil
}

// criticTitle is a critic's name on the card.
func criticTitle(c *refineCritiqueRound, lens string) string {
	critic := "Critic"
	if c.goldfish {
		critic = "Goldfish"
	}
	if len(c.state.Lenses) > 1 {
		return fmt.Sprintf("%s · %s · round %d", critic, lens, c.number)
	}
	return fmt.Sprintf("%s · round %d", critic, c.number)
}

// criticOptions start a lens's critic: fresh, unattended, blind for a
// goldfish. The caller names the start kind, where the start-kind guard
// reads it.
func (r *RefineSteps) criticOptions(c *refineCritiqueRound, lens string) AgentSpawnOptions {
	state, step := c.state, c.step
	prompt := refineCriticPrompt(refineCriticBrief{
		goldfish: c.goldfish, lens: lens, name: c.name, repoNote: c.repoNote, command: r.refineCommand(),
		scope: lensScope(lens, state.Splits), round: c.number, later: c.later != nil, lensOutput: c.lensOutput,
	})
	env := workflowEnv(state.TaskID, step)
	env["LEGATO_REFINE_LENS"] = lens
	opts := AgentSpawnOptions{
		AgentKind: state.CriticAgent, Tier: state.CriticTier, WorkingDir: r.lensFolder(state, step.AttemptID, lens), Slot: state.lensSlot(lens),
		LaunchPrompt: prompt, Prompt: refineMessageTag + "Critique " + c.name + " now, as your instructions say.",
		SessionPolicy: "new", Unattended: true, Blind: c.goldfish, ExecutionKind: store.ExecutionWorkflowAgent, AttributionTaskID: state.TaskID,
		WorkflowRunID: step.RunID, WorkflowAttemptID: step.AttemptID, ExtraEnv: env,
	}
	if c.goldfish {
		opts.BlindRepository = c.repoPath
	}
	return opts
}

// The files a later round's critics get beside the artifact.
const (
	refineChangesFile = "changes.diff"
	refineEarlierFile = "earlier-findings.md"
)

// refineLater is what a critic of a later round reads besides the
// artifact: what changed since the round before, and, for each lens, that
// round's findings and how the author answered them.
type refineLater struct {
	diff    string
	earlier map[string]string
}

// laterRound is what a round after the first gives its critics, nil for
// the first round or when the round before kept no copy of the artifact.
func (r *RefineSteps) laterRound(state *refineState, number int, name string, artifact []byte) *refineLater {
	before := state.round(number - 1)
	if before == nil {
		return nil
	}
	previous, err := os.ReadFile(filepath.Join(r.dir(state.ID), "rounds", fmt.Sprint(before.Number), "artifact"+filepath.Ext(name)))
	if err != nil {
		return nil
	}
	diff := linediff.Unified(fmt.Sprintf("%s (round %d)", name, before.Number), fmt.Sprintf("%s (round %d)", name, number), string(previous), string(artifact), 3)
	if diff == "" {
		diff = "(Nothing changed since the round before.)\n"
	}
	later := &refineLater{diff: diff, earlier: map[string]string{}}
	for _, lens := range state.Lenses {
		later.earlier[lens] = earlierFindings(state, *before, lens)
	}
	return later
}

// earlierFindings is the Markdown of a round's findings of one lens that
// the next round re-checks: the blocking ones and any the author
// contested, each with how the author answered it. Ids are as the lens's
// critic wrote them.
func earlierFindings(state *refineState, round refineRound, lens string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Findings of round %d\n\nThe blocking findings of the round before, and any the author contested, with how the author answered each.\n", round.Number)
	listed := 0
	for _, finding := range round.Findings {
		if finding.Lens != "" && finding.Lens != lens {
			continue
		}
		resolution := round.resolution(finding.ID)
		if !finding.blocking() && (resolution == nil || resolution.How != refineContested) {
			continue
		}
		listed++
		fmt.Fprintf(&out, "\n- **%s** (%s) %s", lensLocalID(state, finding), finding.Severity, finding.Title)
		if finding.Detail != "" {
			fmt.Fprintf(&out, ": %s", finding.Detail)
		}
		switch {
		case resolution == nil:
			out.WriteString("\n  - The author has not answered it.")
		case resolution.How == refineContested:
			fmt.Fprintf(&out, "\n  - The author contested it. Evidence: %s", resolution.Evidence)
			if resolution.Quote != "" {
				fmt.Fprintf(&out, " (the document says: %q)", resolution.Quote)
			}
		case resolution.How == refineOutOfScope:
			fmt.Fprintf(&out, "\n  - The author says it is out of scope, in the document: %q", resolution.Quote)
		default:
			fmt.Fprintf(&out, "\n  - The author %s the document: %q", resolution.How, resolution.Quote)
		}
		out.WriteString("\n")
	}
	if listed == 0 {
		out.WriteString("\nNone.\n")
	}
	return out.String()
}

// lensLocalID is a finding's id as its lens's critic wrote it.
func lensLocalID(state *refineState, finding refineFinding) string {
	if len(state.Lenses) > 1 && finding.Lens != "" {
		return strings.TrimPrefix(finding.ID, finding.Lens+"-")
	}
	return finding.ID
}

// lensScope is the part of the document a lens judges when the template
// ends in an Implementation section: readiness that section, the others
// the part above it; "" without one.
func lensScope(lens string, splits bool) string {
	switch {
	case !splits:
		return ""
	case lens == workflowengine.RefineLensReadiness:
		return "Judge only the Implementation section: from the heading \"## Implementation\" to the end. Read the rest for context, and raise nothing about it. If the document has no such section, judge all of it."
	}
	return "Judge the part above the Implementation section (the heading \"## Implementation\", below a horizontal rule): that section is for the implementer, and another critic judges it. If the document has no such section, judge all of it."
}

// refineCriticBrief is what a critic's launch prompt is made from.
type refineCriticBrief struct {
	goldfish          bool
	lens, name        string
	repoNote, command string
	scope             string
	round             int
	later, lensOutput bool
}

// refineCriticPrompt is a critic's whole launch prompt. A goldfish is told
// nothing of the artifact's purpose or its author; from the second round
// it reads what changed and the round before's findings, and nothing else.
func refineCriticPrompt(b refineCriticBrief) string {
	var p strings.Builder
	switch {
	case b.goldfish && b.later:
		p.WriteString("You are given one document, " + b.name + ", in your working folder, with what changed in it since the last critique (" + refineChangesFile + ") and that critique's findings with how the author answered each (" + refineEarlierFile + "), and nothing else: no brief, no conversation. ")
	case b.goldfish:
		p.WriteString("You are given one document, " + b.name + ", in your working folder, and nothing else: no brief, no conversation, no earlier versions. ")
	default:
		p.WriteString("You are the critic of the document " + b.name + " in your working folder. brief.md says what it is for; earlier-rounds.md, when it is there, lists the findings of earlier rounds and how they were resolved. ")
	}
	p.WriteString(lensPrompt(b.lens, b.goldfish) + "\n")
	if b.scope != "" {
		p.WriteString("\n" + b.scope + "\n")
	}
	if b.later {
		fmt.Fprintf(&p, "\nThis is round %d, a re-check. Judge the changes in %s, and whether each blocking finding in %s is now resolved; raise one that is not again, with its id. A contested finding comes with the author's evidence: when the evidence holds, drop the finding; when it does not, raise it again and say in the detail why the evidence does not hold. A finding about unchanged text that no earlier round raised is minor, unless it shows the document is wrong.\n", b.round, refineChangesFile, refineEarlierFile)
	}
	if b.repoNote != "" {
		p.WriteString("\n" + b.repoNote + "\n")
	}
	complete := b.command + " workflow step complete"
	if b.lensOutput {
		complete += " --output lens=" + b.lens
	}
	p.WriteString(`
Label each finding blocking (the document cannot be acted on, or is wrong, until it is fixed) or minor (worth fixing, but it can be acted on as it is). Only blocking findings send the document back to its author, so do not call a matter of taste blocking.

Write your findings to ` + refineFindingsFile + ` in your working folder, as a JSON list, empty when you have none:

[{"id": "f1", "severity": "blocking", "title": "One line", "detail": "What is wrong and what would settle it", "quote": "the document's own words it is about, when there are some"}]

Each id is unique, severity is blocking or minor, and title is not empty. Do not change the document.

Then complete the step: ` + complete + `
Legato reads ` + refineFindingsFile + ` then; when it cannot, it says why, and you fix the file and complete again.`)
	return p.String()
}

// CheckCompletion reads a critic's findings, and its paraphrase for the
// comprehension lens. Each lens's critic completes its part; the last
// decides the round, with every lens's findings.
func (e *refineCritique) CheckCompletion(ctx context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any) (map[string]any, error) {
	r := e.r
	state, err := r.stateOfAttempt(attempt)
	if err != nil {
		return nil, err
	}
	lens, err := completingLens(state, outputs)
	if err != nil {
		return nil, err
	}
	findings, paraphrase, err := r.readLensWork(state, attempt.ID, lens)
	if err != nil {
		return nil, err
	}
	var decided refineRound
	var pending []string
	updated, err := r.update(state.ID, func(s *refineState) error {
		round := s.roundOf(attempt.ID)
		if round == nil {
			return fmt.Errorf("refinement %s has no round of the critique %s", s.ID, attempt.ID)
		}
		pending = round.recordLens(s, lens, findings, paraphrase)
		decided = *round
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(pending) > 0 {
		return nil, &WorkflowCompletionRefused{Accepted: true, Reason: fmt.Sprintf("your findings as the %s lens are in, and the round is decided once the %s lens's critic has completed too", lens, strings.Join(pending, ", "))}
	}
	r.keepRoundFindings(state.ID, decided)
	r.planFindings(ctx, updated, decided)
	blocking := len(decided.blocking())
	delete(outputs, "lens")
	outputs["state"], outputs["blocking"], outputs["minor"] = decided.State, blocking, len(decided.Findings)-blocking
	outputs["findings"], outputs["open"], outputs["paraphrase"] = jsonValue(decided.Findings), r.openMarkdown(updated), decided.Paraphrase
	return outputs, nil
}

// completingLens is the lens of the critic that completes: its lens
// output, or the one lens of a refinement that has one.
func completingLens(state *refineState, outputs map[string]any) (string, error) {
	lens, _ := outputs["lens"].(string)
	lens = strings.TrimSpace(lens)
	if len(state.Lenses) == 0 {
		return workflowengine.RefineLensQuestions, nil
	}
	if lens == "" && len(state.Lenses) == 1 {
		return state.Lenses[0], nil
	}
	if !slices.Contains(state.Lenses, lens) {
		return "", &WorkflowCompletionRefused{Reason: fmt.Sprintf("the output lens must be your lens, one of %s, not %q", strings.Join(state.Lenses, ", "), lens)}
	}
	return lens, nil
}

// readLensWork reads a lens's critic's findings, tagged with its lens and,
// with several lenses, their ids prefixed; and for comprehension its
// paraphrase. What does not read is refused back to the critic.
func (r *RefineSteps) readLensWork(state *refineState, attemptID, lens string) ([]refineFinding, string, error) {
	folder := r.lensFolder(state, attemptID, lens)
	raw, err := os.ReadFile(filepath.Join(folder, refineFindingsFile))
	if err != nil {
		return nil, "", &WorkflowCompletionRefused{Reason: "there is no " + refineFindingsFile + " in your working folder: write your findings there"}
	}
	findings, err := parseRefineFindings(raw)
	if err != nil {
		return nil, "", &WorkflowCompletionRefused{Reason: refineFindingsFile + ": " + err.Error()}
	}
	for i := range findings {
		findings[i].Lens = lens
		if len(state.Lenses) > 1 {
			findings[i].ID = lens + "-" + findings[i].ID
		}
	}
	if lens != workflowengine.RefineLensComprehension {
		return findings, "", nil
	}
	text, _ := os.ReadFile(filepath.Join(folder, refineParaphraseFile))
	if problem := checkParaphrase(string(text)); problem != "" {
		return nil, "", &WorkflowCompletionRefused{Reason: problem}
	}
	return findings, strings.TrimSpace(string(text)), nil
}

// recordLens records a lens's findings, and its paraphrase, in the round.
// Once every lens's are in, it merges them in lens order and decides the
// round; until then it returns the lenses still out.
func (round *refineRound) recordLens(state *refineState, lens string, findings []refineFinding, paraphrase string) []string {
	if round.LensFindings == nil {
		round.LensFindings = map[string][]refineFinding{}
	}
	round.LensFindings[lens] = findings
	if paraphrase != "" {
		round.Paraphrase = paraphrase
	}
	lenses := state.Lenses
	if len(lenses) == 0 {
		lenses = []string{lens}
	}
	var pending []string
	merged := []refineFinding{}
	for _, each := range lenses {
		got, ok := round.LensFindings[each]
		if !ok {
			pending = append(pending, each)
		}
		merged = append(merged, got...)
	}
	if len(pending) > 0 {
		return pending
	}
	round.Findings = merged
	round.State, round.Reason = decideRefineRound(state, round)
	return nil
}

// keepRoundFindings keeps a decided round's findings in its folder.
func (r *RefineSteps) keepRoundFindings(id string, round refineRound) {
	roundDir := filepath.Join(r.dir(id), "rounds", fmt.Sprint(round.Number))
	_ = os.MkdirAll(roundDir, 0o700)
	if encoded, err := json.MarshalIndent(round.Findings, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(roundDir, refineFindingsFile), encoded, 0o600)
	}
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

// Finish stops the critics once their findings are in, and removes their
// folders.
func (e *refineCritique) Finish(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	if err := e.r.agents.FinishWorkflowAgent(ctx, attempt); err != nil {
		return err
	}
	if !scratchName.MatchString(attempt.ID) {
		return nil
	}
	if state, err := e.r.stateOfAttempt(attempt); err == nil {
		e.r.stopCritics(ctx, state)
		for _, lens := range state.Lenses {
			_ = os.RemoveAll(e.r.lensFolder(state, attempt.ID, lens))
		}
	}
	_ = os.RemoveAll(e.r.scratch(attempt.ID))
	return nil
}

// Cancel stops the critics.
func (e *refineCritique) Cancel(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	if state, err := e.r.stateOfAttempt(attempt); err == nil {
		e.r.stopCritics(ctx, state)
	}
	return e.r.agents.FinishWorkflowAgent(ctx, attempt)
}
