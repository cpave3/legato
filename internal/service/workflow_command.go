package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	gh "github.com/cpave3/legato/internal/engine/github"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// command.run (LEG-1033) runs a command with no agent: a deterministic
// tool on a checkout, such as an analyser on a pull request. Its start
// only checks the step and makes it wait; a host claims the attempt
// (workflow_command_claims) and runs the command in a goroutine, in a
// fresh clone or an earlier step's folder, inside Legato's sandbox, then
// settles the step with its exit code, its output and the files it left
// in LEGATO_STEP_OUT. The clone goes when the command ends.
//
// Only a workflow whose file is in the operator's own workflows folder may
// run a command, and the command is the file's own words (an expression
// may not give it), so neither a repository's .legato/workflows nor a
// workflow that calls one can choose what runs on this machine.

// CommandRunStepType is workflowengine.CommandRunStepType, as the
// executor names it.
const CommandRunStepType = "command.run"

// The error codes a command.run step fails with.
const (
	CommandErrorNotAllowed  = "command_not_allowed"
	CommandErrorFailed      = "command_failed"
	CommandErrorSandbox     = "sandbox_unavailable"
	CommandErrorClone       = "clone_failed"
	CommandErrorOutput      = "output_missing"
	CommandErrorInterrupted = "command_interrupted"
	CommandErrorInvalid     = "invalid_input"
)

// commandOutputCap is how much of stdout and of stderr a step keeps as
// its outputs.
const commandOutputCap = 64 << 10

// commandPrepareLimit bounds making a command's clone: the cache's fetch,
// the pull request's head and the checkout.
const commandPrepareLimit = 10 * time.Minute

// commandClaimGrace is how long past its command's time a claim holds:
// enough to keep its files and settle the step.
const commandClaimGrace = 2 * time.Minute

// commandSlot is the slot a command's clone is recorded in: a named one,
// so it is always new, never joined by the task's agent, and leaves the
// task's code context alone.
const commandSlot = "command"

// CommandClones makes and removes the clones commands run in
// (*RepositoryService is one).
type CommandClones interface {
	PullHead(ctx context.Context, repo string, number int) error
	JobClone(ctx context.Context, req JobCloneRequest) (store.JobClone, error)
	RemoveJobClone(ctx context.Context, id int64) error
	CachePath(repo string) string
}

// CommandPR is what a command learns of the pull request it runs on.
type CommandPR struct {
	Base    string
	HeadSHA string
}

// CommandPRReader reads a pull request's base branch and head.
type CommandPRReader interface {
	CommandPR(ctx context.Context, repo string, number int) (CommandPR, error)
}

// CommandRunExecutor is command.run.
type CommandRunExecutor struct {
	workflows *WorkflowService
	sandbox   CommandSandbox
	clones    CommandClones
	prs       CommandPRReader
	// allowed is the operator's own workflows folder, the only one whose
	// workflows may run commands; "" allows none.
	allowed string
	holder  string
	now     func() time.Time

	mu      sync.Mutex
	running map[string]context.CancelFunc
	// done, when set, hears of each command this process settles: tests
	// wait on it.
	done func(attemptID string)
}

// NewCommandRunExecutor runs commands in sandbox, in clones made by clones
// (nil: only working_dir steps run), on pull requests prs reads, for
// workflows whose files are in allowed.
func NewCommandRunExecutor(sandbox CommandSandbox, clones CommandClones, prs CommandPRReader, allowed string) *CommandRunExecutor {
	host, _ := os.Hostname()
	return &CommandRunExecutor{sandbox: sandbox, clones: clones, prs: prs, allowed: allowed,
		holder: fmt.Sprintf("%s-%d", host, os.Getpid()), now: time.Now, running: map[string]context.CancelFunc{}}
}

func (e *CommandRunExecutor) Type() string { return CommandRunStepType }

// commandStep is a command.run step's with, checked.
type commandStep struct {
	run        string
	repo       string
	prNumber   int
	ref        string
	branch     string
	workingDir string
	timeout    time.Duration
	okCodes    []int
}

func commandInvalid(format string, args ...any) error {
	return &WorkflowStepError{Code: CommandErrorInvalid, Message: fmt.Sprintf(format, args...)}
}

// parseCommandStep reads a resolved with.
func parseCommandStep(with map[string]any) (commandStep, error) {
	c, err := commandPlace(with)
	if err != nil {
		return c, err
	}
	if c.run, err = workflowString(with, "run", true); err != nil {
		return c, commandInvalid("with %v", err)
	}
	if c.timeout, err = workflowengine.CommandTimeout(with["timeout"]); err != nil {
		return c, commandInvalid("%v", err)
	}
	if c.okCodes, err = workflowengine.CommandOKExitCodes(with["ok_exit_codes"]); err != nil {
		return c, commandInvalid("%v", err)
	}
	return c, nil
}

// commandPlace reads where a command runs: repo and what of it, or
// working_dir.
func commandPlace(with map[string]any) (commandStep, error) {
	var c commandStep
	for key, into := range map[string]*string{"repo": &c.repo, "ref": &c.ref, "branch": &c.branch, "working_dir": &c.workingDir} {
		value, err := workflowString(with, key, false)
		if err != nil {
			return c, commandInvalid("with %v", err)
		}
		*into = strings.TrimSpace(value)
	}
	number, err := commandPRNumber(with["pr_number"])
	if err != nil {
		return c, err
	}
	c.prNumber = number
	return c, c.checkPlace()
}

// commandPRNumber is with.pr_number, 0 when not given.
func commandPRNumber(raw any) (int, error) {
	if raw == nil || raw == "" {
		return 0, nil
	}
	number, err := workflowInt(raw)
	if err != nil || number <= 0 {
		return 0, commandInvalid("with pr_number must be a pull request's number, not %v", raw)
	}
	return number, nil
}

// checkPlace refuses a place that is not one: both or neither of repo and
// working_dir, a repository that is not owner/name, a relative folder, or
// more than one of pr_number, ref and branch.
func (c commandStep) checkPlace() error {
	switch {
	case (c.repo == "") == (c.workingDir == ""):
		return commandInvalid("with takes repo or working_dir: exactly one")
	case c.repo != "" && validRepo(c.repo) != nil:
		return commandInvalid("with repo must be owner/name, not %q", c.repo)
	case c.workingDir != "" && !filepath.IsAbs(c.workingDir):
		return commandInvalid("with working_dir must be an absolute path, not %q", c.workingDir)
	case len(slices.DeleteFunc([]bool{c.prNumber > 0, c.ref != "", c.branch != ""}, func(set bool) bool { return !set })) > 1:
		return commandInvalid("with takes one of pr_number, ref and branch")
	}
	return nil
}

// Start checks the step and where its workflow came from, and makes it
// wait: the command runs once the step waits (Waiting), on a host.
func (e *CommandRunExecutor) Start(_ context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	if err := e.permitted(step.DefinitionSource); err != nil {
		return WorkflowExecutionResult{}, err
	}
	if _, err := parseCommandStep(step.With); err != nil {
		return WorkflowExecutionResult{}, err
	}
	if e.sandbox == nil {
		return WorkflowExecutionResult{}, &WorkflowStepError{Code: CommandErrorSandbox, Err: ErrCommandSandbox}
	}
	return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
}

// permitted says whether a workflow whose file is source may run commands:
// only one in the operator's own workflows folder, links resolved.
func (e *CommandRunExecutor) permitted(source string) error {
	refuse := func(why string) error {
		return &WorkflowStepError{Code: CommandErrorNotAllowed, Message: "command.run runs only in a workflow in your own workflows folder (" + e.allowedName() + "): " + why}
	}
	if e.allowed == "" {
		return refuse("this Legato names no such folder")
	}
	if source == "" || !filepath.IsAbs(source) {
		return refuse("this workflow has no file there")
	}
	folder, err := filepath.EvalSymlinks(e.allowed)
	if err != nil {
		return refuse("the folder cannot be read")
	}
	file, err := filepath.EvalSymlinks(source)
	if err != nil {
		return refuse(source + " cannot be read")
	}
	if filepath.Dir(file) != folder {
		return refuse(source + " is not in it")
	}
	return nil
}

func (e *CommandRunExecutor) allowedName() string {
	if e.allowed == "" {
		return "none"
	}
	return e.allowed
}

// Waiting runs the command of a step that now waits, unless this process
// only records steps: a host's reconcile then takes it.
func (e *CommandRunExecutor) Waiting(ctx context.Context, attempt store.WorkflowStepAttempt) {
	if e.workflows == nil || e.workflows.recordOnly {
		return
	}
	e.launch(context.WithoutCancel(ctx), attempt)
}

// Cancel stops the attempt's command when it runs in this process; its
// clone goes as it ends. A command another host runs ends at its time,
// and its result is refused then.
func (e *CommandRunExecutor) Cancel(_ context.Context, attempt store.WorkflowStepAttempt) error {
	e.mu.Lock()
	cancel := e.running[attempt.ID]
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// launch claims an attempt and runs its command in a goroutine; another
// host's claim leaves it to that host.
func (e *CommandRunExecutor) launch(ctx context.Context, attempt store.WorkflowStepAttempt) {
	db := e.workflows.store
	run, with, err := e.attemptStep(ctx, attempt)
	if err != nil {
		log.Printf("workflows: command step %s of %s: %v", attempt.Path, attempt.RunID, err)
		return
	}
	step, err := parseCommandStep(with)
	if err == nil {
		err = e.permitted(run.Run.DefinitionSource)
	}
	now := e.now()
	won, claimErr := db.ClaimWorkflowCommand(ctx, attempt.ID, e.holder, now, now.Add(commandPrepareLimit+step.timeout+commandClaimGrace))
	if claimErr != nil {
		log.Printf("workflows: claiming command step %s of %s: %v", attempt.Path, attempt.RunID, claimErr)
		return
	}
	if !won {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	e.running[attempt.ID] = cancel
	e.mu.Unlock()
	go func() {
		defer func() {
			cancel()
			e.mu.Lock()
			delete(e.running, attempt.ID)
			e.mu.Unlock()
			if e.done != nil {
				e.done(attempt.ID)
			}
		}()
		if err != nil {
			e.settle(ctx, attempt, nil, err)
			return
		}
		outputs, runErr := e.run(runCtx, attempt, run, step)
		e.settle(ctx, attempt, outputs, runErr)
	}()
}

// settle completes or fails the waiting step; a step no longer waiting
// (cancelled, timed out) keeps its end.
func (e *CommandRunExecutor) settle(ctx context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any, runErr error) {
	var err error
	if runErr != nil {
		_, err = e.workflows.FailWaitingError(ctx, attempt.RunID, attempt.Path, attempt.ID, runErr)
	} else {
		_, err = e.workflows.CompleteWaiting(ctx, attempt.RunID, attempt.Path, attempt.ID, outputs)
	}
	var recorded *StepRecordedError
	if err != nil && !errors.Is(err, store.ErrWorkflowStateConflict) && !errors.As(err, &recorded) {
		log.Printf("workflows: settling command step %s of %s: %v", attempt.Path, attempt.RunID, err)
	}
}

// attemptStep is the attempt's run and its step's resolved with.
func (e *CommandRunExecutor) attemptStep(ctx context.Context, attempt store.WorkflowStepAttempt) (*store.WorkflowRunView, map[string]any, error) {
	view, err := e.workflows.store.GetWorkflowRun(ctx, attempt.RunID)
	if err != nil {
		return nil, nil, err
	}
	with, err := e.workflows.attemptWith(ctx, attempt)
	if err != nil {
		return nil, nil, err
	}
	return view, with, nil
}

// run makes the command's place, runs it and reads its outputs.
func (e *CommandRunExecutor) run(ctx context.Context, attempt store.WorkflowStepAttempt, view *store.WorkflowRunView, step commandStep) (map[string]any, error) {
	declared, err := commandDeclaredOutputs(view, attempt.Path)
	if err != nil {
		return nil, err
	}
	command := SandboxedCommand{Script: step.run, Env: map[string]string{"LEGATO_RUN_ID": attempt.RunID, "LEGATO_STEP": attempt.Path}, Timeout: step.timeout}
	cleanup, err := e.place(ctx, attempt, step, &command)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	result, err := e.sandbox.RunCommand(ctx, command)
	if errors.Is(err, ErrCommandSandbox) {
		return nil, &WorkflowStepError{Code: CommandErrorSandbox, Err: err}
	}
	if err != nil {
		return nil, fmt.Errorf("running the command: %w", err)
	}
	defer func() { _ = os.RemoveAll(filepath.Dir(result.OutDir)) }()
	outputs := map[string]any{
		workflowengine.CommandOutputExitCode: result.ExitCode,
		workflowengine.CommandOutputStdout:   capText(result.Stdout),
		workflowengine.CommandOutputStderr:   capText(result.Stderr),
	}
	if err := commandOutcome(step, result, outputs); err != nil {
		return nil, err
	}
	return outputs, e.keepFiles(ctx, attempt, result.OutDir, declared, outputs)
}

// place puts the command in its clone, or its folder, and says what to do
// when it ends.
func (e *CommandRunExecutor) place(ctx context.Context, attempt store.WorkflowStepAttempt, step commandStep, command *SandboxedCommand) (func(), error) {
	env := command.Env
	if step.repo == "" {
		return func() {}, e.placeInFolder(ctx, step, command)
	}
	env["LEGATO_REPO"] = step.repo
	clone, pr, err := e.makeClone(ctx, attempt, step)
	if err != nil {
		return nil, err
	}
	command.Dir, command.JobDir, command.RepoCache = clone.Path, clone.Path, e.clones.CachePath(step.repo)
	if step.prNumber > 0 {
		env["LEGATO_PR_NUMBER"], env["LEGATO_PR_BASE"], env["LEGATO_PR_HEAD_SHA"] = strconv.Itoa(step.prNumber), pr.Base, pr.HeadSHA
	}
	return func() { e.removeClone(clone) }, nil
}

// placeInFolder runs the command read-only in working_dir, shown its
// clone's cache when it is a job clone.
func (e *CommandRunExecutor) placeInFolder(ctx context.Context, step commandStep, command *SandboxedCommand) error {
	if info, err := os.Stat(step.workingDir); err != nil || !info.IsDir() {
		return commandInvalid("with working_dir %s is not a directory", step.workingDir)
	}
	command.Dir, command.ReadOnly = step.workingDir, true
	if clone, err := e.workflows.store.JobCloneByPath(ctx, step.workingDir); err == nil && e.clones != nil {
		command.JobDir, command.RepoCache = clone.Path, e.clones.CachePath(clone.Repo)
		command.Env["LEGATO_REPO"] = clone.Repo
	}
	return nil
}

// commandOutcome fails a command that ran past its time or exited with a
// code that does not pass, with its outputs.
func commandOutcome(step commandStep, result *CommandRunResult, outputs map[string]any) error {
	if result.TimedOut {
		return &WorkflowStepError{Code: WorkflowErrorTimeout, Outputs: outputs,
			Message: fmt.Sprintf("the command ran past its time limit of %s and was stopped", step.timeout)}
	}
	if slices.Contains(step.okCodes, result.ExitCode) {
		return nil
	}
	message := fmt.Sprintf("the command exited with %d", result.ExitCode)
	if last := lastLine(result.Stderr); last != "" {
		message += ": " + last
	}
	return &WorkflowStepError{Code: CommandErrorFailed, Outputs: outputs, Message: message}
}

// keepFiles keeps the declared files the command left in its out folder
// as the run's, adding them to outputs.
func (e *CommandRunExecutor) keepFiles(ctx context.Context, attempt store.WorkflowStepAttempt, outDir string, declared map[string]workflowengine.Output, outputs map[string]any) error {
	if len(declared) == 0 {
		return nil
	}
	artifacts := make(map[string]string, len(declared))
	for key, spec := range declared {
		artifacts[key] = spec.Path
	}
	files, err := e.workflows.collector.Collect(ctx, WorkflowOutputRequest{RunID: attempt.RunID, StepID: attempt.Path, AttemptID: attempt.ID, TaskID: attempt.TaskID,
		WorkingDir: outDir, Declared: declared, Artifacts: artifacts})
	if err != nil {
		return &WorkflowStepError{Code: CommandErrorOutput, Outputs: outputs, Message: fmt.Sprintf("the command did not leave its declared files in LEGATO_STEP_OUT: %v", err)}
	}
	maps.Copy(outputs, files)
	return nil
}

// makeClone makes the command's clone: at a pull request's head (fetched
// into the cache first), a ref, a branch on GitHub or the default branch.
func (e *CommandRunExecutor) makeClone(ctx context.Context, attempt store.WorkflowStepAttempt, step commandStep) (store.JobClone, CommandPR, error) {
	if e.clones == nil {
		return store.JobClone{}, CommandPR{}, &WorkflowStepError{Code: CommandErrorClone, Message: "this Legato has no repository cache to clone " + step.repo + " from"}
	}
	ctx, cancel := context.WithTimeout(ctx, commandPrepareLimit)
	defer cancel()
	failed := func(format string, args ...any) error {
		return &WorkflowStepError{Code: CommandErrorClone, Message: fmt.Sprintf(format, args...)}
	}
	req := JobCloneRequest{ExecutionID: attempt.ID, TaskID: attempt.TaskID, Repo: step.repo, Ref: step.ref, Own: true, Slot: commandSlot}
	var pr CommandPR
	switch {
	case step.prNumber > 0:
		if e.prs == nil {
			return store.JobClone{}, pr, failed("this Legato cannot read pull requests")
		}
		var err error
		if pr, err = e.prs.CommandPR(ctx, step.repo, step.prNumber); err != nil {
			return store.JobClone{}, pr, failed("reading pull request #%d of %s: %v", step.prNumber, step.repo, err)
		}
		if err := e.clones.PullHead(ctx, step.repo, step.prNumber); err != nil {
			return store.JobClone{}, pr, failed("%v", err)
		}
		req.Ref = pr.HeadSHA
	case step.branch != "":
		req.Ref, req.Branch, req.PushedBranch = step.branch, step.branch, true
	}
	clone, err := e.clones.JobClone(ctx, req)
	if err != nil {
		return store.JobClone{}, pr, failed("cloning %s: %v", step.repo, err)
	}
	// A host that finds this one gone removes the clone.
	if err := e.workflows.store.SetWorkflowCommandClone(ctx, attempt.ID, clone.ID); err != nil {
		e.removeClone(clone)
		return store.JobClone{}, pr, err
	}
	return clone, pr, nil
}

// removeClone removes a command's clone, whatever ended the command.
func (e *CommandRunExecutor) removeClone(clone store.JobClone) {
	if err := e.clones.RemoveJobClone(context.Background(), clone.ID); err != nil {
		log.Printf("workflows: removing the command's clone %s: %v", clone.Path, err)
	}
}

// commandDeclaredOutputs are the files the step at path declares.
func commandDeclaredOutputs(view *store.WorkflowRunView, path string) (map[string]workflowengine.Output, error) {
	for _, row := range view.Steps {
		if row.Path != path {
			continue
		}
		var step workflowengine.Step
		if err := json.Unmarshal([]byte(row.DefinitionJSON), &step); err != nil {
			return nil, fmt.Errorf("step %s: %w", path, err)
		}
		return step.Outputs, nil
	}
	return nil, fmt.Errorf("run %s has no step %s", view.Run.ID, path)
}

// reconcile takes up the command steps that wait with no host running
// them: one no host claimed (started by a process that only records) is
// claimed and run; one whose claim ran out was a process's that stopped,
// and fails, its clone removed.
func (e *CommandRunExecutor) reconcile(ctx context.Context) {
	if e.workflows == nil || e.workflows.recordOnly {
		return
	}
	db := e.workflows.store
	// codeeval-ignore lost-errors/log-and-continue: the claims of ended steps only take room; the next reconcile prunes them
	if err := db.PruneWorkflowCommandClaims(ctx); err != nil {
		log.Printf("workflows: pruning command claims: %v", err)
	}
	waiting, err := db.ListWorkflowAttemptsByExecutor(ctx, workflowengine.CommandRunStepType, WorkflowStepWaiting)
	if err != nil {
		log.Printf("workflows: waiting command steps: %v", err)
		return
	}
	for _, attempt := range waiting {
		claim, err := db.GetWorkflowCommandClaim(ctx, attempt.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			e.launch(ctx, attempt)
		case err != nil:
			log.Printf("workflows: command step %s of %s: %v", attempt.Path, attempt.RunID, err)
		case e.now().After(claim.Expires):
			e.interrupted(ctx, attempt, *claim)
		}
	}
}

// interrupted fails a command step whose host stopped while it ran.
func (e *CommandRunExecutor) interrupted(ctx context.Context, attempt store.WorkflowStepAttempt, claim store.WorkflowCommandClaim) {
	if claim.CloneID != 0 && e.clones != nil {
		// codeeval-ignore lost-errors/log-and-continue: a clone left is removed by the job clone sweep once idle
		if err := e.clones.RemoveJobClone(ctx, claim.CloneID); err != nil && !errors.Is(err, store.ErrNotFound) {
			log.Printf("workflows: removing job clone %d of an interrupted command: %v", claim.CloneID, err)
		}
	}
	e.settle(ctx, attempt, nil, &WorkflowStepError{Code: CommandErrorInterrupted,
		Message: "Legato stopped while the command ran (" + claim.Holder + "); Retry runs it again"})
}

// capText is the start of a command's output, cut at commandOutputCap on
// a rune's boundary.
func capText(text string) string {
	if len(text) <= commandOutputCap {
		return text
	}
	cut := text[:commandOutputCap]
	return strings.ToValidUTF8(cut, "")
}

// ReconcileCommands takes up the command.run steps no host is running
// (CommandRunExecutor.reconcile). The advance loop runs it at its start
// and each reconcile.
func (s *WorkflowService) ReconcileCommands(ctx context.Context) {
	if command, ok := s.executors[workflowengine.CommandRunStepType].(*CommandRunExecutor); ok {
		command.reconcile(ctx)
	}
}

// GitHubCommandPRs reads a pull request's base branch and head with
// Legato's read-only GitHub client.
type GitHubCommandPRs struct{ Client *gh.Client }

func (g GitHubCommandPRs) CommandPR(_ context.Context, repo string, number int) (CommandPR, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" {
		return CommandPR{}, fmt.Errorf("repository %q is not owner/name", repo)
	}
	pr, err := g.Client.FetchPRByNumber(owner, name, number)
	if err != nil {
		return CommandPR{}, err
	}
	if pr == nil || !pr.HasPR || pr.HeadSHA == "" {
		return CommandPR{}, fmt.Errorf("%s has no pull request #%d", repo, number)
	}
	return CommandPR{Base: pr.BaseBranch, HeadSHA: pr.HeadSHA}, nil
}
