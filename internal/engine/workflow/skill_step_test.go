package workflow_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

// agent.message with a skill (LEG-752): a managed skill run on an agent as
// the operator would.

const skillBase = "  - {id: build, title: B, type: agent.run, with: {prompt: hi, keep: true}}\n"

func skillStep(with string) string {
	return "  - {id: handoff, title: H, type: agent.message, with: {agent: {from: build}, " + with + "}}\n"
}

func TestAMessageTakesASkillWithArguments(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ with, refused string }{
		"a skill":               {`skill: handoff`, ""},
		"with arguments":        {`skill: handoff, args: "slice ${{ steps.build.outputs.task }}"`, ""},
		"named by an input":     {`skill: "${{ workflow.inputs.task }}"`, ""},
		"with a prompt":         {`skill: handoff, prompt: hi`, "not both"},
		"with a macro":          {`skill: handoff, macro: Review`, "not both"},
		"arguments of no skill": {`prompt: hi, args: more`, "args"},
		"a command's name":      {`skill: /handoff`, "with skill must be a skill's name"},
		"a plugin's name":       {`skill: "legato-skills:handoff"`, "with skill must be a skill's name"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := workflow.Parse("s.yaml", agentStepsFile(skillBase+skillStep(c.with)))
			if c.refused == "" && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)) {
				t.Fatalf("err = %v, want one naming %q", err, c.refused)
			}
		})
	}
}

// A skill step waits for the agent to complete it, so a step after it (a
// compaction) never starts before the skill has run.
func TestASkillStepWaitsForCompleteByDefault(t *testing.T) {
	t.Parallel()
	d, err := workflow.Parse("s.yaml", agentStepsFile(skillBase+skillStep("skill: handoff")))
	if err != nil {
		t.Fatal(err)
	}
	if got := workflow.EffectiveWaitFor(d.Steps[1]); !slices.Equal(got, []string{"complete"}) {
		t.Fatalf("waits for %v", got)
	}
}

func TestASkillThatIsNotThereIsAnErrorWhereItIsNamed(t *testing.T) {
	t.Parallel()
	data := agentStepsFile(skillBase + skillStep("skill: handoff") + `  - id: each
    title: E
    loop: {over: "${{ steps.build.outputs.prs }}", max: 3}
    steps:
      - {id: again, title: A, type: agent.message, with: {agent: {from: build}, skill: gone}}
      - {id: later, title: L, type: agent.message, with: {agent: {from: build}, skill: "${{ loop.item.name }}"}}
`)
	d, problems := workflow.Check("s.yaml", data)
	if d == nil {
		t.Fatal(problems)
	}
	got := workflow.SkillDiagnostics(data, d, func(name string) string {
		if name == "gone" {
			return `no skill named "gone"`
		}
		return ""
	})
	if len(got) != 1 || got[0].Path != "steps[2].steps[0].with.skill" || got[0].Severity != workflow.SeverityError || !strings.Contains(got[0].Message, `"gone"`) || got[0].Line == 0 {
		t.Fatalf("diagnostics = %+v", got)
	}
}
