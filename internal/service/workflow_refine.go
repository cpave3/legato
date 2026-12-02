package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The refine steps (LEG-762) refine an artifact, such as a spec, in rounds
// with a critic until it raises no blocking finding. The built-in refine
// workflow strings them together (workflowengine.BuiltInRefine):
//
//   - refine.open checks the inputs and opens the refinement: its state and
//     log live in <data_dir>/refine/<id>, which no sandbox sees;
//   - refine.draft, with author new, starts an agent in the card's author
//     slot to draft the artifact from the brief, in a folder of its own;
//   - refine.critique stops the critic slot's agent and starts a fresh one,
//     never resumed, on a copy of the artifact in its attempt's folder. A
//     goldfish is a blind session (AgentSpawnOptions.Blind): it sees that
//     copy and nothing else. It writes findings.json, which the step checks
//     when the critic completes (WorkflowCompletionChecker);
//   - refine.answer sends the round's blocking findings to the author's
//     agent (resumed when it is not running) and checks that each is
//     answered in the artifact itself, not in a reply;
//   - refine.close stops the critic, and a new author unless kept, and gives
//     the outcome and the log.

// RefineFolder is the folder of every refinement's state, in Legato's data
// folder.
const RefineFolder = "refine"

// The refine step types, as the catalog names them (workflowengine's
// Refine*StepType).
const (
	refineOpenStep     = "refine.open"
	refineDraftStep    = "refine.draft"
	refineCritiqueStep = "refine.critique"
	refineAnswerStep   = "refine.answer"
	refineCloseStep    = "refine.close"
)

// refineMessageTag opens every message Legato sends the author.
const refineMessageTag = "[legato refine] "

// refineFindingsFile is where a critic writes its findings, in its folder.
const refineFindingsFile = "findings.json"

// refineMaxRefusals is how many answers outside the artifact are refused
// back to the author before the round goes stuck.
const refineMaxRefusals = 2

// refineAgents is what the refine steps need of Legato's agents.
type refineAgents interface {
	SpawnWorkflowAgent(ctx context.Context, taskID, name string, opts AgentSpawnOptions) (*store.AgentSession, error)
	AgentSessionInSlot(ctx context.Context, taskID, slot string) (*store.AgentSession, error)
	KillAgent(ctx context.Context, agentID string) error
	PromptAgent(ctx context.Context, agentID, prompt string) error
	FinishWorkflowAgent(ctx context.Context, attempt store.WorkflowStepAttempt) error
	// ResumeAgentInSlot brings back the agent of a slot from its saved
	// conversation; one running already is returned as it is.
	ResumeAgentInSlot(ctx context.Context, taskID, slot string) (*store.AgentSession, error)
}

// RefineSteps are the refine step types' executors, which share the
// refinements' folder.
type RefineSteps struct {
	agents     refineAgents
	dataDir    string
	binaryPath string
	repos      RepoCache
	mu         sync.Mutex
	// plans, when set, is where refinements publish their artifacts
	// (workflow_refine_plan.go).
	plans refinePlans
}

// NewRefineSteps makes the refine steps. dataDir is Legato's data folder;
// repos, which may be nil, readies a repository's cache for a critic or a
// new author to read.
func NewRefineSteps(agents refineAgents, dataDir, binaryPath string, repos RepoCache) *RefineSteps {
	return &RefineSteps{agents: agents, dataDir: dataDir, binaryPath: binaryPath, repos: repos}
}

// Executors are the refine step types' executors.
func (r *RefineSteps) Executors() []WorkflowExecutor {
	return []WorkflowExecutor{&refineOpen{r}, &refineDraft{r}, &refineCritique{r}, &refineAnswer{r}, &refineClose{r}}
}

// refineState is a refinement, kept as state.json in its folder.
type refineState struct {
	ID          string `json:"id"`
	RunID       string `json:"run_id"`
	TaskID      string `json:"task_id"`
	Artifact    string `json:"artifact"`
	Brief       bool   `json:"brief"`
	Critic      string `json:"critic"`
	CriticSlot  string `json:"critic_slot"`
	CriticAgent string `json:"critic_agent,omitempty"`
	CriticTier  string `json:"critic_tier,omitempty"`
	AuthorTask  string `json:"author_task"`
	AuthorSlot  string `json:"author_slot"`
	NewAuthor   bool   `json:"new_author"`
	AuthorAgent string `json:"author_agent,omitempty"`
	AuthorTier  string `json:"author_tier,omitempty"`
	Repo        string `json:"repo,omitempty"`
	RepoAccess  bool   `json:"repo_access"`
	MaxRounds   int    `json:"max_rounds"`
	KeepAuthor  bool   `json:"keep_author"`
	// Template is the template input (egm, none or a file's path); its
	// text is template.md in the refinement's folder. Sections are its
	// section headings, and Splits whether it ends in an Implementation
	// section, which only the readiness lens judges.
	Template string   `json:"template,omitempty"`
	Sections []string `json:"sections,omitempty"`
	Splits   bool     `json:"splits,omitempty"`
	// Lenses are the critics of each round, each in a slot of its own.
	Lenses []string      `json:"lenses,omitempty"`
	Rounds []refineRound `json:"rounds"`

	templateText string
}

// refineRound is one critique and, with blocking findings, its answer.
type refineRound struct {
	Number          int                `json:"number"`
	CritiqueAttempt string             `json:"critique_attempt"`
	ArtifactSHA     string             `json:"artifact_sha"`
	Findings        []refineFinding    `json:"findings,omitempty"`
	State           string             `json:"state,omitempty"`
	Reason          string             `json:"reason,omitempty"`
	AnswerAttempt   string             `json:"answer_attempt,omitempty"`
	Refusals        int                `json:"refusals,omitempty"`
	Resolutions     []refineResolution `json:"resolutions,omitempty"`
	// LensFindings are the findings of each lens whose critic has
	// completed its part; once every lens has, they are the round's
	// Findings.
	LensFindings map[string][]refineFinding `json:"lens_findings,omitempty"`
	// Paraphrase is the comprehension lens's.
	Paraphrase string `json:"paraphrase,omitempty"`
}

// refineFinding is one of a critic's findings.
type refineFinding struct {
	ID string `json:"id"`
	// Lens is the lens of the critic that raised it; with several lenses
	// its ID starts with the lens.
	Lens     string `json:"lens,omitempty"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
	Quote    string `json:"quote,omitempty"`
}

// refineResolution is how the author resolved a finding: an edit, a
// statement in the artifact that it is out of scope, a contest (the critic
// is wrong, and evidence it could check says so), or, for a minor finding,
// declined. quote is text now in the artifact.
type refineResolution struct {
	Finding  string `json:"finding"`
	How      string `json:"how"`
	Quote    string `json:"quote,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

// The ways the author resolves a finding.
const (
	refineEdited     = "edited"
	refineOutOfScope = "out_of_scope"
	refineContested  = "contested"
	refineDeclined   = "declined"
)

// resolution is how the round's author resolved a finding, nil when it did
// not say.
func (r refineRound) resolution(findingID string) *refineResolution {
	for i := range r.Resolutions {
		if r.Resolutions[i].Finding == findingID {
			return &r.Resolutions[i]
		}
	}
	return nil
}

// paraphrase is the newest round's paraphrase, "" when no round has one.
func (s *refineState) paraphrase() string {
	for i := len(s.Rounds) - 1; i >= 0; i-- {
		if s.Rounds[i].Paraphrase != "" {
			return s.Rounds[i].Paraphrase
		}
	}
	return ""
}

func (f refineFinding) blocking() bool { return f.Severity == "blocking" }

func (r refineRound) blocking() []refineFinding {
	var out []refineFinding
	for _, finding := range r.Findings {
		if finding.blocking() {
			out = append(out, finding)
		}
	}
	return out
}

// dir is a refinement's folder.
func (r *RefineSteps) dir(id string) string { return filepath.Join(r.dataDir, RefineFolder, id) }

// scratch is a workflow scratch folder: what a sandbox admits as an
// agent's working directory in the data folder.
func (r *RefineSteps) scratch(name string) string {
	return filepath.Join(r.dataDir, WorkflowScratchFolder, name)
}

// authorFolder is where a new author drafts.
func (r *RefineSteps) authorFolder(id string) string { return r.scratch(id + "-author") }

func (r *RefineSteps) load(id string) (*refineState, error) {
	if !scratchName.MatchString(id) {
		return nil, fmt.Errorf("refinement %q: not a refinement's ID", id)
	}
	raw, err := os.ReadFile(filepath.Join(r.dir(id), "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("refinement %s: no such refinement", id)
	}
	if err != nil {
		return nil, err
	}
	var state refineState
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("refinement %s: %w", id, err)
	}
	return &state, nil
}

// lockRefinement takes a refinement's lock, which every process that
// changes it takes: an exclusive flock on its folder's state.lock.
func (r *RefineSteps) lockRefinement(id string) (func(), error) {
	if !scratchName.MatchString(id) {
		return nil, fmt.Errorf("refinement %q: not a refinement's ID", id)
	}
	lock, err := os.OpenFile(filepath.Join(r.dir(id), "state.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("refinement %s: %w", id, err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		lock.Close()
		return nil, fmt.Errorf("refinement %s: locking it: %w", id, err)
	}
	return func() {
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
	}, nil
}

func (r *RefineSteps) save(state *refineState) error {
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	dir := r.dir(state.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "state.json.tmp")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, "state.json")); err != nil {
		return err
	}
	return r.writeLog(state)
}

// update loads a refinement, changes it and saves it, one change at a time.
// The lens critics of a round complete each in a process of its own (the
// CLI in its pane), so the change is held under a lock on a file in the
// refinement's folder as well as the mutex.
func (r *RefineSteps) update(id string, change func(*refineState) error) (*refineState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	unlock, err := r.lockRefinement(id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	state, err := r.load(id)
	if err != nil {
		return nil, err
	}
	if err := change(state); err != nil {
		return state, err
	}
	return state, r.save(state)
}

// refineID is a step's refine input.
func refineID(step ResolvedWorkflowStep) (string, error) {
	id, err := workflowString(step.With, "refine", true)
	return strings.TrimSpace(id), err
}

// refineRoundNumber is a step's round input (loop.index, from 0) as the
// round's number, from 1.
func refineRoundNumber(step ResolvedWorkflowStep) (int, error) {
	index, ok := wholeNumber(step.With["round"])
	if !ok {
		return 0, fmt.Errorf("with round must be the loop's index")
	}
	return index + 1, nil
}

// round is the refinement's round of that number, nil when it has none.
func (s *refineState) round(number int) *refineRound {
	return s.roundWhere(func(r refineRound) bool { return r.Number == number })
}

// roundOf is the round an attempt of the critique or the answer is in.
func (s *refineState) roundOf(attemptID string) *refineRound {
	return s.roundWhere(func(r refineRound) bool { return r.CritiqueAttempt == attemptID || r.AnswerAttempt == attemptID })
}

// roundWhere is the first round that matches, nil when none does.
func (s *refineState) roundWhere(match func(refineRound) bool) *refineRound {
	if i := slices.IndexFunc(s.Rounds, match); i >= 0 {
		return &s.Rounds[i]
	}
	return nil
}

// last is the refinement's newest round, nil before the first critique.
func (s *refineState) last() *refineRound {
	if len(s.Rounds) == 0 {
		return nil
	}
	return &s.Rounds[len(s.Rounds)-1]
}

// open are the blocking findings of the newest round that no answer took.
func (s *refineState) open() []refineFinding {
	last := s.last()
	if last == nil || last.State == workflowengine.RefineStateAnswered || last.State == workflowengine.RefineStateClean {
		return nil
	}
	return last.blocking()
}

// fileSHA is the SHA-256 of a file's content, "" when it cannot be read.
func fileSHA(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// refineOpen opens a refinement.
type refineOpen struct{ r *RefineSteps }

func (e *refineOpen) Type() string                                            { return refineOpenStep }
func (e *refineOpen) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

func (e *refineOpen) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	r := e.r
	if r.dataDir == "" {
		return WorkflowExecutionResult{}, errors.New("refine needs Legato's data folder, which this Legato was not given")
	}
	state, brief, err := refineStateOf(step)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	if !scratchName.MatchString(step.AttemptID) {
		return WorkflowExecutionResult{}, fmt.Errorf("refinement for attempt %q: not a plain name", step.AttemptID)
	}
	state.ID, state.RunID = step.AttemptID, step.RunID
	if err := os.MkdirAll(r.dir(state.ID), 0o700); err != nil {
		return WorkflowExecutionResult{}, err
	}
	if state.templateText != "" {
		if err := os.WriteFile(filepath.Join(r.dir(state.ID), refineTemplateFile), []byte(state.templateText), 0o600); err != nil {
			return WorkflowExecutionResult{}, err
		}
	}
	if brief != "" {
		state.Brief = true
		if err := os.WriteFile(filepath.Join(r.dir(state.ID), "brief.md"), []byte(brief), 0o600); err != nil {
			return WorkflowExecutionResult{}, err
		}
	}
	if state.NewAuthor {
		folder := r.authorFolder(state.ID)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			return WorkflowExecutionResult{}, err
		}
		if err := os.WriteFile(filepath.Join(folder, "brief.md"), []byte(brief), 0o600); err != nil {
			return WorkflowExecutionResult{}, err
		}
		if state.templateText != "" {
			if err := os.WriteFile(filepath.Join(folder, refineTemplateFile), []byte(state.templateText), 0o600); err != nil {
				return WorkflowExecutionResult{}, err
			}
		}
		state.Artifact = filepath.Join(folder, "artifact.md")
	} else if info, err := os.Stat(state.Artifact); err != nil || info.IsDir() {
		return WorkflowExecutionResult{}, fmt.Errorf("with artifact: %s is not a file Legato can read", state.Artifact)
	}
	if err := r.save(state); err != nil {
		return WorkflowExecutionResult{}, err
	}
	if err := r.holdRun(state.RunID, state.ID); err != nil {
		return WorkflowExecutionResult{}, err
	}
	planID := r.openPlan(ctx, state, step)
	return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{
		"refine_id": state.ID, "new_author": state.NewAuthor, "artifact": state.Artifact, "open_path": filepath.Join(r.dir(state.ID), "open.md"),
		"plan_id": planID,
	}}, nil
}

// refineStateOf reads and checks a refine.open step's inputs, and the brief
// they give.
func refineStateOf(step ResolvedWorkflowStep) (*refineState, string, error) {
	task, err := interviewTaskID(step.With["task"])
	if err != nil || strings.TrimSpace(task) == "" {
		return nil, "", errors.New("with task must be the card the critic works on")
	}
	text := func(name string) string {
		value, _ := workflowString(step.With, name, false)
		return strings.TrimSpace(value)
	}
	flag := func(name string) bool {
		value, _ := step.With[name].(bool)
		return value
	}
	state := &refineState{TaskID: strings.TrimSpace(task), Artifact: text("artifact"), Critic: text("critic"), CriticSlot: text("critic_slot"),
		CriticAgent: text("critic_agent"), CriticTier: text("critic_tier"), AuthorAgent: text("author_agent"), AuthorTier: text("author_tier"),
		Repo: text("repo"), RepoAccess: flag("repo_access"), KeepAuthor: flag("keep_author"), AuthorSlot: text("author_slot")}
	if state.Lenses, err = refineLenses(step.With["lenses"]); err != nil {
		return nil, "", err
	}
	if err := state.settleCritic(); err != nil {
		return nil, "", err
	}
	if err := state.settleTemplate(text("template")); err != nil {
		return nil, "", err
	}
	if err := state.settleAuthor(text("author")); err != nil {
		return nil, "", err
	}
	if state.MaxRounds, err = refineMaxRounds(step.With["max_rounds"]); err != nil {
		return nil, "", err
	}
	if state.RepoAccess && state.Repo == "" {
		return nil, "", errors.New("with repo_access needs repo: the repository the goldfish may read")
	}
	brief, err := refineBrief(text("brief"))
	if err != nil {
		return nil, "", err
	}
	if brief == "" && (state.NewAuthor || state.Critic == workflowengine.RefineCriticInformed) {
		return nil, "", errors.New("with brief is required: a new author drafts from it, and an informed critic judges against it")
	}
	return state, brief, nil
}

// settleTemplate reads the template input: egm when not given.
func (s *refineState) settleTemplate(template string) error {
	s.Template = template
	if s.Template == "" {
		s.Template = workflowengine.RefineTemplateEGM
	}
	text, err := refineTemplate(s.Template)
	if err != nil {
		return err
	}
	s.templateText, s.Sections, s.Splits = text, templateSections(text), templateSplits(text)
	return nil
}

// settleCritic checks the critic's mode and slot, a slot named for the mode
// when none is given.
func (s *refineState) settleCritic() error {
	slots := map[string]string{workflowengine.RefineCriticGoldfish: "goldfish", workflowengine.RefineCriticInformed: "critic"}
	if s.Critic == "" {
		s.Critic = workflowengine.RefineCriticGoldfish
	}
	if slots[s.Critic] == "" {
		return fmt.Errorf("with critic must be goldfish or informed, not %q", s.Critic)
	}
	if s.CriticSlot == "" {
		s.CriticSlot = slots[s.Critic]
	}
	for _, slot := range s.criticSlots() {
		if err := refineSlotAllowed(slot); err != nil {
			return fmt.Errorf("with critic_slot: %w", err)
		}
	}
	return nil
}

// settleAuthor checks the author: new, in the card's author slot with no
// artifact yet; or a task whose agent wrote the artifact at an absolute
// path. It never shares the critic's slot.
func (s *refineState) settleAuthor(author string) error {
	switch {
	case author == "":
		return errors.New("with author must be new, or the task whose agent wrote the artifact")
	case author == workflowengine.RefineAuthorNew && s.Artifact != "":
		return errors.New("with author new takes no artifact: the new author writes artifact.md")
	case author == workflowengine.RefineAuthorNew:
		s.NewAuthor, s.AuthorTask, s.AuthorSlot = true, s.TaskID, "author"
	case s.Artifact == "":
		return errors.New("with artifact is required: the path of the artifact its author edits")
	case !filepath.IsAbs(s.Artifact):
		return fmt.Errorf("with artifact must be an absolute path, not %q", s.Artifact)
	default:
		s.AuthorTask = author
	}
	if s.AuthorSlot == "" {
		s.AuthorSlot = store.SlotMain
	}
	if IsNamedSlot(s.AuthorSlot) {
		if err := ValidateAgentSlot(s.AuthorSlot); err != nil {
			return fmt.Errorf("with author_slot: %w", err)
		}
	}
	if s.AuthorTask == s.TaskID && slices.Contains(s.criticSlots(), s.AuthorSlot) {
		return fmt.Errorf("the critic and the author cannot share the slot %s", s.AuthorSlot)
	}
	return nil
}

// refineMaxRounds is the max_rounds input: 3 when not given or 0, else 1
// to MaxRefineRounds.
func refineMaxRounds(value any) (int, error) {
	rounds, _ := wholeNumber(value)
	if rounds == 0 {
		return 3, nil
	}
	if rounds < 1 || rounds > workflowengine.MaxRefineRounds {
		return 0, fmt.Errorf("with max_rounds must be 1 to %d", workflowengine.MaxRefineRounds)
	}
	return rounds, nil
}

// wholeNumber is a resolved input that is a number, as an int.
func wholeNumber(value any) (int, bool) {
	switch n := value.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	}
	return 0, false
}

// refineSlotAllowed says whether a critic may run in a card's slot: a named
// slot that is not the review loop's.
func refineSlotAllowed(slot string) error {
	if !IsNamedSlot(slot) {
		return errors.New("the critic runs in a named slot, never the card's own")
	}
	if err := ValidateAgentSlot(slot); err != nil {
		return err
	}
	if slot == SlotReviewer || slot == SlotBriefer || slot == "author" {
		return fmt.Errorf("the slot %s is taken", slot)
	}
	return nil
}

// refineBrief is a brief given as text, or as the path of a file.
func refineBrief(brief string) (string, error) {
	if brief == "" || strings.ContainsAny(brief, "\n") || !filepath.IsAbs(brief) {
		return brief, nil
	}
	raw, err := os.ReadFile(brief)
	if err != nil {
		return "", fmt.Errorf("with brief: reading %s: %w", brief, err)
	}
	return string(raw), nil
}

// refineClose ends a refinement.
type refineClose struct{ r *RefineSteps }

func (e *refineClose) Type() string                                            { return refineCloseStep }
func (e *refineClose) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

func (e *refineClose) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	r := e.r
	id, err := refineID(step)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	state, err := r.load(id)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	r.stopCritics(ctx, state)
	if state.NewAuthor && !state.KeepAuthor {
		r.stopSlot(ctx, state.AuthorTask, state.AuthorSlot)
	}
	outcome := workflowengine.RefineStateStuck
	if last := state.last(); last != nil {
		switch last.State {
		case workflowengine.RefineStateClean, workflowengine.RefineStateMaxRounds:
			outcome = last.State
		}
	}
	// A copy of the artifact as it ended, beside the log: a new author's
	// folder is a scratch folder, which goes after a week.
	if raw, err := os.ReadFile(state.Artifact); err == nil {
		_ = os.WriteFile(filepath.Join(r.dir(id), "final"+filepath.Ext(state.Artifact)), raw, 0o600)
	}
	if err := r.writeLog(state); err != nil {
		return WorkflowExecutionResult{}, err
	}
	open := state.open()
	if open == nil {
		open = []refineFinding{}
	}
	return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{
		"outcome": outcome, "rounds": len(state.Rounds), "artifact": state.Artifact,
		"findings": refineFindingsLog(state), "open_findings": jsonValue(open), "log_path": filepath.Join(r.dir(id), "log.md"),
		"paraphrase": state.paraphrase(),
	}}, nil
}

// stopCritics stops every lens's critic.
func (r *RefineSteps) stopCritics(ctx context.Context, state *refineState) {
	for _, slot := range state.criticSlots() {
		r.stopSlot(ctx, state.TaskID, slot)
	}
}

// stopSlot stops the agent of a slot, when one runs there.
func (r *RefineSteps) stopSlot(ctx context.Context, taskID, slot string) {
	if _, err := r.agents.AgentSessionInSlot(ctx, taskID, slot); err != nil {
		return
	}
	if err := r.agents.KillAgent(ctx, AgentSlotKey(taskID, slot)); err != nil {
		// The next start in the slot fails on it, and says so.
		log.Printf("refine: stopping the agent in %s's %s slot: %v", taskID, slot, err)
	}
}

// jsonValue is a value as a JSON output holds it: maps and lists.
func jsonValue(value any) any {
	raw, _ := json.Marshal(value)
	var out any
	_ = json.Unmarshal(raw, &out)
	return out
}

// refineLogEntry is a finding with its round and how it was resolved.
type refineLogEntry struct {
	Round int `json:"round"`
	refineFinding
	Resolution *refineResolution `json:"resolution,omitempty"`
}

// refineFindingsLog is every finding of every round with how it was
// resolved, as a JSON output holds it.
func refineFindingsLog(state *refineState) any {
	entries := []refineLogEntry{}
	for _, round := range state.Rounds {
		for _, finding := range round.Findings {
			entry := refineLogEntry{Round: round.Number, refineFinding: finding, Resolution: round.resolution(finding.ID)}
			entries = append(entries, entry)
		}
	}
	return jsonValue(entries)
}

// writeLog writes the refinement's Markdown log, and the open findings a
// gate shows.
func (r *RefineSteps) writeLog(state *refineState) error {
	var log strings.Builder
	fmt.Fprintf(&log, "# Refining %s\n\nCritic: %s, lenses %s. Template: %s. Most rounds: %d.\n", filepath.Base(state.Artifact), state.Critic, strings.Join(state.Lenses, ", "), orNone(state.Template), state.MaxRounds)
	for _, round := range state.Rounds {
		writeRoundLog(&log, round)
	}
	dir := r.dir(state.ID)
	if err := os.WriteFile(filepath.Join(dir, "log.md"), []byte(log.String()), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "open.md"), []byte(r.openMarkdown(state)), 0o600)
}

// writeRoundLog writes one round of the log: its state, paraphrase, and
// each finding with how it was resolved.
func writeRoundLog(log *strings.Builder, round refineRound) {
	fmt.Fprintf(log, "\n## Round %d: %s\n", round.Number, orDash(round.State))
	if round.Reason != "" {
		fmt.Fprintf(log, "\n%s\n", round.Reason)
	}
	if round.Paraphrase != "" {
		fmt.Fprintf(log, "\n### The critic's paraphrase\n\n%s\n", demoteHeadings(round.Paraphrase))
	}
	if len(round.Findings) == 0 && round.State != "" {
		log.WriteString("\nNo findings.\n")
	}
	for _, finding := range round.Findings {
		fmt.Fprintf(log, "\n- **%s** (%s) %s", finding.ID, finding.Severity, finding.Title)
		if finding.Detail != "" {
			fmt.Fprintf(log, ": %s", finding.Detail)
		}
		if resolution := round.resolution(finding.ID); resolution != nil {
			fmt.Fprintf(log, "\n  - %s", resolution.describe())
		}
		log.WriteString("\n")
	}
}

// openMarkdown is what the operator reads of a refinement that ended with
// blocking findings open: why, and the findings; "" when it ended clean
// or is still under way.
func (r *RefineSteps) openMarkdown(state *refineState) string {
	last := state.last()
	if last == nil || (last.State != workflowengine.RefineStateMaxRounds && last.State != workflowengine.RefineStateStuck) {
		return ""
	}
	var open strings.Builder
	open.WriteString("The critic still has blocking findings of " + state.Artifact + ".\n")
	if last.Reason != "" {
		fmt.Fprintf(&open, "\n%s\n", last.Reason)
	}
	for _, finding := range state.open() {
		fmt.Fprintf(&open, "\n- **%s** %s", finding.ID, finding.Title)
		if finding.Detail != "" {
			fmt.Fprintf(&open, ": %s", finding.Detail)
		}
		open.WriteString("\n")
	}
	if contested := state.contested(); len(contested) > 0 {
		open.WriteString("\n### Contested by the author\n")
		for _, entry := range contested {
			fmt.Fprintf(&open, "\n- **%s** (round %d) %s. Evidence: %s\n", entry.ID, entry.Round, entry.Title, entry.Resolution.Evidence)
		}
	}
	if paraphrase := state.paraphrase(); paraphrase != "" {
		fmt.Fprintf(&open, "\n### The critic's paraphrase\n\n%s\n", demoteHeadings(paraphrase))
	}
	open.WriteString(r.planLine(state))
	fmt.Fprintf(&open, "\nAccept the artifact as it stands, or Stop the run. The whole log: %s\n", filepath.Join(r.dir(state.ID), "log.md"))
	return open.String()
}

// describe is a resolution as the log gives it.
func (r refineResolution) describe() string {
	switch {
	case r.How == refineContested:
		return fmt.Sprintf("Contested: %s", r.Evidence)
	case r.How == refineDeclined:
		return "Declined"
	case r.Quote == "":
		return fmt.Sprintf("Resolved (%s)", r.How)
	}
	return fmt.Sprintf("Resolved (%s): %q", r.How, r.Quote)
}

// contested are the findings the author contested, in every round.
func (s *refineState) contested() []refineLogEntry {
	var out []refineLogEntry
	for _, round := range s.Rounds {
		for _, finding := range round.Findings {
			if resolution := round.resolution(finding.ID); resolution != nil && resolution.How == refineContested {
				out = append(out, refineLogEntry{Round: round.Number, refineFinding: finding, Resolution: resolution})
			}
		}
	}
	return out
}

// demoteHeadings puts a paraphrase's ## headings under the log's ###.
func demoteHeadings(text string) string {
	return strings.ReplaceAll("\n"+strings.TrimSpace(text), "\n## ", "\n#### ")[1:]
}

func orNone(text string) string {
	if text == "" {
		return workflowengine.RefineTemplateNone
	}
	return text
}

func orDash(text string) string {
	if text == "" {
		return "under way"
	}
	return text
}

// The refinements of runs that have not ended are held in
// <data_dir>/refine/runs/<run>, so that a run that ends without reaching
// refine.close (Stop at its gate, a cancel, a failure) still stops the
// critic and a new author: the run-ended hook tells refine.close of it.

// holdRun records that a run's refinement may leave agents running.
func (r *RefineSteps) holdRun(runID, refineID string) error {
	return r.index("runs", runID, refineID)
}

// RunsHeld are the runs whose refinements may still leave agents running.
func (e *refineClose) RunsHeld(context.Context) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(e.r.dataDir, RefineFolder, "runs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var runs []string
	for _, entry := range entries {
		runs = append(runs, entry.Name())
	}
	return runs, err
}

// RunEnded stops what a run's refinement left running: the critic, and a
// new author unless the refinement ended clean with keep_author. It is
// told again until it has let the run go, so it may run more than once.
func (e *refineClose) RunEnded(ctx context.Context, end WorkflowRunEnd) {
	r := e.r
	if !scratchName.MatchString(end.RunID) {
		return
	}
	held := filepath.Join(r.dataDir, RefineFolder, "runs", end.RunID)
	raw, err := os.ReadFile(held)
	if err != nil {
		return
	}
	if state, err := r.load(strings.TrimSpace(string(raw))); err == nil {
		r.stopCritics(ctx, state)
		if state.NewAuthor && !(state.KeepAuthor && end.Status == "succeeded") {
			r.stopSlot(ctx, state.AuthorTask, state.AuthorSlot)
		}
	}
	_ = os.Remove(held)
}
