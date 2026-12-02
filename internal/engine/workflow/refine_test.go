package workflow_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

func TestTheBuiltInRefineIsAV2WorkflowOfTheRefineSteps(t *testing.T) {
	d := workflow.BuiltInRefine()
	if d.Name != workflow.RefineWorkflowName || d.SchemaVersion != workflow.SchemaVersion2 || !strings.HasPrefix(d.Source, "builtin:") {
		t.Fatalf("definition = %s v%d from %s", d.Name, d.SchemaVersion, d.Source)
	}
	var types []string
	for _, step := range d.Steps {
		types = append(types, step.Type)
		for _, inner := range step.Steps {
			types = append(types, inner.Type)
		}
	}
	if got := strings.Join(types, ","); got != "refine.open,refine.draft,,refine.critique,refine.answer,gate,refine.close" {
		t.Fatalf("steps = %s", got)
	}
	for _, name := range []string{"outcome", "rounds", "artifact", "findings", "open_findings", "log_path", "paraphrase"} {
		if _, ok := d.Outputs[name]; !ok {
			t.Fatalf("no output %q", name)
		}
	}
	// The EGM template is on by default, and the questions lens alone.
	if got := d.Inputs["template"].Default; got != workflow.RefineTemplateEGM {
		t.Fatalf("template defaults to %v", got)
	}
	if got := fmt.Sprint(d.Inputs["lenses"].Default); got != "[questions]" {
		t.Fatalf("lenses default to %v", got)
	}
}

// refine is a built-in's reserved name, as review-loop is: a file may not
// take it, and one that does never replaces it.
func TestRefineIsAReservedName(t *testing.T) {
	if !workflow.ReservedWorkflowName("refine") {
		t.Fatal("refine is not reserved")
	}
	mine := &workflow.Definition{Name: workflow.RefineWorkflowName, Title: "Mine", Source: "/home/me/refine.workflow.yaml"}
	result := workflow.WithBuiltIns(workflow.DiscoveryResult{Definitions: []*workflow.Definition{mine}}, workflow.BuiltInRefine())
	if len(result.Definitions) != 1 || !strings.HasPrefix(result.Definitions[0].Source, "builtin:") {
		t.Fatalf("definitions = %+v", result.Definitions)
	}
}

// The critic's and the author's steps wait for their agent to complete
// them; the others never wait on an agent.
func TestTheRefineAgentStepsWaitForComplete(t *testing.T) {
	for _, stepType := range []string{workflow.RefineDraftStepType, workflow.RefineCritiqueStepType, workflow.RefineAnswerStepType} {
		if got := workflow.EffectiveWaitFor(workflow.Step{Type: stepType}); len(got) != 1 || got[0] != workflow.SignalComplete {
			t.Errorf("%s waits for %v", stepType, got)
		}
	}
	for _, stepType := range []string{workflow.RefineOpenStepType, workflow.RefineCloseStepType} {
		if got := workflow.EffectiveWaitFor(workflow.Step{Type: stepType}); got != nil {
			t.Errorf("%s waits for %v", stepType, got)
		}
	}
}
