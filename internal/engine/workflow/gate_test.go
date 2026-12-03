package workflow_test

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

// A gate that names its design or plan is that subject's decision
// (LEG-780): every option it offers must be a verdict, and approve and
// reject must be offered, so either side can decide both. A literal gate
// is checked when the file loads.
func TestABoundGatesOptionsMustBeVerdicts(t *testing.T) {
	t.Parallel()
	file := func(with string) string {
		return "schema_version: 2\nname: g\ntitle: G\nsteps:\n  - {id: a, type: gate, with: {title: \"Approve it\", " + with + "}}\n"
	}
	for _, tc := range []struct{ name, with, refusal string }{
		{"an option that decides nothing", `design: dz-1, options: [Approve, Later, Stop]`, `"Later" is not a verdict`},
		{"no approve option", `plan: p-1, options: [Build it, Stop]`, `approve`},
		{"no reject option", `design: dz-1, options: [Approve, Revise]`, `reject`},
		{"a verdict on an option not offered", `design: dz-1, options: [Approve, Stop], verdicts: {revise: Redo}`, `"Redo"`},
		{"an unknown verdict", `design: dz-1, verdicts: {maybe: Stop}`, `approve, revise or reject`},
		{"two verdicts on one option", `design: dz-1, options: [Approve, Stop], verdicts: {revise: Stop}`, `"Stop"`},
		{"both subjects", `design: dz-1, plan: p-1`, `not both`},
	} {
		_, err := workflow.Parse("gate", []byte(file(tc.with)))
		if err == nil || !strings.Contains(err.Error(), tc.refusal) {
			t.Errorf("%s: err = %v, want one saying %q", tc.name, err, tc.refusal)
		}
	}
	for _, with := range []string{
		`design: dz-1`,
		`design: dz-1, options: [Approve, Revise, Stop]`,
		`plan: "${{ workflow.inputs.plan }}", options: [Accept as it stands, Stop], verdicts: {approve: Accept as it stands}`,
		`design: dz-1, options: [Yes, No, Again], verdicts: {approve: Yes, reject: No, revise: Again}`,
		`design: dz-1, options: "${{ workflow.inputs.options }}"`,
		`options: [Later, Now]`,
	} {
		text := strings.Replace(file(with), "steps:", "inputs:\n  plan: {type: string}\n  options: {type: json}\nsteps:", 1)
		if _, err := workflow.Parse("gate", []byte(text)); err != nil {
			t.Errorf("%s: %v", with, err)
		}
	}
}

func TestGateVerdictsMapABoundGatesOptions(t *testing.T) {
	t.Parallel()
	got, err := workflow.GateVerdictsFor(nil, []string{"Approve", "Revise", "Stop"})
	if err != nil || got != (workflow.GateVerdicts{Approve: "Approve", Revise: "Revise", Reject: "Stop"}) {
		t.Fatalf("defaults = %+v, %v", got, err)
	}
	got, err = workflow.GateVerdictsFor(nil, workflow.DefaultBoundGateOptions)
	if err != nil || got != (workflow.GateVerdicts{Approve: "Approve", Reject: "Stop"}) {
		t.Fatalf("without Revise = %+v, %v", got, err)
	}
	got, err = workflow.GateVerdictsFor(map[string]any{"approve": "accept as it stands"}, []string{"Accept as it stands", "Stop"})
	if err != nil || got != (workflow.GateVerdicts{Approve: "Accept as it stands", Reject: "Stop"}) {
		t.Fatalf("declared = %+v, %v; an option is matched in any case and named as offered", got, err)
	}
	if verdict := got.Of("STOP"); verdict != workflow.GateVerdictReject {
		t.Fatalf("Of(STOP) = %q", verdict)
	}
	if option := got.Option(workflow.GateVerdictRevise); option != "" {
		t.Fatalf("Option(revise) = %q, want none", option)
	}
}
