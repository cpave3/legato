package workflow_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

func hooksOffFile(top, with string) []byte {
	return []byte("schema_version: 2\nname: offs\ntitle: Offs\n" + top +
		"inputs:\n  off: {type: json, default: []}\n" +
		"steps:\n  - id: build\n    title: Build\n    type: agent.run\n    with:\n      prompt: Build it\n" + with +
		"    outputs:\n      summary: {type: string}\n")
}

func TestAWorkflowTurnsManagedHooksOffPerStepAndForItself(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		top, with string
		workflow  []string
		step      any
	}{
		"neither": {},
		"names":   {"managed_hooks: {off: [lint]}\n", "      hooks_off: [codeeval, lint]\n", []string{"lint"}, []any{"codeeval", "lint"}},
		"all":     {"managed_hooks: {off: all}\n", "      hooks_off: all\n", []string{"all"}, "all"},
		"input":   {"", "      hooks_off: ${{ workflow.inputs.off }}\n", nil, "${{ workflow.inputs.off }}"},
	} {
		d, diagnostics := workflow.Check("offs.yaml", hooksOffFile(tc.top, tc.with))
		if d == nil || len(diagnostics) != 0 {
			t.Fatalf("%s: %v", name, diagnostics)
		}
		// A run keeps its definition as JSON.
		encoded, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		var kept workflow.Definition
		if err := json.Unmarshal(encoded, &kept); err != nil {
			t.Fatal(err)
		}
		if got := kept.HooksOff(); !reflect.DeepEqual(got, tc.workflow) {
			t.Errorf("%s: the workflow's offs = %v, want %v", name, got, tc.workflow)
		}
		if got := kept.Steps[0].With["hooks_off"]; !reflect.DeepEqual(got, tc.step) {
			t.Errorf("%s: the step's offs = %v, want %v", name, got, tc.step)
		}
	}
}

func TestABadShapeOfHooksOffDoesNotLoad(t *testing.T) {
	t.Parallel()
	for _, with := range []string{"hooks_off: none", "hooks_off: true", "hooks_off: {off: [a]}", "hooks_off: [a, a]", `hooks_off: [""]`, "hooks_off: [1]"} {
		d, diagnostics := workflow.Check("offs.yaml", hooksOffFile("", "      "+with+"\n"))
		if d != nil || len(diagnostics) != 1 || diagnostics[0].Path != "steps[0].with.hooks_off" || !strings.Contains(diagnostics[0].Message, "all, or a list of managed hooks' names") {
			t.Errorf("%s: %v", with, diagnostics)
		}
	}
	for _, top := range []string{"off: none", "off: true", "off: [a, a]", "on: [a]"} {
		d, diagnostics := workflow.Check("offs.yaml", hooksOffFile("managed_hooks: {"+top+"}\n", ""))
		if d != nil || len(diagnostics) == 0 {
			t.Errorf("managed_hooks: {%s} loaded: %v", top, diagnostics)
		}
	}
}

func TestHooksOffNamesReadsAResolvedValue(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		value any
		want  []string
		fails bool
	}{
		"absent": {nil, nil, false},
		"all":    {"all", []string{"all"}, false},
		"empty":  {"", nil, false},
		"list":   {[]any{"a", " b ", "a"}, []string{"a", "b"}, false},
		"json":   {`["a","b"]`, []string{"a", "b"}, false},
		"text":   {"codeeval", nil, true},
		"number": {3, nil, true},
	} {
		got, err := workflow.HooksOffNames(tc.value)
		if (err != nil) != tc.fails || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

func TestANameThatIsNoManagedHookIsAWarning(t *testing.T) {
	t.Parallel()
	data := []byte("schema_version: 2\nname: offs\ntitle: Offs\nmanaged_hooks: {off: [codeeval, tpyo]}\nsteps:\n" +
		"  - id: each\n    title: Each\n    loop: {over: [1]}\n    steps:\n" +
		"      - {id: build, title: Build, type: agent.run, with: {prompt: p, hooks_off: [gone]}, outputs: {summary: {type: string}}}\n" +
		"  - {id: last, title: Last, type: agent.run, with: {prompt: p, hooks_off: all}, outputs: {summary: {type: string}}}\n")
	d, diagnostics := workflow.Check("offs.yaml", data)
	if d == nil {
		t.Fatal(diagnostics)
	}
	got := workflow.ManagedHookDiagnostics(data, d, []string{"codeeval"})
	want := []string{"managed_hooks.off[1]", "steps[0].steps[0].with.hooks_off[0]"}
	var paths []string
	for _, diagnostic := range got {
		paths = append(paths, diagnostic.Path)
		if diagnostic.Severity != workflow.SeverityWarning || diagnostic.Line == 0 || !strings.Contains(diagnostic.Message, "no managed hook named") {
			t.Errorf("%+v", diagnostic)
		}
	}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	if got := workflow.ManagedHookDiagnostics(data, d, []string{"codeeval", "tpyo", "gone"}); len(got) != 0 {
		t.Fatalf("known names warned: %v", got)
	}
}
