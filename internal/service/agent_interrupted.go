package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// ErrAgentNotResumable means an interrupted agent cannot be started again
// from where it was: a swarm owns it, it has no conversation to resume, or
// its folder is gone. Nothing is started.
var ErrAgentNotResumable = errors.New("interrupted agent cannot be resumed")

// InterruptedNote is the first message a resumed interrupted agent gets: it
// may have stopped in the middle of a step. Its tag marks it as Legato's own
// message, which the conversation draws apart from what the person typed.
const InterruptedNote = "[legato interrupted] Legato and this session were interrupted (the machine or tmux went down) while you were working, and your conversation has been resumed. Your last step may not have finished: check the state of what you were doing before you go on."

// InterruptedAgent is an agent that was running when Legato last stopped and
// whose tmux session was gone when it started again.
type InterruptedAgent struct {
	TaskID        string
	Title         string
	AgentKind     string
	WorkingDir    string
	Engram        string
	Sandboxed     bool
	Ephemeral     bool
	Resources     []string
	InterruptedAt time.Time
	// Resumable says its conversation can be resumed where it was.
	Resumable bool
	// CanStartNew says a new agent can start on its task in its place, when
	// it cannot be resumed (it never reported a conversation).
	CanStartNew bool
	// Reason says why it cannot be resumed; empty when it can.
	Reason string
	// Workflow is the workflow step its resume continues, nil for none.
	Workflow *InterruptedWorkflow
	// Account is the Claude account it ran on ("" for the default); nil
	// when it recorded none (another agent tool).
	Account *string
}

// InterruptedResult is how resuming one interrupted agent went.
type InterruptedResult struct {
	TaskID string
	Err    error
}

// InterruptedAgents finds the agents a crash took and starts them again.
type InterruptedAgents interface {
	// SweepInterruptedAgents marks the running agents whose tmux session is
	// gone as interrupted. It runs once, when Legato starts, before
	// anything else reconciles agents: later, a gone session is an agent
	// that ended. It says how many it marked.
	SweepInterruptedAgents(ctx context.Context) (int, error)
	ListInterruptedAgents(ctx context.Context) ([]InterruptedAgent, error)
	// ResumeInterruptedAgent starts the interrupted agent of a task again
	// as it was (tool, folder, resources, sandbox, engram), resuming its
	// conversation and telling it it was interrupted. With fresh, it
	// starts a new conversation instead, for an agent that never reported
	// one.
	ResumeInterruptedAgent(ctx context.Context, taskID string, fresh bool) error
	// ResumeAllInterruptedAgents resumes every interrupted agent that can
	// be resumed, and says how each went.
	ResumeAllInterruptedAgents(ctx context.Context) []InterruptedResult
	// DismissInterruptedAgent marks it ended, and ends its engram session.
	DismissInterruptedAgent(ctx context.Context, taskID string) error
}

var _ InterruptedAgents = (*agentService)(nil)

// InterruptedResumeRoute resumes the interrupted agent of a task that
// another service starts its own way (the Reeve, a handed-off task). It
// says whether it handled the task.
type InterruptedResumeRoute func(ctx context.Context, taskID string) (handled bool, err error)

// ResourceResolver finds resources by name.
type ResourceResolver interface {
	Resolve(ctx context.Context, names []string) ([]Resource, error)
}

// AddInterruptedResumeRoute adds a route that resumes some interrupted
// agents in place of the agent service.
func (a *agentService) AddInterruptedResumeRoute(route InterruptedResumeRoute) {
	a.interruptedMu.Lock()
	defer a.interruptedMu.Unlock()
	a.interruptedRoutes = append(a.interruptedRoutes, route)
}

// AddInterruptedListener adds a listener told each time the interrupted
// agents change: marked, resumed or dismissed.
func (a *agentService) AddInterruptedListener(listener func()) {
	a.interruptedMu.Lock()
	defer a.interruptedMu.Unlock()
	a.interruptedListeners = append(a.interruptedListeners, listener)
}

func (a *agentService) interruptedChanged() {
	a.interruptedMu.Lock()
	listeners := append([]func(){}, a.interruptedListeners...)
	a.interruptedMu.Unlock()
	for _, listener := range listeners {
		listener()
	}
}

// SetResourceResolver gives the agent service the resources an interrupted
// agent had, by name.
func (a *agentService) SetResourceResolver(resolver ResourceResolver) {
	a.interruptedMu.Lock()
	defer a.interruptedMu.Unlock()
	a.resourceResolver = resolver
}

func (a *agentService) SweepInterruptedAgents(ctx context.Context) (int, error) {
	sessions, err := a.store.ListAgentSessions(ctx)
	if err != nil {
		return 0, err
	}
	liveSessions, err := a.tmux.ListSessions()
	if err != nil {
		return 0, err
	}
	live := make(map[string]bool, len(liveSessions))
	for _, name := range liveSessions {
		live[name] = true
	}
	count := 0
	for _, s := range sessions {
		if live[s.TmuxSession] {
			continue
		}
		// A named slot's agent (a reviewer) belongs to the work that
		// started it, which hears that it died.
		status := store.AgentSessionInterrupted
		if IsNamedSlot(s.Slot) {
			status = "dead"
		}
		// A workflow step's agent that cannot be resumed is ended, and its
		// step fails saying why: the failed step is then the one item.
		stepReason := legacyAgentExited
		if status == store.AgentSessionInterrupted && a.trialAgent(ctx, s) {
			// An eval trial is never resumed (LEG-930): its steps fail
			// interrupted, which ends its trial unscored: infra, and its
			// agent ends.
			a.failTrialSteps(ctx, s)
			status = "dead"
		}
		if status == store.AgentSessionInterrupted && a.waitsOnAgentStep(ctx, s.ID) {
			if plan := a.planInterruptedResume(ctx, s); plan.err != nil {
				status = "dead"
				stepReason = workflowNotResumable(plan.err)
			}
		}
		if err := a.endGoneSessionFor(ctx, s, status, stepReason); err != nil {
			return count, err
		}
		if status == store.AgentSessionInterrupted {
			count++
		}
	}
	if count > 0 {
		defer a.interruptedChanged()
		log.Printf("agents: %d agent(s) were interrupted while Legato was down", count)
	}
	a.sweepOrphanOperatorItems(ctx)
	return count, nil
}

func (a *agentService) ListInterruptedAgents(ctx context.Context) ([]InterruptedAgent, error) {
	sessions, err := a.store.ListInterruptedAgentSessions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]InterruptedAgent, 0, len(sessions))
	for _, s := range sessions {
		plan := a.planInterruptedResume(ctx, s)
		agent := InterruptedAgent{
			TaskID: s.TaskID, AgentKind: s.AgentKind, Engram: s.Engram, Sandboxed: s.Sandboxed,
			WorkingDir: plan.workingDir, Resources: plan.resources,
			Resumable: plan.err == nil, CanStartNew: plan.canStartNew,
			Workflow: a.interruptedWorkflowOf(ctx, plan.open),
		}
		if identity := plan.opt.AccountIdentity; identity != nil {
			account := identity.Account
			agent.Account = &account
		}
		if plan.err != nil {
			agent.Reason = reasonOf(plan.err)
		}
		if task, err := a.store.GetTask(ctx, s.TaskID); err == nil {
			agent.Title, agent.Ephemeral = task.Title, task.Ephemeral
		}
		if s.EndedAt != nil {
			agent.InterruptedAt, _ = time.Parse("2006-01-02 15:04:05", *s.EndedAt)
		}
		out = append(out, agent)
	}
	return out, nil
}

func (a *agentService) ResumeInterruptedAgent(ctx context.Context, taskID string, fresh bool) error {
	session, err := a.store.GetInterruptedAgentSession(ctx, taskID)
	if err != nil {
		return err
	}
	a.interruptedMu.Lock()
	routes := append([]InterruptedResumeRoute(nil), a.interruptedRoutes...)
	a.interruptedMu.Unlock()
	if !fresh {
		routeCtx := ctx
		// A handed-off agent's open workflow step goes on through its
		// handoff's route (LEG-722).
		if open := a.interruptedAttemptOf(ctx, *session); open != nil {
			routeCtx = withHandedOffStep(ctx, a.stepResume(*session, open, WorkflowResumedNote(open.attempt.Path, open.attempt.RunID)))
		}
		for _, route := range routes {
			if handled, err := route(routeCtx, taskID); handled {
				if err != nil {
					return err
				}
				_ = a.store.EndInterruptedAgentSession(ctx, taskID, store.SlotMain)
				a.takeOverOperatorItems(ctx, taskID, session.ExecutionID)
				a.interruptedChanged()
				return nil
			}
		}
	}
	plan := a.planInterruptedResume(ctx, *session)
	if plan.open != nil {
		switch {
		case plan.err != nil:
			// Its step cannot go on: it fails saying why, and Retry
			// starts it again.
			// The agent is then dismissed, as Dismiss does, its step
			// already failed.
			if !plan.open.reopen {
				a.failInterruptedStep(ctx, plan.open, workflowNotResumable(plan.err))
				if err := a.DismissInterruptedAgent(ctx, taskID); err != nil {
					log.Printf("workflow: dismissing the interrupted agent of %s: %v", taskID, err)
				}
			}
			return plan.err
		case fresh:
			return fmt.Errorf("%w: workflow step %s waits on it; retry the step to start it afresh", ErrAgentNotResumable, plan.open.attempt.Path)
		}
	}
	opt, err := plan.startOptions(fresh)
	if err != nil {
		return err
	}
	return a.startInterrupted(ctx, taskID, session, plan, opt)
}

// ResumeInterruptedAgentOnAccount resumes an interrupted Claude Code
// agent's conversation on another Claude account (AccountSwitcher's move,
// for an agent that is not running); an empty account resumes it as
// ResumeInterruptedAgent does. A handed-off agent keeps its handoff's
// account.
func (a *agentService) ResumeInterruptedAgentOnAccount(ctx context.Context, taskID, account string) error {
	if account == "" {
		return a.ResumeInterruptedAgent(ctx, taskID, false)
	}
	session, err := a.store.GetInterruptedAgentSession(ctx, taskID)
	if err != nil {
		return err
	}
	if handedOff := a.handedOffAgents(); handedOff != nil {
		if main, ok, err := handedOff.HandedOffFrom(ctx, taskID); err != nil || ok {
			return fmt.Errorf("%w: this agent was handed off from %s; it keeps the account its handoff gave it", ErrAgentNotResumable, main)
		}
	}
	if IsReeveTask(ctx, a.store, taskID) {
		return fmt.Errorf("%w: the Reeve keeps its own account", ErrAgentNotResumable)
	}
	plan := a.planInterruptedResume(ctx, *session)
	if plan.err != nil {
		return plan.err
	}
	opt, err := plan.startOptions(false)
	if err != nil {
		return err
	}
	opt.ResumeAccount = account
	check := opt
	if err := a.prepareTaskResume(ctx, taskID, &check); err != nil {
		return fmt.Errorf("%w: %w", ErrAgentNotResumable, err)
	}
	return a.startInterrupted(ctx, taskID, session, plan, opt)
}

// startInterrupted starts an interrupted agent again with opt, in its
// slot, on its open workflow step when it has one.
func (a *agentService) startInterrupted(ctx context.Context, taskID string, session *store.AgentSession, plan interruptedResume, opt AgentSpawnOptions) error {
	opt.Start = StartInterrupted
	// The repository's own resources are worked out again by the spawn.
	chosen, _ := a.store.ListChosenExecutionResources(ctx, plan.executionID)
	opt.Resources = a.resolveResources(ctx, chosen)
	// The new agent replaces the interrupted one in the task's slot.
	if plan.open != nil {
		if err := a.resumeInterruptedStep(ctx, taskID, opt, plan.open); err != nil {
			return err
		}
	} else if err := a.SpawnAgent(ctx, taskID, 0, 0, opt); err != nil {
		return err
	}
	a.takeOverOperatorItems(ctx, taskID, session.ExecutionID)
	a.interruptedChanged()
	return nil
}

func (a *agentService) ResumeAllInterruptedAgents(ctx context.Context) []InterruptedResult {
	list, err := a.ListInterruptedAgents(ctx)
	if err != nil {
		return []InterruptedResult{{Err: err}}
	}
	results := make([]InterruptedResult, 0, len(list))
	for _, agent := range list {
		if !agent.Resumable {
			continue
		}
		results = append(results, InterruptedResult{TaskID: agent.TaskID, Err: a.ResumeInterruptedAgent(ctx, agent.TaskID, false)})
	}
	return results
}

func (a *agentService) DismissInterruptedAgent(ctx context.Context, taskID string) error {
	session, err := a.store.GetInterruptedAgentSession(ctx, taskID)
	if err != nil {
		return err
	}
	open := a.interruptedAttemptOf(ctx, *session)
	if err := a.store.EndInterruptedAgentSession(ctx, taskID, store.SlotMain); err != nil {
		return err
	}
	a.failInterruptedStep(ctx, open, workflowDismissedReason)
	if session.ExecutionID != "" {
		// codeeval-ignore lost-errors/log-and-continue: the agent is dismissed; a run not marked only stays listed as interrupted in session history
		if err := a.store.DismissConversationRuns(ctx, session.ExecutionID); err != nil {
			log.Printf("session history: marking the runs of %s dismissed: %v", session.ExecutionID, err)
		}
		a.endEngramSession(ctx, session.ExecutionID)
		a.endOperatorItems(ctx, session.ExecutionID)
	}
	a.interruptedChanged()
	return nil
}

// interruptedResume is how an interrupted agent would start again: the
// options, or why it cannot.
type interruptedResume struct {
	opt         AgentSpawnOptions
	workingDir  string
	executionID string
	resources   []string
	err         error
	canStartNew bool
	// open is the workflow step attempt its resume continues, nil for none.
	open *interruptedAttempt
}

// startOptions are the options the agent starts again with: resuming its
// conversation, told it was interrupted, or with fresh a new conversation,
// whether or not the old one could be resumed. The error says why it
// cannot start.
func (p interruptedResume) startOptions(fresh bool) (AgentSpawnOptions, error) {
	opt := p.opt
	switch {
	case !fresh && p.err == nil:
		opt.Prompt = InterruptedNote
	case !fresh:
		return opt, p.err
	case p.canStartNew || p.err == nil:
		opt.SessionPolicy, opt.ResumeSessionID, opt.ResumeWorkingDir = "", "", ""
		opt.EngramSession = ""
	default:
		return opt, fmt.Errorf("%w: %s", ErrAgentNotResumable, reasonOf(p.err))
	}
	return opt, nil
}

func (a *agentService) planInterruptedResume(ctx context.Context, s store.AgentSession) interruptedResume {
	var plan interruptedResume
	sandboxed := s.Sandboxed
	opt, resources, err := a.runSpawnOptions(ctx, s.AgentKind, &sandboxed, s.DockerHostNetwork, s.ExecutionID)
	if err != nil {
		plan.err = err
		return plan
	}
	if s.ExecutionID != "" {
		plan.resources = resources
		plan.executionID = s.ExecutionID
	}
	plan.workingDir = opt.WorkingDir
	if a.trialAgent(ctx, s) {
		plan.err = fmt.Errorf("%w: it was an eval trial's, which ends when its agent is lost", ErrAgentNotResumable)
		return plan
	}
	// A workflow's agent is resumed as the workflow's again, on the step it
	// was on; a swarm starts its agents itself.
	plan.open = a.interruptedAttemptOf(ctx, s)
	a.workflowResumeOptions(s, &opt, plan.open)
	plan.opt = opt
	if owner := swarmOwner(&s); owner != "" {
		plan.err = fmt.Errorf("%w: %s; it starts its agents itself", ErrAgentNotResumable, owner)
		return plan
	}
	task, err := a.store.GetTask(ctx, s.TaskID)
	if err != nil {
		plan.err = fmt.Errorf("%w: its task is gone", ErrAgentNotResumable)
		return plan
	}
	plan.opt.Ephemeral = task.Ephemeral
	if opt.WorkingDir != "" {
		if info, err := os.Stat(opt.WorkingDir); err != nil || !info.IsDir() {
			plan.err = fmt.Errorf("%w: its folder %s is gone", ErrAgentNotResumable, opt.WorkingDir)
			return plan
		}
	}
	if !SupportsTaskResume(s.AgentKind) {
		plan.err = fmt.Errorf("%w: %s cannot resume a conversation", ErrAgentNotResumable, kindOrDefault(s.AgentKind))
		plan.canStartNew = true
		return plan
	}
	resume, err := a.restartConversation(ctx, task, &s)
	if err != nil {
		plan.err = fmt.Errorf("%w: it never reported its conversation, so there is nothing to resume", ErrAgentNotResumable)
		plan.canStartNew = true
		return plan
	}
	plan.opt.SessionPolicy = "resume"
	plan.opt.ResumeSessionID = resume.ID
	plan.opt.ResumeWorkingDir = resume.CWD
	check := plan.opt
	if err := a.prepareTaskResume(ctx, s.TaskID, &check); err != nil {
		plan.err = fmt.Errorf("%w: %v", ErrAgentNotResumable, err)
	}
	return plan
}

// runSpawnOptions is how a run of an agent started, as a spawn would start
// it again: its tool, its folder, its sandbox choice (nil leaves the
// default), its Docker host network, its engram and engram session, and
// the managed hooks someone turned off for it (keepHookOffs). It
// also returns the names of the resources it was given.
func (a *agentService) runSpawnOptions(ctx context.Context, kind string, sandboxed *bool, dockerHostNetwork bool, executionID string) (AgentSpawnOptions, []string, error) {
	opt := AgentSpawnOptions{AgentKind: kind}
	if sandboxed != nil {
		opt.Unsandboxed = !*sandboxed
		opt.DockerHostNetwork = a.keptDockerHostNetwork(dockerHostNetwork, *sandboxed)
		opt.hostNetworkKept = opt.DockerHostNetwork
	}
	var resources []string
	if executionID != "" {
		identity, err := a.store.ExecutionAccount(ctx, executionID)
		if err != nil {
			return opt, nil, err
		}
		opt.AccountIdentity = identity
		if execution, err := a.store.GetExecution(ctx, executionID); err == nil {
			opt.WorkingDir = execution.WorkingDir
		}
		if name, engramSession, err := a.store.ExecutionEngram(ctx, executionID); err == nil && name != "" {
			opt.Engram, opt.EngramSession = name, engramSession
		}
		resources, _ = a.store.ListExecutionResources(ctx, executionID)
		keepHookOffs(ctx, a.store, executionID, &opt)
	}
	return opt, resources, nil
}

func (a *agentService) resolveResources(ctx context.Context, names []string) []Resource {
	a.interruptedMu.Lock()
	resolver := a.resourceResolver
	a.interruptedMu.Unlock()
	if resolver == nil {
		return nil
	}
	var resources []Resource
	// One removed since it was given is left out rather than stopping the
	// resume.
	for _, name := range names {
		if found, err := resolver.Resolve(ctx, []string{name}); err == nil {
			resources = append(resources, found...)
		}
	}
	return resources
}

// reasonOf is an error's text without the sentinel's prefix.
func reasonOf(err error) string {
	text := err.Error()
	prefix := ErrAgentNotResumable.Error() + ": "
	if len(text) > len(prefix) && text[:len(prefix)] == prefix {
		return text[len(prefix):]
	}
	return text
}

func kindOrDefault(kind string) string {
	if kind == "" {
		return "this agent tool"
	}
	return kind
}
