package service

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"testing"
)

func repeatNitPlace(path string, start, end int) *ReviewPlace {
	return &ReviewPlace{Path: path, StartLine: start, Line: end}
}

func runRepeatNit(t *testing.T, in ReviewFindingsInput) ReviewFindingsOutput {
	t.Helper()
	out, err := repeatNit{}.Process(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The ticket's acceptance: a nit on lines 10–20 after an earlier nit on
// 12–20 is left out as repeated; one on 30–40 is posted.
func TestRepeatNitLeavesOutANitOverlappingAnEarlierNit(t *testing.T) {
	t.Parallel()
	repeated := SubmittedFinding{PR: 7, Severity: SeverityNit, Title: "again", Place: repeatNitPlace("a.go", 10, 20)}
	apart := SubmittedFinding{PR: 7, Severity: SeverityNit, Title: "apart", Place: repeatNitPlace("a.go", 30, 40)}
	out := runRepeatNit(t, ReviewFindingsInput{
		Findings: []SubmittedFinding{repeated, apart},
		Earlier:  []ReviewEarlierFinding{{ID: "f-1", Pass: 1, PR: 7, Severity: SeverityNit, Status: "open", Path: "a.go", StartLine: 12, Line: 20}},
	})
	if !reflect.DeepEqual(out.Findings, []SubmittedFinding{apart}) {
		t.Fatalf("findings = %+v; want only the one on 30–40", out.Findings)
	}
	if want := []ReviewRepeatedFinding{{Finding: repeated, Repeats: "f-1"}}; !reflect.DeepEqual(out.Repeated, want) {
		t.Fatalf("repeated = %+v; want %+v", out.Repeated, want)
	}
}

// A blocking finding on the same lines is always posted.
func TestRepeatNitNeverLeavesOutABlockingFinding(t *testing.T) {
	t.Parallel()
	blocking := SubmittedFinding{PR: 7, Severity: SeverityBlocking, Title: "bug", Place: repeatNitPlace("a.go", 12, 20)}
	out := runRepeatNit(t, ReviewFindingsInput{
		Findings: []SubmittedFinding{blocking},
		Earlier:  []ReviewEarlierFinding{{ID: "f-1", Pass: 1, PR: 7, Severity: SeverityNit, Status: "open", Path: "a.go", StartLine: 12, Line: 20}},
	})
	if len(out.Repeated) != 0 || !reflect.DeepEqual(out.Findings, []SubmittedFinding{blocking}) {
		t.Fatalf("out = %+v; want the blocking finding posted", out)
	}
}

// The earlier findings a nit can repeat are the loop's nits and resolved
// blocking findings, on the same pull request, path and side, at an IoU
// of at least min_iou (0.5 unless the preset says otherwise).
func TestRepeatNitComparesOnlyWithEarlierNitsAndResolvedBlockingFindings(t *testing.T) {
	t.Parallel()
	nit := SubmittedFinding{PR: 7, Severity: SeverityNit, Title: "n", Place: repeatNitPlace("a.go", 10, 20)}
	earlier := ReviewEarlierFinding{ID: "f-1", Pass: 1, PR: 7, Severity: SeverityNit, Status: "open", Path: "a.go", StartLine: 10, Line: 20}
	cases := []struct {
		name    string
		earlier func(*ReviewEarlierFinding)
		options map[string]any
		want    bool
	}{
		{"an earlier nit", func(*ReviewEarlierFinding) {}, nil, true},
		{"a resolved blocking finding", func(f *ReviewEarlierFinding) { f.Severity, f.Status = SeverityBlocking, "resolved" }, nil, true},
		{"an open blocking finding", func(f *ReviewEarlierFinding) { f.Severity = SeverityBlocking }, nil, false},
		{"another pull request", func(f *ReviewEarlierFinding) { f.PR = 8 }, nil, false},
		{"another path", func(f *ReviewEarlierFinding) { f.Path = "b.go" }, nil, false},
		{"the other side", func(f *ReviewEarlierFinding) { f.Side = "LEFT" }, nil, false},
		{"IoU under 0.5", func(f *ReviewEarlierFinding) { f.StartLine, f.Line = 16, 30 }, nil, false},
		{"IoU 0.4", func(f *ReviewEarlierFinding) { f.StartLine, f.Line = 15, 24 }, nil, false},
		{"IoU 0.4 with min_iou 0.4", func(f *ReviewEarlierFinding) { f.StartLine, f.Line = 15, 24 }, map[string]any{"min_iou": 0.4}, true},
		{"min_iou 1 and the same lines", func(*ReviewEarlierFinding) {}, map[string]any{"min_iou": 1.0}, true},
		{"min_iou 1 and one line off", func(f *ReviewEarlierFinding) { f.Line = 21 }, map[string]any{"min_iou": 1.0}, false},
		{"a finding with no place", func(f *ReviewEarlierFinding) { f.Path, f.StartLine, f.Line = "", 0, 0 }, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := earlier
			c.earlier(&e)
			out := runRepeatNit(t, ReviewFindingsInput{Findings: []SubmittedFinding{nit}, Earlier: []ReviewEarlierFinding{e}, Options: c.options})
			if got := len(out.Repeated) == 1; got != c.want {
				t.Fatalf("repeated = %v (%+v); want %v", got, out, c.want)
			}
		})
	}
}

// Of several earlier findings a nit overlaps, it repeats the one it
// overlaps most, the oldest on a tie; a nit with no place repeats none.
func TestRepeatNitNamesTheEarlierFindingItOverlapsMost(t *testing.T) {
	t.Parallel()
	nit := SubmittedFinding{PR: 7, Severity: SeverityNit, Title: "n", Place: repeatNitPlace("a.go", 10, 20)}
	unplaced := SubmittedFinding{PR: 7, Severity: SeverityNit, Title: "general"}
	out := runRepeatNit(t, ReviewFindingsInput{
		Findings: []SubmittedFinding{nit, unplaced},
		Earlier: []ReviewEarlierFinding{
			{ID: "f-1", Pass: 1, PR: 7, Severity: SeverityNit, Status: "open", Path: "a.go", StartLine: 12, Line: 20},
			{ID: "f-2", Pass: 2, PR: 7, Severity: SeverityNit, Status: "open", Path: "a.go", StartLine: 10, Line: 20},
			{ID: "f-3", Pass: 2, PR: 7, Severity: SeverityNit, Status: "open", Path: "a.go", StartLine: 10, Line: 20},
		},
	})
	if len(out.Repeated) != 1 || out.Repeated[0].Repeats != "f-2" {
		t.Fatalf("repeated = %+v; want f-2", out.Repeated)
	}
	if !reflect.DeepEqual(out.Findings, []SubmittedFinding{unplaced}) {
		t.Fatalf("findings = %+v", out.Findings)
	}
}

// repeat-nit is registered, deterministic, takes min_iou, and is in no
// built-in preset.
func TestRepeatNitIsABuiltinModuleInNoBuiltinPreset(t *testing.T) {
	t.Parallel()
	m, ok := BuiltinReviewModules().Lookup(ReviewFindingPostProcessorsStage, "repeat-nit")
	if !ok || !m.Deterministic || m.Version != 1 {
		t.Fatalf("repeat-nit = %+v, %v", m, ok)
	}
	if _, ok := m.Impl.(ReviewFindingPostProcessor); !ok {
		t.Fatalf("repeat-nit has no implementation")
	}
	for _, c := range LegatoV1ReviewPreset().Stages[ReviewFindingPostProcessorsStage] {
		if c.Module == "repeat-nit" {
			t.Fatal("legato-v1 holds repeat-nit")
		}
	}
	options, bad, _ := m.OptionsSchema.resolve(nil)
	if bad != "" || options["min_iou"] != 0.5 {
		t.Fatalf("options = %v, bad %q", options, bad)
	}
	for _, v := range []any{0, 0.0, 1.5, "half", -0.2} {
		if _, bad, why := m.OptionsSchema.resolve(map[string]any{"min_iou": v}); bad != "min_iou" || why == "" {
			t.Fatalf("min_iou %v: bad %q, why %q; want it refused", v, bad, why)
		}
	}
	if options, bad, _ := m.OptionsSchema.resolve(map[string]any{"min_iou": 1}); bad != "" || options["min_iou"] != 1.0 {
		t.Fatalf("min_iou 1: %v, %q", options, bad)
	}
}

// coverage-line counts what repeat-nit left out, so a preset that lists
// coverage-line before repeat-nit is refused; after it, it resolves.
func TestAPresetWithCoverageLineBeforeRepeatNitIsRefused(t *testing.T) {
	t.Parallel()
	preset := func(order ...string) ReviewPreset {
		p := LegatoV1ReviewPreset()
		p.Name = "ordered"
		p.Stages = maps.Clone(p.Stages)
		var choices []ReviewModuleChoice
		for _, name := range order {
			choices = append(choices, ReviewModuleChoice{Module: name})
		}
		p.Stages[ReviewFindingPostProcessorsStage] = choices
		return p
	}
	_, err := BuiltinReviewModules().Resolve(preset("coverage-line", "repeat-nit"))
	var refused *ReviewPresetError
	if !errors.As(err, &refused) || refused.Reason != ReviewPresetOrder || refused.Module != "coverage-line" ||
		refused.Other != (ReviewModuleRef{Stage: ReviewFindingPostProcessorsStage, Name: "repeat-nit"}) {
		t.Fatalf("err = %v; want coverage-line refused for coming before repeat-nit", err)
	}
	if want := `review preset "ordered": module finding-post-processors/coverage-line must come after finding-post-processors/repeat-nit`; err.Error() != want {
		t.Fatalf("err = %q, want %q", err, want)
	}
	for _, order := range [][]string{{"repeat-nit", "coverage-line"}, {"coverage-line"}, {"repeat-nit"}} {
		if _, err := BuiltinReviewModules().Resolve(preset(order...)); err != nil {
			t.Fatalf("%v: %v", order, err)
		}
	}
}
