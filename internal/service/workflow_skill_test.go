package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// agent.message with a skill (LEG-752).

const skillWorkflow = `
schema_version: 2
name: tidy
title: Tidy
inputs:
  task: {type: task, required: true}
steps:
 - id: handoff
   title: Hand off
   type: agent.message
   with: {task: "${{ workflow.inputs.task }}", skill: handoff, args: "slice 2 of 5"}
   outputs:
     path: {type: string}
`

type skillFixture struct {
	agent     *bridgedClaudeAgent
	workflows *WorkflowService
	skills    *SkillService
}

func newSkillFixture(t *testing.T) skillFixture {
	t.Helper()
	agent := newSkilledClaudeAgent(t, "TASK-42")
	dir := t.TempDir()
	writeLegatoSkill(t, dir, "handoff", "Hands off.")
	skills := NewSkillService(dir, agent.store)
	return skillFixture{agent, newSkillWorkflows(agent.svc, agent.store, skills), skills}
}

func newSkillWorkflows(svc AgentService, s *store.Store, skills *SkillService) *WorkflowService {
	message := NewAgentMessageExecutor(NewWorkflowAgentRunner(svc, s), s)
	message.SetSkills(svc.(WorkflowSkillAgents), skills)
	return NewWorkflowService(s, []WorkflowExecutor{message})
}

func (f skillFixture) start(yaml string) (*store.WorkflowRunView, error) {
	def, err := workflowengine.Parse("tidy.yaml", []byte(yaml))
	if err != nil {
		f.agent.t.Fatal(err)
	}
	return f.workflows.Start(context.Background(), def, map[string]string{"task": "TASK-42"})
}

func (f skillFixture) mustStart(yaml string) *store.WorkflowRunView {
	f.agent.t.Helper()
	view, err := f.start(yaml)
	if err != nil {
		f.agent.t.Fatal(err)
	}
	return view
}

// step is the run's first step, after a host has looked at its waits.
func (f skillFixture) step(runID string) store.WorkflowStep {
	f.agent.t.Helper()
	if err := f.workflows.CheckAgentWaits(context.Background()); err != nil {
		f.agent.t.Fatal(err)
	}
	view, err := f.agent.store.GetWorkflowRun(context.Background(), runID)
	if err != nil {
		f.agent.t.Fatal(err)
	}
	return view.Steps[0]
}

func (f skillFixture) wantCommand(want string) string {
	f.agent.t.Helper()
	text, _ := f.agent.nextCommand()["text"].(string)
	if !strings.HasPrefix(text, want) {
		f.agent.t.Fatalf("sent %q, want %q", text, want)
	}
	return text
}

// The whole step: an agent in its turn is left to end it, then gets exactly
// the slash command, then the contract, and its completion ends the step.
func TestASkillStepSendsTheExactCommandOnceTheTurnEndsThenItsContract(t *testing.T) {
	t.Parallel()
	f := newSkillFixture(t)
	f.agent.mod(`{"type":"turn_start","turnId":"turn-1"}`)
	view := f.mustStart(skillWorkflow)
	if step := f.step(view.Run.ID); step.Status != "waiting_agent" {
		t.Fatalf("step = %s", step.Status)
	}
	f.agent.noCommand()

	f.agent.mod(`{"type":"turn_complete","turnId":"turn-1"}`)
	f.step(view.Run.ID)
	if got := f.wantCommand("/legato-skills:handoff"); got != "/legato-skills:handoff slice 2 of 5" {
		t.Fatalf("command = %q", got)
	}
	attempt := view.Attempts[0].ID
	if contract := f.wantCommand("[legato workflow] "); !strings.Contains(contract, "--step handoff --attempt "+attempt) || !strings.Contains(contract, "path (string)") {
		t.Fatalf("contract = %q", contract)
	}

	// Sent once, whoever looks again.
	f.step(view.Run.ID)
	f.agent.noCommand()

	done, err := f.workflows.Complete(context.Background(), view.Run.ID, "handoff", attempt, map[string]string{"path": "/tmp/handoff.md"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if done.Run.Status != "succeeded" || waitOutputs(t, done, "handoff")["path"] != "/tmp/handoff.md" {
		t.Fatalf("run = %s, outputs = %s", done.Run.Status, done.Steps[0].OutputsJSON)
	}
}

// A restart between the step's start and the turn's end loses nothing.
func TestASkillWaitingForATurnIsSentByAnotherHost(t *testing.T) {
	t.Parallel()
	f := newSkillFixture(t)
	f.agent.mod(`{"type":"turn_start","turnId":"turn-1"}`)
	view := f.mustStart(skillWorkflow)

	f.workflows = newSkillWorkflows(f.agent.svc, f.agent.store, f.skills)
	f.agent.mod(`{"type":"turn_complete","turnId":"turn-1"}`)
	f.step(view.Run.ID)

	f.wantCommand("/legato-skills:handoff slice 2 of 5")
}

// A Finished from the turn before the skill is not the skill's.
func TestASkillStepThatWaitsForFinishedCountsOnlyWhatComesAfterTheSkill(t *testing.T) {
	t.Parallel()
	f := newSkillFixture(t)
	f.agent.mod(`{"type":"turn_start","turnId":"turn-1"}`)
	view := f.mustStart(strings.Replace(skillWorkflow, "   outputs:\n     path: {type: string}\n", "   wait_for: [finished]\n", 1))
	reportStage(t, f.agent.store, "TASK-42", store.WorkStageFinished, "the turn before")
	f.agent.mod(`{"type":"turn_complete","turnId":"turn-1"}`)

	if step := f.step(view.Run.ID); step.Status != "waiting_agent" {
		t.Fatalf("step = %s after a Finished from before the skill", step.Status)
	}
	f.wantCommand("/legato-skills:handoff")
	if step := f.step(view.Run.ID); step.Status != "waiting_agent" {
		t.Fatalf("step = %s once the skill was sent", step.Status)
	}
	reportStage(t, f.agent.store, "TASK-42", store.WorkStageFinished, "handed off")
	if step := f.step(view.Run.ID); step.Status != "succeeded" {
		t.Fatalf("step = %s after the skill's Finished", step.Status)
	}
}

// With wait_for: [none] the step ends once the command is sent, not before.
func TestASkillStepThatWaitsForNothingEndsOnceTheCommandIsSent(t *testing.T) {
	t.Parallel()
	f := newSkillFixture(t)
	f.agent.mod(`{"type":"turn_start","turnId":"turn-1"}`)
	view := f.mustStart(strings.Replace(skillWorkflow, "   outputs:\n     path: {type: string}\n", "   wait_for: [none]\n", 1))
	if step := f.step(view.Run.ID); step.Status != "waiting_agent" {
		t.Fatalf("step = %s before the turn ended", step.Status)
	}
	f.agent.mod(`{"type":"turn_complete","turnId":"turn-1"}`)

	if step := f.step(view.Run.ID); step.Status != "succeeded" {
		t.Fatalf("step = %s", step.Status)
	}
	f.wantCommand("/legato-skills:handoff slice 2 of 5")
	f.agent.noCommand()
}

// The agent has the skills it started with: one it lacks fails the step.
func TestASkillTheAgentLacksFailsTheStep(t *testing.T) {
	t.Parallel()
	f := newSkillFixture(t)
	writeLegatoSkill(t, f.skills.Dir(), "tdd", "Tests first.")

	view := f.mustStart(strings.Replace(skillWorkflow, "skill: handoff", "skill: tdd", 1))

	if step := f.step(view.Run.ID); step.Status != "failed" || !strings.Contains(step.Error, `"tdd"`) {
		t.Fatalf("step = %s: %s", step.Status, step.Error)
	}
	f.agent.noCommand()
}

// A run is refused when a skill it names is not there, off or unusable.
func TestARunIsRefusedForASkillAgentsAreNotGiven(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		skill, want string
		prepare     func(f skillFixture) error
	}{
		"no such skill": {"gone", "gone", func(skillFixture) error { return nil }},
		"switched off": {"handoff", "off", func(f skillFixture) error {
			return f.skills.SetEnabled(context.Background(), "handoff", false)
		}},
		"named by an input": {`"${{ workflow.inputs.skill }}"`, "gone", func(skillFixture) error { return nil }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSkillFixture(t)
			if err := c.prepare(f); err != nil {
				t.Fatal(err)
			}
			yaml := strings.Replace(skillWorkflow, "skill: handoff", "skill: "+c.skill, 1)
			yaml = strings.Replace(yaml, "steps:", "  skill: {type: string, default: gone}\nsteps:", 1)

			_, err := f.start(yaml)

			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "handoff") {
				t.Fatalf("err = %v, want one naming the step and %q", err, c.want)
			}
		})
	}
}

// Several hosts may look at once, and a claim of one that stopped goes
// stale: one sends at a time.
func TestOneHostSendsASkillAtATime(t *testing.T) {
	t.Parallel()
	f := newSkillFixture(t)
	f.agent.mod(`{"type":"turn_start","turnId":"turn-1"}`)
	attempt := f.mustStart(skillWorkflow).Attempts[0].ID
	ctx, now := context.Background(), time.Now()
	claim := func(at time.Time) bool {
		ok, err := f.agent.store.ClaimWorkflowSkillSend(ctx, attempt, at, skillClaimStale)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !claim(now) || claim(now.Add(time.Second)) {
		t.Fatal("two hosts may send at once")
	}
	if !claim(now.Add(2 * skillClaimStale)) {
		t.Fatal("a claim never goes stale")
	}
	if err := f.agent.store.MarkWorkflowSkillSent(ctx, attempt, now); err != nil {
		t.Fatal(err)
	}
	if claim(now.Add(10 * skillClaimStale)) {
		t.Fatal("a sent skill may be sent again")
	}
}

// Codex takes no skills: the step fails at once, naming the tool.
func TestASkillStepOnACodexAgentFails(t *testing.T) {
	t.Parallel()
	session := &skilledChimera{status: "idle"}
	svc := newSkilledAgent(t, "codex", session)
	s := svc.(*agentService).store
	dir := t.TempDir()
	writeLegatoSkill(t, dir, "handoff", "Hands off.")
	def, err := workflowengine.Parse("tidy.yaml", []byte(skillWorkflow))
	if err != nil {
		t.Fatal(err)
	}

	view, err := newSkillWorkflows(svc, s, NewSkillService(dir, s)).Start(context.Background(), def, map[string]string{"task": "TASK-7"})

	if err != nil {
		t.Fatal(err)
	}
	if step := view.Steps[0]; step.Status != "failed" || !strings.Contains(step.Error, "codex") || len(session.messages) != 0 {
		t.Fatalf("step = %s: %s, messages = %q", step.Status, step.Error, session.messages)
	}
}

// A skill step and an agent.compact step are two steps that know nothing of
// each other: back to back, whatever the first waits for, the agent is
// compacted once it has stopped after the skill.
func TestACompactionStepAfterASkillStepRunsOnceTheAgentStops(t *testing.T) {
	t.Parallel()
	for name, waits := range map[string]string{
		"the skill's step completed in its turn": "   outputs:\n     path: {type: string}\n",
		"the skill's step waiting for nothing":   "   wait_for: [none]\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSkillFixture(t)
			ctx := context.Background()
			message := NewAgentMessageExecutor(NewWorkflowAgentRunner(f.agent.svc, f.agent.store), f.agent.store)
			message.SetSkills(f.agent.svc.(WorkflowSkillAgents), f.skills)
			f.workflows = NewWorkflowService(f.agent.store, []WorkflowExecutor{message, NewAgentCompactExecutor(f.agent.svc.(AgentCompactor))})
			view := f.mustStart(strings.Replace(skillWorkflow, "   outputs:\n     path: {type: string}\n", waits, 1) + ` - id: compact
   title: Compact
   type: agent.compact
   with: {task: "${{ workflow.inputs.task }}"}
`)
			f.step(view.Run.ID)
			f.wantCommand("/legato-skills:handoff")
			completes := strings.Contains(waits, "outputs")
			if completes {
				f.wantCommand("[legato workflow] ")
				f.agent.mod(`{"type":"turn_start","turnId":"turn-1"}`)
				if _, err := f.workflows.Complete(ctx, view.Run.ID, "handoff", view.Attempts[0].ID, map[string]string{"path": "/tmp/handoff.md"}, nil); err != nil {
					t.Fatal(err)
				}
			}
			check := func() {
				t.Helper()
				if err := f.workflows.CheckCompactions(ctx); err != nil {
					t.Fatal(err)
				}
			}
			// The skill's turn may not have started yet, and then runs.
			check()
			f.agent.noCommand()
			if !completes {
				f.agent.mod(`{"type":"turn_start","turnId":"turn-1"}`)
			}
			check()
			f.agent.noCommand()

			f.agent.mod(`{"type":"turn_complete","turnId":"turn-1"}`)
			check()
			if command := f.agent.nextCommand(); command["type"] != "compact" {
				t.Fatalf("command = %v, want the compaction", command)
			}
			f.workflows.ObserveCompaction(ctx, WatchedAgent{TaskID: "TASK-42", Slot: store.SlotMain},
				chimera.EventEnvelope{Type: "compaction_finished", Data: []byte(`{"tokensBefore":114578,"tokensAfter":96307}`)})
			done, err := f.agent.store.GetWorkflowRun(ctx, view.Run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if done.Run.Status != "succeeded" {
				t.Fatalf("run = %s", done.Run.Status)
			}
		})
	}
}
