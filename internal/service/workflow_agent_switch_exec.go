package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The agent.run executor's half of a mid-step agent switch (LEG-1134):
// what a switch of its step's agent would be, and starting the
// replacement. The workflow service owns the run's state — the attempt, its
// suspension, its wait — and calls through here to stop the old agent and
// start the new one, since this executor owns what the step's agent is:
// its assignment, its tool and its launch.

// switchFacts are what the replacement agent takes over from, read from the
// old agent's session or, when a switch is being finished that a crash left
// half-done, from the attempt's execution.
type switchFacts struct {
	agent       string
	executionID string
	workingDir  string
	slot        string
	attribution string
	label       string
	task        string
	engram      string
}

// switchFactsOf reads the facts from a live session, else from the attempt's
// execution.
func (e *AgentRunExecutor) switchFactsOf(ctx context.Context, attempt store.WorkflowStepAttempt, old *store.AgentSession) (switchFacts, error) {
	if old != nil {
		return switchFacts{
			agent: old.AgentKind, executionID: old.ExecutionID, workingDir: old.WorkingDir,
			slot: old.Slot, attribution: old.AttributionTaskID, label: old.ExecutionLabel,
			task: old.TaskID, engram: old.Engram,
		}, nil
	}
	reader, ok := e.agents.(interface {
		AttemptExecutionOf(context.Context, store.WorkflowStepAttempt) (*store.Execution, error)
	})
	if !ok {
		return switchFacts{}, fmt.Errorf("the attempt's execution cannot be read")
	}
	execution, err := reader.AttemptExecutionOf(ctx, attempt)
	if err != nil {
		return switchFacts{}, fmt.Errorf("reading the agent the switch stops: %w", err)
	}
	return switchFacts{
		agent: execution.AgentKind, executionID: execution.ID, workingDir: execution.WorkingDir,
		slot: execution.Slot, attribution: execution.TaskID, label: execution.Label,
		task: execution.ExecutionTaskID,
	}, nil
}

// SwitchOptions is the workflowAgentSwitcher's view of a switch: what the
// run page's choice shows, and with req naming a tool, the preflight that
// refuses one this Legato cannot start — before anything is stopped.
func (e *AgentRunExecutor) SwitchOptions(ctx context.Context, step ResolvedWorkflowStep, attempt store.WorkflowStepAttempt, old *store.AgentSession, req *SwitchAgentRequest) (SwitchAgentOptions, error) {
	facts, err := e.switchFactsOf(ctx, attempt, old)
	if err != nil {
		return SwitchAgentOptions{}, err
	}
	options := SwitchAgentOptions{
		Current:  SwitchAgentCurrent{Agent: facts.agent, WorkingDir: facts.workingDir},
		Checkout: SwitchAgentCheckout{Dir: facts.workingDir},
	}
	if old != nil {
		options.Current.Activity = old.Activity
		options.Current.NeedsConfirm = old.Activity == store.ActivityWorking
	}
	if finder, ok := e.agents.(interface {
		RegisteredAdapters() []string
	}); ok {
		options.Tools = finder.RegisteredAdapters()
	}
	if clone, err := e.cloneOf(ctx, facts.workingDir); err == nil {
		options.Checkout.Branch, options.Checkout.Repo, options.Checkout.CloneID = clone.Branch, clone.Repo, clone.ID
	} else if branch, _, err := gitrepo.Head(facts.workingDir); err == nil {
		options.Checkout.Branch = branch
	}
	if changes, err := (gitrepo.Runner{}).Changes(ctx, facts.workingDir, ""); err == nil {
		options.Checkout.Commits, options.Checkout.Uncommitted = len(changes.Commits), len(changes.Uncommitted)
		if options.Checkout.Branch == "" {
			options.Checkout.Branch = changes.Branch
		}
	}
	options.Carries = switchCarries(step, facts, options.Checkout)
	if req == nil {
		return options, nil
	}

	// The preflight: refuse a switch that could not start its replacement,
	// before the old agent is stopped. AdapterFor falls back to the default
	// tool for a name it does not know, so the configured list decides what
	// exists.
	if req.Tool == "" {
		return SwitchAgentOptions{}, switchRefusal(WorkflowSwitchUnknownTool, "name the agent tool to switch to; configured: "+strings.Join(options.Tools, ", "))
	}
	if len(options.Tools) > 0 && !slices.Contains(options.Tools, req.Tool) {
		return SwitchAgentOptions{}, switchRefusal(WorkflowSwitchUnknownTool, fmt.Sprintf("%q is not a configured agent tool; configured: %s", req.Tool, strings.Join(options.Tools, ", ")))
	}
	finder, ok := e.agents.(interface{ AdapterFor(string) AIToolAdapter })
	if !ok {
		return SwitchAgentOptions{}, nil
	}
	adapter := finder.AdapterFor(req.Tool)
	if adapter == nil {
		return SwitchAgentOptions{}, switchRefusal(WorkflowSwitchUnknownTool, fmt.Sprintf("%q is not a configured agent tool; configured: %s", req.Tool, strings.Join(options.Tools, ", ")))
	}
	if _, launchable := adapter.(LaunchCommandAdapter); !launchable {
		return SwitchAgentOptions{}, switchRefusal(WorkflowSwitchToolCannotStart, fmt.Sprintf("%s cannot start an agent session here", req.Tool))
	}
	if validator, ok := adapter.(LaunchValidator); ok {
		if err := validator.ValidateLaunch(ctx, "", nil); err != nil {
			return SwitchAgentOptions{}, switchRefusal(WorkflowSwitchToolCannotStart, fmt.Sprintf("%s cannot start: %v", req.Tool, err))
		}
	}
	if req.Tool == facts.agent && req.Model == "" {
		return SwitchAgentOptions{}, switchRefusal(WorkflowSwitchSameTool, fmt.Sprintf("%s is the tool already running; name another, or a model to change this one to", req.Tool))
	}
	return options, nil
}

// cloneOf is the live job clone at a path, when the runner can read one.
func (e *AgentRunExecutor) cloneOf(ctx context.Context, path string) (store.JobClone, error) {
	if path == "" {
		return store.JobClone{}, store.ErrNotFound
	}
	reader, ok := e.agents.(interface {
		JobCloneAt(context.Context, string) (store.JobClone, error)
	})
	if !ok {
		return store.JobClone{}, store.ErrNotFound
	}
	return reader.JobCloneAt(ctx, path)
}

// switchCarries are the lines of what the replacement receives.
func switchCarries(step ResolvedWorkflowStep, facts switchFacts, checkout SwitchAgentCheckout) []string {
	carries := []string{
		"the step's assignment and its completion contract, on the same attempt: nothing is re-run from the start",
		"the checkout as the old agent left it: its branch, commits and uncommitted files",
		fmt.Sprintf("the task and its slot (%s), Legato's sandbox, and the workflow identity (LEGATO_TASK_ID, LEGATO_WORKFLOW_RUN_ID, LEGATO_WORKFLOW_STEP_ID, LEGATO_WORKFLOW_ATTEMPT_ID)", firstNonEmpty(facts.slot, store.SlotMain)),
		"a fresh session: none of the old conversation, credentials or permission grants carry over",
	}
	if checkout.Dir != "" {
		carries[1] = fmt.Sprintf("the checkout as the old agent left it: %s", checkout.Dir)
	}
	return carries
}

// SwitchAgent is the workflowAgentSwitcher's act: it stops the old agent
// (when one runs) and starts the replacement, a fresh session of req's tool
// in the same checkout, with the step's assignment and the completion
// contract of the same attempt, bound to the attempt before its launch
// command is typed.
func (e *AgentRunExecutor) SwitchAgent(ctx context.Context, step ResolvedWorkflowStep, attempt store.WorkflowStepAttempt, old *store.AgentSession, req SwitchAgentRequest, bind func(store.AgentSession) error) (*store.AgentSession, error) {
	// Stop the old writer first, as the workflow's own control does: the
	// attempt is suspended, so nothing settles or fails the step on its end,
	// and the pane's session name is free for the replacement.
	if old != nil {
		if err := e.agents.KillAgent(ctx, AgentSlotKey(old.TaskID, old.Slot)); err != nil {
			return nil, fmt.Errorf("stopping the %s agent: %w", old.AgentKind, err)
		}
	}
	facts, err := e.switchFactsOf(ctx, attempt, old)
	if err != nil {
		return nil, err
	}
	name, _ := workflowString(step.With, "name", false)
	assignment, err := e.switchAssignment(ctx, step, facts)
	if err != nil {
		return nil, err
	}
	// The engram the step demands of its agent, as its start demanded.
	engram, err := workflowString(step.With, "engram", false)
	if err != nil {
		return nil, err
	}
	hooksOff, err := step.hookOffs()
	if err != nil {
		return nil, err
	}
	opts := AgentSpawnOptions{
		Start:     StartSwitched,
		AgentKind: req.Tool, Model: req.Model,
		Label:             facts.label,
		Slot:              facts.slot,
		WorkingDir:        facts.workingDir,
		Assignment:        assignment,
		AttributionTaskID: facts.attribution,
		Engram:            firstNonEmpty(facts.engram, strings.TrimSpace(engram)),
		EngramRequired:    strings.TrimSpace(engram) != "",
		BindSession:       bind,
		ExtraEnv: map[string]string{
			"LEGATO_TASK_ID":             facts.task,
			"LEGATO_WORKFLOW_RUN_ID":     step.RunID,
			"LEGATO_WORKFLOW_STEP_ID":    step.StepID,
			"LEGATO_WORKFLOW_ATTEMPT_ID": attempt.ID,
		},
	}
	if !workflowengine.AgentOnTask(step.With) {
		// The workflow's own agent: attributed to its card, owned by the
		// run, stopped when the step completes.
		opts.ExecutionKind = store.ExecutionWorkflowAgent
		opts.WorkflowRunID = step.RunID
	}
	// A task's own agent (on: <task>) is spawned plain, as its start does:
	// its stage is the card's and it outlives the step, and its environment
	// alone names the step, which its contract names too.
	if e.binaryPath != "" {
		opts.ExtraEnv["LEGATO_WORKFLOW_BINARY"] = e.binaryPath
	}
	opts.ChosenHooksOff = hooksOff
	session, err := e.agents.SpawnWorkflowAgent(ctx, facts.task, name, opts)
	if err != nil {
		return nil, err
	}
	return session, nil
}

// switchAssignment is the replacement's first and only briefing: the step's
// own assignment, what it takes over from, and the completion contract of
// the same attempt. The replacement never waits for a second message — its
// first turn is this.
func (e *AgentRunExecutor) switchAssignment(ctx context.Context, step ResolvedWorkflowStep, facts switchFacts) (string, error) {
	agentTask, err := stepAgentTask(step.With)
	if err != nil {
		return "", err
	}
	prompt, err := e.assignmentText(ctx, step, agentTask)
	if err != nil {
		return "", err
	}
	note := switchTakeoverNote(ctx, facts)
	return strings.TrimRight(prompt, "\n") + "\n\n" + note + "\n\n" + workflowContract(step, e.binaryPath), nil
}

// switchTakeoverNote is what the replacement is told it takes over from.
func switchTakeoverNote(ctx context.Context, facts switchFacts) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Taking over from %s\n", firstNonEmpty(facts.agent, "an earlier agent"))
	b.WriteString("You replace the agent that was working on this step, which stopped mid-work (it ran out of its quota). Its session is gone and yours is a fresh start: none of its conversation carries over.\n")
	if facts.workingDir != "" {
		fmt.Fprintf(&b, "Its checkout is yours unchanged: %s", facts.workingDir)
		if changes, err := (gitrepo.Runner{}).Changes(ctx, facts.workingDir, ""); err == nil {
			fmt.Fprintf(&b, " (branch %s, %d commit(s) since the base, %d uncommitted file(s))", firstNonEmpty(changes.Branch, "the one it is on"), len(changes.Commits), len(changes.Uncommitted))
		}
		b.WriteString(". Do not redo work already done: read `git log` and `git status` there, and the task's notes, before you start; finish what is missing and carry the work on.\n")
	} else {
		b.WriteString("Do not redo work already done: read the task's notes before you start; finish what is missing and carry the work on.\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// assignmentText is the work text of an agent.run step: its prompt, or its
// macro as the step sends it (on a card, with the card's key and title
// first).
func (e *AgentRunExecutor) assignmentText(ctx context.Context, step ResolvedWorkflowStep, agentTask string) (string, error) {
	macro, fromMacro, err := stepMacro(ctx, e.macros, step.With)
	if err != nil {
		return "", err
	}
	prompt := strings.TrimRight(macro.Keys, "\n")
	switch {
	case fromMacro && agentTask != "":
		return e.macros.Message(ctx, macro.Keys, agentTask, stepPR(step.With))
	case fromMacro:
		return macroPRHeader(step.With) + prompt, nil
	}
	return workflowString(step.With, "prompt", true)
}
