package service

import (
	"reflect"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

func fitDefinition(name string, inputs map[string]workflow.Input, page *workflow.Page) *workflow.Definition {
	return &workflow.Definition{SchemaVersion: 2, Name: name, Title: name, Inputs: inputs, Page: page}
}

var prValues = []PageValue{
	{Name: "repo", Type: "string", Value: "cpave3/legato"},
	{Name: "pr_number", Type: "integer", Value: "567"},
	{Name: "task", Type: "task", Value: "LEG-792"},
	{Name: "repository", Type: "repository", Value: "Legato"},
}

func TestAPageFillsInputsByNameAndTaskAndRepositoryByType(t *testing.T) {
	t.Parallel()
	review := fitDefinition("review-pr", map[string]workflow.Input{
		"repo":      {Type: "string", Required: true},
		"pr_number": {Type: "integer", Required: true},
	}, nil)
	got, ok := FitWorkflow(review, "github.pr", prValues)
	if !ok || got.Fit != PageFitReady || !reflect.DeepEqual(got.Fills, []PageFill{{Input: "pr_number", Value: "567"}, {Input: "repo", Value: "cpave3/legato"}}) || len(got.Asks) != 0 {
		t.Fatalf("review-pr: %+v", got)
	}

	// card and checkout are filled by their types, whatever their names.
	triage := fitDefinition("triage", map[string]workflow.Input{
		"card":     {Type: "task", Required: true},
		"checkout": {Type: "repository", Required: true},
	}, nil)
	got, _ = FitWorkflow(triage, "github.pr", prValues)
	if got.Fit != PageFitReady || !reflect.DeepEqual(got.Fills, []PageFill{{Input: "card", Value: "LEG-792"}, {Input: "checkout", Value: "Legato"}}) {
		t.Fatalf("triage: %+v", got)
	}
}

func TestAWorkflowThatStillAsksNeedsMoreInput(t *testing.T) {
	t.Parallel()
	notes := fitDefinition("release-notes", map[string]workflow.Input{
		"repo":  {Type: "string", Required: true},
		"since": {Type: "string", Required: true},
		"draft": {Type: "boolean", Default: true},
	}, nil)
	got, _ := FitWorkflow(notes, "github.repo", prValues[:1])
	if got.Fit != PageFitNeeds || !reflect.DeepEqual(got.Asks, []string{"since"}) {
		t.Fatalf("release-notes: %+v", got)
	}
	// A required input with a default asks nothing.
	loop := fitDefinition("loop", map[string]workflow.Input{"repo": {Type: "string", Required: true}, "pr_number": {Type: "integer", Required: true, Default: 0}}, nil)
	if got, _ := FitWorkflow(loop, "github.repo", prValues[:1]); got.Fit != PageFitReady {
		t.Fatalf("loop: %+v", got)
	}
}

func TestATypeThatDoesNotFitIsNotFilled(t *testing.T) {
	t.Parallel()
	// An integer is a string's value, not the other way round.
	odd := fitDefinition("odd", map[string]workflow.Input{
		"repo":      {Type: "integer", Required: true},
		"pr_number": {Type: "string", Required: true},
	}, nil)
	got, _ := FitWorkflow(odd, "github.pr", prValues)
	if !reflect.DeepEqual(got.Fills, []PageFill{{Input: "pr_number", Value: "567"}}) || !reflect.DeepEqual(got.Asks, []string{"repo"}) {
		t.Fatalf("odd: %+v", got)
	}
}

func TestAWorkflowsPageBlockDecidesWhereItIsOffered(t *testing.T) {
	t.Parallel()
	inputs := map[string]workflow.Input{"repo": {Type: "string", Required: true}}
	limited := fitDefinition("loop", inputs, &workflow.Page{Kinds: []string{"github.pr"}})
	if got, ok := FitWorkflow(limited, "github.repo", prValues[:1]); !ok || got.Fit != PageFitOther || len(got.Fills) != 0 {
		t.Fatalf("another kind lists it, filling nothing: %+v %v", got, ok)
	}
	if got, _ := FitWorkflow(limited, "github.pr", prValues); got.Fit != PageFitReady {
		t.Fatalf("its kind fills it: %+v", got)
	}
	if _, ok := FitWorkflow(fitDefinition("handoff", inputs, &workflow.Page{Off: true}), "github.pr", prValues); ok {
		t.Fatal("off: offered")
	}
}

func TestAPendingTaskIsFilledAsPending(t *testing.T) {
	t.Parallel()
	values := []PageValue{{Name: "ticket", Type: "string", Value: "AG-1"}, {Name: "task", Type: "task", Value: "AG-1", Pending: true}}
	learn := fitDefinition("learn", map[string]workflow.Input{"task": {Type: "task", Required: true}}, nil)
	got, _ := FitWorkflow(learn, "jira.issue", values)
	if got.Fit != PageFitReady || !reflect.DeepEqual(got.Fills, []PageFill{{Input: "task", Value: "AG-1", Pending: true}}) {
		t.Fatalf("learn: %+v", got)
	}
}
