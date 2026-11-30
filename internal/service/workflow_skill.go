package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// A skill on an agent (LEG-752): an agent.message step with skill runs one
// of the operator's managed skills on its agent as the operator would. The
// command only runs when it is a message of its own, between turns, so the
// step keeps it (workflow_skill_sends) until a host finds the agent idle,
// then sends it, and after it the step's contract, tagged, in a second
// message. A host that stops between the two and its record sends the
// command again once its claim is stale.

// WorkflowSkillAgents are the agents skill steps run skills on.
type WorkflowSkillAgents interface {
	AgentSkillRunner
	AgentMessageQueuer
}

// WorkflowSkillCatalog says what is wrong with a skill a step names.
type WorkflowSkillCatalog interface {
	// SkillProblem is why agents are not given a skill, "" when they are.
	SkillProblem(ctx context.Context, name string) string
}

// skillClaimStale is how long a claim to send a skill is another host's.
const skillClaimStale = 2 * time.Minute

// SkillSendEvery is how often the skills waiting for their agent's turn to
// end are looked at.
const SkillSendEvery = 5 * time.Second

// SetSkills lets steps run skills (with.skill) on agents, of those catalog
// knows.
func (e *AgentMessageExecutor) SetSkills(agents WorkflowSkillAgents, catalog WorkflowSkillCatalog) {
	e.skillAgents, e.skills = agents, catalog
}

// startSkill keeps the skill a step runs on target, for a host to send.
func (e *AgentMessageExecutor) startSkill(ctx context.Context, step ResolvedWorkflowStep, target *WorkflowStepAgent, skill string) (WorkflowExecutionResult, error) {
	args, err := workflowString(step.With, "args", false)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	if e.skillAgents == nil || e.skills == nil {
		return WorkflowExecutionResult{}, errors.New("skills are not available to workflows here")
	}
	if problem := e.skills.SkillProblem(ctx, skill); problem != "" {
		return WorkflowExecutionResult{}, errors.New(problem)
	}
	send := store.WorkflowSkillSend{AttemptID: step.AttemptID, RunID: step.RunID, Path: step.StepID, Skill: skill, Args: args, Contract: messageContract(step, e.binaryPath)}
	if err := e.store.AddWorkflowSkillSend(ctx, send); err != nil {
		return WorkflowExecutionResult{}, err
	}
	return WorkflowExecutionResult{Status: "waiting_agent", AgentSession: target.Session, TaskID: target.TaskID}, nil
}

// awaitSkill sends the skill a step keeps once its agent is idle. One whose
// agent ended first fails the step.
func (s *WorkflowService) awaitSkill(ctx context.Context, step store.WorkflowStep, attempt store.WorkflowStepAttempt, send store.WorkflowSkillSend, live *store.AgentSession, ended bool) error {
	if live == nil {
		if !ended {
			return nil
		}
		return s.failWaited(ctx, step, attempt, fmt.Errorf("the agent ended before it ran the skill %s", send.Skill))
	}
	sent, err := s.sendSkill(ctx, step, attempt, send, AgentSlotKey(live.TaskID, live.Slot))
	if err != nil || !sent || !slices.Contains(waitSignals(step), workflowengine.SignalNone) {
		return err
	}
	return s.resolveAgentWait(ctx, step, attempt, workflowengine.SignalNone)
}

// sendSkill sends a skill to an agent, and says whether it has: not while
// the agent works, or another host sends it. One the agent refuses fails
// the step; an error is Legato's own, and the skill is tried again.
func (s *WorkflowService) sendSkill(ctx context.Context, step store.WorkflowStep, attempt store.WorkflowStepAttempt, send store.WorkflowSkillSend, agentID string) (bool, error) {
	executor, ok := s.executors["agent.message"].(*AgentMessageExecutor)
	if !ok || executor.skillAgents == nil {
		return false, nil
	}
	claimed, err := s.store.ClaimWorkflowSkillSend(ctx, send.AttemptID, time.Now(), skillClaimStale)
	if err != nil || !claimed {
		return false, err
	}
	err = executor.deliverSkill(ctx, send, agentID)
	switch {
	case errors.Is(err, ErrAgentWorking):
		return false, s.store.ReleaseWorkflowSkillSend(ctx, send.AttemptID)
	case err != nil:
		return false, s.failWaited(ctx, step, attempt, fmt.Errorf("run the skill %s: %w", send.Skill, err))
	}
	return true, s.store.MarkWorkflowSkillSent(ctx, send.AttemptID, time.Now())
}

// deliverSkill sends a skill's command, then its step's contract.
func (e *AgentMessageExecutor) deliverSkill(ctx context.Context, send store.WorkflowSkillSend, agentID string) error {
	if err := e.skillAgents.RunSkill(ctx, agentID, send.Skill, send.Args); err != nil || send.Contract == "" {
		return err
	}
	return e.skillAgents.QueueMessage(ctx, agentID, WorkflowMessageTag+send.Contract)
}

// SendWaitingSkills looks at each skill that waits for its agent's turn to
// end, and sends those whose agent is idle.
func (s *WorkflowService) SendWaitingSkills(ctx context.Context) error {
	sends, err := s.store.ListUnsentWorkflowSkills(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, send := range sends {
		if err := s.checkAgentWaitAt(ctx, send.RunID, send.Path); err != nil {
			errs = append(errs, fmt.Errorf("run %s step %s: %w", send.RunID, send.Path, err))
		}
	}
	return errors.Join(errs...)
}

// startSkillSends looks at the waiting skills every SkillSendEvery, until
// ctx ends.
func (s *WorkflowService) startSkillSends(ctx context.Context) {
	ticker := time.NewTicker(SkillSendEvery)
	context.AfterFunc(ctx, ticker.Stop)
	go s.sendSkillsAt(ctx, ticker.C)
}

func (s *WorkflowService) sendSkillsAt(ctx context.Context, ticks <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		}
		if err := s.SendWaitingSkills(ctx); err != nil && ctx.Err() == nil {
			log.Printf("workflows: skills: %v", err)
		}
	}
}

// checkSkills refuses a run whose steps (a loop's body included) name a
// skill agents are not given. One only a later step's outputs name is
// checked when its step runs.
func (s *WorkflowService) checkSkills(ctx context.Context, steps []workflowengine.Step, inputs map[string]any) error {
	executor, ok := s.executors["agent.message"].(*AgentMessageExecutor)
	if !ok || executor.skills == nil {
		return nil
	}
	for _, step := range steps {
		if err := s.checkSkills(ctx, step.Steps, inputs); err != nil {
			return err
		}
		name := workflowengine.SkillOf(step)
		if name == "" {
			continue
		}
		resolved, err := workflowengine.ResolveFromInputs(name, inputs)
		if err != nil {
			continue
		}
		text, _ := resolved.(string)
		if problem := executor.skills.SkillProblem(ctx, strings.TrimSpace(text)); problem != "" {
			return fmt.Errorf("step %q: %s", step.ID, problem)
		}
	}
	return nil
}
