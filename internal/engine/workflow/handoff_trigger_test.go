package workflow_test

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

const handoffFile = `
schema_version: VERSION
name: NAME
title: Handed-off work
inputs:
  task: {type: task, required: true}
  repo: {type: string}
on:
  handoff:
TRIGGER
steps:
  - id: note
    title: Note
    type: task.note
    with:
      task: ${{ workflow.inputs.task }}
      body: hi
`

func handoffDefinition(version, name, trigger string) string {
	return strings.NewReplacer("VERSION", version, "NAME", name, "TRIGGER\n", trigger).Replace(handoffFile)
}

func TestAHandoffTrigger(t *testing.T) {
	t.Parallel()
	definition, err := workflow.Parse("a.yaml", []byte(handoffDefinition("2", "build", "    default: true\n    purposes: [make-change]\n    inputs:\n      task: ${{ event.task }}\n      repo: ${{ event.repo }}\n")))
	if err != nil {
		t.Fatal(err)
	}
	trigger := definition.On.Handoff
	if trigger == nil || !trigger.Default || !trigger.Accepts("make-change") || trigger.Accepts("find-out") {
		t.Fatalf("trigger = %+v", trigger)
	}
	if list := definition.On.List(); len(list) != 1 || list[0].Kind != workflow.TriggerHandoff {
		t.Fatalf("triggers = %+v", list)
	}
	if got := trigger.InputsRead(); strings.Join(got, ",") != "repo,task" {
		t.Fatalf("inputs read = %v", got)
	}
	any, err := workflow.Parse("a.yaml", []byte(handoffDefinition("2", "build", "    inputs: {task: \"${{ event.task }}\"}\n")))
	if err != nil {
		t.Fatal(err)
	}
	if !any.On.Handoff.Accepts("find-out") || !any.On.Handoff.Accepts("make-change") {
		t.Fatal("a trigger with no purposes takes every handoff")
	}
}

func TestAHandoffTriggerIsCheckedWhenItLoads(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ version, trigger, want string }{
		"version 1":           {"1", "    inputs: {task: \"${{ event.task }}\"}\n", "schema_version 2"},
		"unknown purpose":     {"2", "    purposes: [fix-it]\n    inputs: {task: \"${{ event.task }}\"}\n", "fix-it"},
		"purpose twice":       {"2", "    purposes: [find-out, find-out]\n    inputs: {task: \"${{ event.task }}\"}\n", "twice"},
		"undeclared input":    {"2", "    inputs: {task: \"${{ event.task }}\", nope: x}\n", "not declared"},
		"unknown event field": {"2", "    inputs: {task: \"${{ event.card }}\"}\n", "event.card"},
		"another root":        {"2", "    inputs: {task: \"${{ workflow.inputs.task }}\"}\n", "event"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := workflow.Parse("a.yaml", []byte(handoffDefinition(tc.version, "build", tc.trigger)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
	// The nested fields of review and main may be read.
	if _, err := workflow.Parse("a.yaml", []byte(handoffDefinition("2", "build", "    inputs: {task: \"${{ event.task }}\", repo: \"${{ event.main.name }} ${{ event.review.enabled }}\"}\n"))); err != nil {
		t.Fatal(err)
	}
}

func parsed(t *testing.T, name, trigger string) *workflow.Definition {
	t.Helper()
	definition, err := workflow.Parse(name+".yaml", []byte(handoffDefinition("2", name, trigger)))
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

func TestOnlyOneHandoffWorkflowIsTheDefault(t *testing.T) {
	t.Parallel()
	plain := parsed(t, "plain", "    inputs: {task: \"${{ event.task }}\"}\n")
	first := parsed(t, "first", "    default: true\n    inputs: {task: \"${{ event.task }}\"}\n")
	second := parsed(t, "second", "    default: true\n    inputs: {task: \"${{ event.task }}\"}\n")
	none, err := workflow.Parse("n.yaml", []byte("schema_version: 2\nname: none\ntitle: None\nsteps:\n  - {id: a, title: A, type: task.note, with: {task: x, body: y}}\n"))
	if err != nil {
		t.Fatal(err)
	}

	set := workflow.HandoffWorkflows([]*workflow.Definition{plain, none, first})
	if len(set.Workflows) != 2 || set.Workflows[0].Name != "first" || set.Workflows[1].Name != "plain" || set.Default == nil || set.Default.Name != "first" || len(set.Warnings) != 0 {
		t.Fatalf("set = %+v", set)
	}

	set = workflow.HandoffWorkflows([]*workflow.Definition{second, plain, first})
	if set.Default != nil || len(set.Warnings) != 1 || !strings.Contains(set.Warnings[0], "first, second") {
		t.Fatalf("two defaults: %+v", set)
	}

	if set := workflow.HandoffWorkflows(nil); len(set.Workflows) != 0 || set.Default != nil {
		t.Fatalf("none: %+v", set)
	}
}

func TestValidatingWarnsOfASecondDefaultHandoffWorkflow(t *testing.T) {
	t.Parallel()
	data := []byte(handoffDefinition("2", "second", "    default: true\n    inputs: {task: \"${{ event.task }}\"}\n"))
	definition, diagnostics := workflow.Check("second.yaml", data)
	if definition == nil {
		t.Fatalf("diagnostics = %+v", diagnostics)
	}
	first := parsed(t, "first", "    default: true\n    inputs: {task: \"${{ event.task }}\"}\n")
	got := workflow.HandoffDefaultDiagnostics(data, definition, []*workflow.Definition{first, definition})
	if len(got) != 1 || got[0].Severity != workflow.SeverityWarning || !strings.Contains(got[0].Message, "first") || got[0].Line == 0 {
		t.Fatalf("diagnostics = %+v", got)
	}
	if got := workflow.HandoffDefaultDiagnostics(data, definition, []*workflow.Definition{definition}); len(got) != 0 {
		t.Fatalf("alone: %+v", got)
	}
}
