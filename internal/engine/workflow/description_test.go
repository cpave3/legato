package workflow_test

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

const describedStep = `steps:
  - id: note
    title: Note
    type: task.note
    with: {task: "${{ workflow.inputs.task }}", body: hi}
`

func descriptionWarnings(t *testing.T, data string) []workflow.Diagnostic {
	t.Helper()
	definition, diagnostics := workflow.Check("x.workflow.yaml", []byte(data))
	if definition == nil {
		t.Fatalf("Check refused the file: %v", diagnostics)
	}
	return workflow.DescriptionDiagnostics([]byte(data), definition)
}

func TestDescriptionDiagnosticsWarnOfAWorkflowWithNoDescription(t *testing.T) {
	t.Parallel()
	got := descriptionWarnings(t, checkBase+describedStep)
	if len(got) != 1 || got[0].Severity != workflow.SeverityWarning || got[0].Line != 3 {
		t.Fatalf("warnings = %+v, want one warning at the title", got)
	}
	if !strings.Contains(got[0].Message, "no description") {
		t.Fatalf("message = %q", got[0].Message)
	}
}

func TestDescriptionDiagnosticsWarnOfADescriptionThatOnlyRepeatsTheTitle(t *testing.T) {
	t.Parallel()
	for _, description := range []string{"Check", "check.", "  CHECK  "} {
		got := descriptionWarnings(t, checkBase+"description: \""+description+"\"\n"+describedStep)
		if len(got) != 1 || got[0].Severity != workflow.SeverityWarning || got[0].Line != 6 {
			t.Fatalf("description %q: warnings = %+v, want one at the description", description, got)
		}
		if !strings.Contains(got[0].Message, "repeats the title") {
			t.Fatalf("message = %q", got[0].Message)
		}
	}
}

func TestDescriptionDiagnosticsTakeADescriptionThatSaysWhenToUseTheWorkflow(t *testing.T) {
	t.Parallel()
	got := descriptionWarnings(t, checkBase+"description: When a task needs a check, note it on the task. Needs the task.\n"+describedStep)
	if len(got) != 0 {
		t.Fatalf("warnings = %+v, want none", got)
	}
}

func TestEveryBuiltInAndTemplateHasAUsefulDescription(t *testing.T) {
	t.Parallel()
	for _, definition := range []*workflow.Definition{workflow.BuiltInReviewLoop()} {
		if problem := workflow.DescriptionProblem(definition); problem != "" {
			t.Errorf("%s: %s", definition.Name, problem)
		}
	}
	for _, example := range workflow.Examples() {
		definition, err := workflow.Parse(example.Name, example.YAML)
		if err != nil {
			t.Fatal(err)
		}
		if problem := workflow.DescriptionProblem(definition); problem != "" {
			t.Errorf("%s: %s", definition.Name, problem)
		}
	}
}

func TestMatchesFindsEveryWordInTheNameTitleDescriptionOrTags(t *testing.T) {
	t.Parallel()
	definition := &workflow.Definition{
		Name: "review-pr-passes", Title: "Review in passes",
		Description: "When a pull request needs reviewing, post reviews in passes until approved.",
		Tags:        []string{"reviews"},
	}
	for query, want := range map[string]bool{
		"":                true,
		"review pr":       true,
		"Reviews a PR":    true,
		"approved":        true,
		"pull request":    true,
		"reviews":         true,
		"triage":          false,
		"review triage":   false,
		"  REVIEW   pr  ": true,
	} {
		if got := workflow.Matches(definition, query); got != want {
			t.Errorf("Matches(%q) = %v, want %v", query, got, want)
		}
	}
}
