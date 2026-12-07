package workflow_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

func TestLoadRefusesTracePathsAndMetricsTheTraceDoesNotOffer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, scorer, path, words string
	}{
		{"unknown trace field", `{ name: s, kind: trace, at: run, type: pass, check: { field: trace.vibes, equals: 1 } }`, "scorers[0].check", `the trace offers no "trace.vibes"`},
		{"unknown metric", `{ name: s, kind: threshold, at: run, type: pass, metric: trace.happiness, threshold: { lt: 2 } }`, "scorers[0].metric", `"trace.happiness" is not a cost metric`},
		{"a count is no metric", `{ name: s, kind: threshold, at: run, type: pass, metric: trace.stalls, threshold: { lt: 2 } }`, "scorers[0].metric", `"trace.stalls" is not a cost metric`},
		{"amount in the wrong unit", `{ name: s, kind: threshold, at: run, type: amount, unit: usd, metric: trace.tokens.total, threshold: { lt: 2 } }`, "scorers[0].unit", "tokens"},
		{"a count of a schema", `{ name: s, kind: check, at: run, type: amount, unit: count, check: { field: outputs.posted, equals: true } }`, "scorers[0].type", "scores a pass"},
		{"effects of no step", `{ name: s, kind: check, at: run, type: pass, check: { count: { of: steps.nope.effects, equals: 1 } } }`, "scorers[0].check.count.of", `step "nope"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := newEvalHome(t)
			writeEvalFile(t, filepath.Join(home.evals, "e.eval.yaml"), "name: e\nkind: live\nsubject: { workflow: autopilot-prod-errors }\nscorers:\n  - "+c.scorer+"\n")
			requireProblem(t, only(t, home.load(t)), c.path, c.words)
		})
	}
}

func TestEachCatalogCheckShapeLoads(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "e.eval.yaml"), `name: e
kind: live
subject: { workflow: autopilot-prod-errors }
scorers:
  - { name: schema, kind: check, at: { step: check-errors }, type: pass, check: { schema: schemas/issues.json, of: outputs.issues } }
  - { name: count, kind: check, at: run, type: amount, unit: count, check: { count: { of: steps.check-errors.outputs.issues, at_least: 1 } } }
  - { name: order, kind: check, at: { step: check-errors }, type: pass, check: { order: { of: outputs.issues, by: severity, descending: true } } }
  - { name: effect, kind: check, at: run, type: pass, check: { field: "steps.record.effects[0].payload.text", empty: false } }
  - { name: calls, kind: trace, at: { step: check-errors }, type: pass, check: { count: { tool: legato/report_stage, at_least: 1 } } }
  - { name: first, kind: trace, at: { step: check-errors }, type: pass, check: { order: { tools: [knowledge/knowledge_search, legato/report_stage] } } }
  - { name: calm, kind: trace, at: run, type: pass, check: { field: trace.stalls, equals: 0 } }
  - { name: named, kind: trace, at: run, type: pass, check: { field: trace.tool_calls.by_name.legato/message_reeve, gt: 0 } }
  - { name: wall, kind: threshold, at: run, type: amount, unit: s, metric: trace.wall_s, threshold: { lt: 600 } }
  - { name: cost, kind: threshold, at: run, type: pass, metric: trace.cost_usd, threshold: { lte: 2 } }
`)
	if loaded := only(t, home.load(t)); !loaded.Valid {
		t.Fatalf("eval is not valid: %v", errorsOf(loaded))
	}
}

func TestEveryCostMetricIsATraceField(t *testing.T) {
	t.Parallel()
	metrics := 0
	for _, field := range workflow.TraceFields() {
		if !strings.HasPrefix(field.Path, "trace.") {
			t.Errorf("trace field %q is not under trace.", field.Path)
		}
		if field.Metric {
			metrics++
			if field.Unit == "" {
				t.Errorf("metric %q has no unit", field.Path)
			}
		}
	}
	if metrics == 0 {
		t.Fatal("no cost metric")
	}
}

// scorer decodes one scorer as an eval file gives it.
func scorer(t *testing.T, yaml string) workflow.Scorer {
	t.Helper()
	e, diagnostics := workflow.CheckEval("e.eval.yaml", []byte("name: e\nkind: live\nsubject: { workflow: w }\nreferences: { ledger: { file: l.json } }\nscorers:\n  - "+yaml+"\n"))
	if e == nil || len(diagnostics) > 0 {
		t.Fatalf("scorer does not check: %v", diagnostics)
	}
	return e.Scorers[0]
}

func scoreInput() workflow.ScoreInput {
	return workflow.ScoreInput{
		Roots: map[string]any{
			"inputs":  map[string]any{"window": "24h"},
			"outputs": map[string]any{"issues": []any{map[string]any{"id": "a", "severity": 3.0}, map[string]any{"id": "b", "severity": 1.0}}, "posted": true},
			"steps": map[string]any{"post": map[string]any{
				"outputs": map[string]any{},
				"effects": []any{map[string]any{"effect": "chat.message.send", "state": "captured", "payload": map[string]any{"text": "*2 issues*"}}},
			}},
			"trace": map[string]any{
				"wall_s": 30.0, "tokens": map[string]any{"total": int64(1500)}, "stalls": int64(0),
				"tool_calls": map[string]any{"total": int64(3), "by_name": map[string]any{"legato/report_stage": int64(2)}},
			},
		},
		ToolCalls: []string{"knowledge/knowledge_search", "legato/report_stage", "legato/report_stage"},
		Unknown:   map[string]string{"trace.cost_usd": "not_captured (no_usage_source)", "reference": "no_reference_snapshot"},
	}
}

func TestACheckScoresAPassFromWhatTheRunGave(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, scorer string
		pass         bool
		value        float64
	}{
		{"condition holds", `{ name: s, kind: check, at: run, type: pass, check: { field: outputs.posted, equals: true } }`, true, 1},
		{"condition fails", `{ name: s, kind: check, at: run, type: pass, check: { field: inputs.window, equals: 1h } }`, false, 0},
		{"count as an amount", `{ name: s, kind: check, at: run, type: amount, unit: count, check: { count: { of: outputs.issues, at_least: 3 } } }`, false, 2},
		{"count of effects", `{ name: s, kind: check, at: run, type: pass, check: { count: { of: steps.post.effects, equals: 1 } } }`, true, 1},
		{"an effect's payload", `{ name: s, kind: check, at: run, type: pass, check: { field: "steps.post.effects[0].payload.text", equals: "*2 issues*" } }`, true, 1},
		{"order by descending", `{ name: s, kind: check, at: run, type: pass, check: { order: { of: outputs.issues, by: severity, descending: true } } }`, true, 1},
		{"order by ascending", `{ name: s, kind: check, at: run, type: pass, check: { order: { of: outputs.issues, by: severity } } }`, false, 0},
		{"tool count", `{ name: s, kind: trace, at: run, type: pass, check: { count: { tool: legato/report_stage, at_least: 1 } } }`, true, 1},
		{"tool never called", `{ name: s, kind: trace, at: run, type: pass, check: { count: { tool: legato/message_reeve, at_least: 1 } } }`, false, 0},
		{"tools in order", `{ name: s, kind: trace, at: run, type: pass, check: { order: { tools: [knowledge/knowledge_search, legato/report_stage] } } }`, true, 1},
		{"tools out of order", `{ name: s, kind: trace, at: run, type: pass, check: { order: { tools: [legato/report_stage, knowledge/knowledge_search] } } }`, false, 0},
		{"no stalls", `{ name: s, kind: trace, at: run, type: pass, check: { field: trace.stalls, equals: 0 } }`, true, 1},
		{"threshold pass", `{ name: s, kind: threshold, at: run, type: pass, metric: trace.tokens.total, threshold: { lt: 2000 } }`, true, 1},
		{"threshold amount", `{ name: s, kind: threshold, at: run, type: amount, unit: s, metric: trace.wall_s, threshold: { lt: 10 } }`, false, 30},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := workflow.ScoreScorer(scorer(t, c.scorer), scoreInput())
			if got.Status != workflow.ScoreScored || got.Pass == nil || got.Value == nil {
				t.Fatalf("score = %+v", got)
			}
			if *got.Pass != c.pass || *got.Value != c.value {
				t.Fatalf("pass, value = %v, %v; want %v, %v (%s)", *got.Pass, *got.Value, c.pass, c.value, got.Reason)
			}
			if got.Reason == "" {
				t.Fatal("a score has no reason")
			}
		})
	}
}

func TestAScoreThatCannotBeComputedIsNeverAFail(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, scorer, status, code, words string
	}{
		{"metric not captured", `{ name: s, kind: threshold, at: run, type: pass, metric: trace.cost_usd, threshold: { lt: 2 } }`, workflow.ScoreUnknown, "", "no_usage_source"},
		{"tool calls not captured", `{ name: s, kind: trace, at: run, type: pass, check: { count: { tool: legato/report_stage, at_least: 1 } } }`, workflow.ScoreUnknown, "", "no_capability"},
		{"a reference with no snapshot", `{ name: s, kind: check, at: run, type: pass, check: { field: reference.ledger, exists: true } }`, workflow.ScoreUnknown, "", "no_reference_snapshot"},
		{"an overlap with no snapshot", `{ name: s, kind: check, at: run, type: ratio, check: { overlap: { reference: ledger, of: outputs.issues } } }`, workflow.ScoreUnknown, "", "no_reference_snapshot"},
		{"a path that reads nothing", `{ name: s, kind: check, at: run, type: pass, check: { count: { of: outputs.missing, at_least: 1 } } }`, workflow.ScoreError, workflow.ScoreErrorBadPath, "outputs.missing"},
		{"a count of no list", `{ name: s, kind: check, at: run, type: pass, check: { count: { of: outputs.posted, at_least: 1 } } }`, workflow.ScoreError, workflow.ScoreErrorBadPath, "not a list"},
		{"a schema file not there", `{ name: s, kind: check, at: run, type: pass, check: { schema: gone.json, of: outputs.issues } }`, workflow.ScoreError, workflow.ScoreErrorBadPath, "gone.json"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := scoreInput()
			in.Dir = t.TempDir()
			if c.name == "tool calls not captured" {
				in.ToolCalls, in.Unknown["trace.tool_calls"] = nil, "not_captured (no_capability)"
			}
			got := workflow.ScoreScorer(scorer(t, c.scorer), in)
			if got.Status != c.status || got.Code != c.code || got.Pass != nil || !strings.Contains(got.Reason, c.words) {
				t.Fatalf("score = %+v; want %s %s saying %q", got, c.status, c.code, c.words)
			}
		})
	}
}

func TestASchemaCheckValidatesTheValueAtItsPath(t *testing.T) {
	t.Parallel()
	in := scoreInput()
	in.Dir = t.TempDir()
	writeEvalFile(t, filepath.Join(in.Dir, "issues.json"), `{"type":"array","items":{"type":"object","required":["id","severity"]}}`)
	writeEvalFile(t, filepath.Join(in.Dir, "posted.json"), `{"type":"string"}`)
	if got := workflow.ScoreScorer(scorer(t, `{ name: s, kind: check, at: run, type: pass, check: { schema: issues.json, of: outputs.issues } }`), in); got.Status != workflow.ScoreScored || !*got.Pass {
		t.Fatalf("valid issues scored %+v", got)
	}
	got := workflow.ScoreScorer(scorer(t, `{ name: s, kind: check, at: run, type: pass, check: { schema: posted.json, of: outputs.posted } }`), in)
	if got.Status != workflow.ScoreScored || *got.Pass || !strings.Contains(got.Reason, "posted.json") {
		t.Fatalf("a boolean against a string schema scored %+v", got)
	}
}
