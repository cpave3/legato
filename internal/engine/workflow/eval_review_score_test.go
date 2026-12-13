package workflow_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/reviewscope"
	"github.com/cpave3/legato/internal/engine/workflow"
)

// Review scorers (LEG-1089): finding_overlap matches a review's findings
// to seeded ones by overlapping lines, and the review root gives the
// counts read from the loop's submissions and manifests.

// lineIoU is the service's line overlap, reviewscope's.
func lineIoU(aStart, aEnd, bStart, bEnd int) float64 {
	return reviewscope.IoU(reviewscope.Lines(aStart, aEnd), reviewscope.Lines(bStart, bEnd))
}

// reviewScorer decodes one scorer of an eval with a seeded reference.
func reviewScorer(t *testing.T, yaml string) workflow.Scorer {
	t.Helper()
	e, diagnostics := workflow.CheckEval("e.eval.yaml", []byte("name: e\nkind: live\nsubject: { workflow: w }\nreferences: { seeded: { file: s.json } }\nscorers:\n  - "+yaml+"\n"))
	if e == nil || len(diagnostics) > 0 {
		t.Fatalf("scorer does not check: %v", diagnostics)
	}
	return e.Scorers[0]
}

// seeded is a score input with three seeded findings and a review that
// found two of them: one on the very lines, one overlapping a blocking
// seed with a blocking finding; the third seed's file has a finding on
// other lines only.
func seeded() workflow.ScoreInput {
	in := scoreInput()
	delete(in.Unknown, "reference")
	in.LineIoU = lineIoU
	in.Roots["reference"] = map[string]any{"seeded": []any{
		map[string]any{"path": "auth/token.go", "start": 40.0, "end": 44.0, "blocking": true},
		map[string]any{"path": "cache/lru.go", "start": 10.0, "end": 12.0},
		map[string]any{"path": "api/handler.go", "start": 80.0, "end": 85.0},
	}}
	in.Roots["review"] = map[string]any{"findings": []any{
		map[string]any{"pass": 1.0, "pr": 7.0, "path": "auth/token.go", "start": 42.0, "end": 47.0, "severity": "blocking", "blocking": true},
		map[string]any{"pass": 1.0, "pr": 7.0, "path": "cache/lru.go", "start": 10.0, "end": 12.0, "severity": "nit", "blocking": false},
		map[string]any{"pass": 2.0, "pr": 7.0, "path": "api/handler.go", "start": 20.0, "end": 21.0, "severity": "blocking", "blocking": true},
		map[string]any{"pass": 2.0, "pr": 7.0, "path": "", "start": 0.0, "end": 0.0, "severity": "blocking", "blocking": true},
	}}
	return in
}

func TestAFindingOverlapIsTheRecallOfTheSeededFindings(t *testing.T) {
	t.Parallel()
	got := workflow.ScoreScorer(reviewScorer(t, `{ name: s, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: seeded } } }`), seeded())
	if got.Status != workflow.ScoreScored || got.Value == nil || *got.Value != 2.0/3 || got.Pass != nil {
		t.Fatalf("score = %+v (value %v)", got, got.Value)
	}
	if !strings.Contains(got.Reason, "2 of 3 seeded findings") {
		t.Fatalf("reason %q", got.Reason)
	}
	evidence, err := json.Marshal(got.Evidence)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"matches":[{"end":44,"finding":0,"iou":0.375,"path":"auth/token.go","reference":0,"start":40},` +
		`{"end":12,"finding":1,"iou":1,"path":"cache/lru.go","reference":1,"start":10}],` +
		`"misses":[{"end":85,"path":"api/handler.go","reference":2,"start":80}]}`
	if string(evidence) != want {
		t.Fatalf("evidence =\n%s\nwant\n%s", evidence, want)
	}
}

func TestAFindingOverlapsBlockingSeedNeedsABlockingFindingAndItsMinimumIoU(t *testing.T) {
	t.Parallel()
	in := seeded()
	findings := in.Roots["review"].(map[string]any)["findings"].([]any)
	findings[0].(map[string]any)["blocking"] = false
	got := workflow.ScoreScorer(reviewScorer(t, `{ name: s, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: seeded } } }`), in)
	if got.Value == nil || *got.Value != 1.0/3 {
		t.Fatalf("a nit on a blocking seed: %+v", got)
	}
	got = workflow.ScoreScorer(reviewScorer(t, `{ name: s, kind: check, at: run, type: ratio, threshold: { gte: 0.5 }, check: { finding_overlap: { reference: seeded, min_iou: 0.5 } } }`), seeded())
	if got.Value == nil || *got.Value != 1.0/3 || got.Pass == nil || *got.Pass {
		t.Fatalf("min_iou 0.5: %+v", got)
	}
}

func TestAFindingOverlapReadsACapturedReviewsFindings(t *testing.T) {
	t.Parallel()
	in := seeded()
	// A captured review's payload names a finding's last line and, for a
	// range, its first.
	in.Roots["steps"] = map[string]any{"pass": map[string]any{"effects": []any{map[string]any{"payload": map[string]any{"findings": []any{
		map[string]any{"title": "a", "path": "cache/lru.go", "line": 11.0},
		map[string]any{"title": "b", "path": "api/handler.go", "start_line": 79.0, "line": 81.0},
		map[string]any{"title": "c"},
	}}}}}}
	got := workflow.ScoreScorer(reviewScorer(t, `{ name: s, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: seeded, of: "steps.pass.effects[0].payload.findings" } } }`), in)
	if got.Value == nil || *got.Value != 2.0/3 {
		t.Fatalf("score = %+v", got)
	}
}

func TestAFindingOverlapThatCannotBeComputedIsNeverAFail(t *testing.T) {
	t.Parallel()
	const check = `{ name: s, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: seeded } } }`
	cases := []struct {
		name         string
		change       func(*workflow.ScoreInput)
		status, code string
		words        string
	}{
		{"no snapshot", func(in *workflow.ScoreInput) {
			delete(in.Roots, "reference")
			in.Unknown["reference"] = "no_reference_snapshot"
		}, workflow.ScoreUnknown, "", "no_reference_snapshot"},
		{"no review", func(in *workflow.ScoreInput) {
			delete(in.Roots, "review")
			in.Unknown["review"] = "not_captured (no_review_loop)"
		}, workflow.ScoreUnknown, "", "no_review_loop"},
		{"nothing seeded", func(in *workflow.ScoreInput) { in.Roots["reference"] = map[string]any{"seeded": []any{}} }, workflow.ScoreUnknown, "", "no seeded findings"},
		{"a seed with no lines", func(in *workflow.ScoreInput) {
			in.Roots["reference"] = map[string]any{"seeded": []any{map[string]any{"path": "a.go"}}}
		}, workflow.ScoreError, workflow.ScoreErrorBadPath, "reference.seeded[0]"},
		{"findings not a list", func(in *workflow.ScoreInput) { in.Roots["review"] = map[string]any{"findings": "many"} }, workflow.ScoreError, workflow.ScoreErrorBadPath, "not a list"},
		{"no line overlap given", func(in *workflow.ScoreInput) { in.LineIoU = nil }, workflow.ScoreError, workflow.ScoreErrorBadScore, "line overlap"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := seeded()
			c.change(&in)
			got := workflow.ScoreScorer(reviewScorer(t, check), in)
			if got.Status != c.status || got.Code != c.code || !strings.Contains(got.Reason, c.words) {
				t.Fatalf("score = %+v; want %s %s saying %q", got, c.status, c.code, c.words)
			}
		})
	}
}

// reviewScoresEval is a live eval of review-loop with SCORER.
const reviewScoresEval = `name: review-scores
kind: live
subject: { workflow: review-loop }
references: { seeded: { file: seeded.json } }
scorers:
  - SCORER
`

func TestReviewScorersLoadOnASubjectThatOpensAReviewLoop(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		`{ name: recall, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: seeded, min_iou: 0.1 } } }`,
		`{ name: blocking, kind: check, at: { step: review/pass }, type: amount, unit: count, check: { count: { of: review.pass.blocking, at_most: 2 } } }`,
		`{ name: quick, kind: check, at: run, type: pass, check: { field: review.passes_to_approval, lt: 3 } }`,
		`{ name: small, kind: check, at: { step: review/pass }, type: pass, check: { field: review.pass.prompt_bytes, lt: 200000 } }`,
		`{ name: second, kind: check, at: run, type: pass, check: { field: "review.passes[1].verdict", equals: clean } }`,
		`{ name: reviewer, kind: threshold, at: { step: review/pass }, type: pass, metric: trace.tokens.total, threshold: { lt: 500000 } }`,
	} {
		home := newEvalHome(t)
		writeEvalFile(t, filepath.Join(home.evals, "seeded.json"), "[]")
		writeEvalFile(t, filepath.Join(home.evals, "review.eval.yaml"), strings.Replace(reviewScoresEval, "SCORER", s, 1))
		if loaded := only(t, home.loadWithBuiltIns(t)); !loaded.Valid {
			t.Fatalf("%s is refused: %v", s, errorsOf(loaded))
		}
	}
}

func TestLoadRefusesReviewPathsTheSubjectCannotGive(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, subject, scorer, path, words string
	}{
		{"no review loop", "autopilot-prod-errors", `{ name: s, kind: check, at: run, type: pass, check: { field: review.approved, equals: true } }`, "scorers[0].check", "opens no review loop"},
		{"no such field", "review-loop", `{ name: s, kind: check, at: run, type: pass, check: { field: review.vibes, equals: 1 } }`, "scorers[0].check", `the review offers no "vibes"`},
		{"a pass at the run", "review-loop", `{ name: s, kind: check, at: run, type: pass, check: { field: review.pass.verdict, equals: clean } }`, "scorers[0].check", "review.pass is read at a github.pr.review.pass step"},
		{"a trace scorer", "review-loop", `{ name: s, kind: trace, at: run, type: pass, check: { field: review.approved, equals: true } }`, "scorers[0].check", "a trace scorer reads trace."},
		{"an unknown reference", "review-loop", `{ name: s, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: nope } } }`, "scorers[0].check.finding_overlap.reference", `"nope" is not declared`},
		{"an IoU over one", "review-loop", `{ name: s, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: seeded, min_iou: 1.5 } } }`, "scorers[0].check.finding_overlap.min_iou", "0 to 1"},
		{"a pass type", "review-loop", `{ name: s, kind: check, at: run, type: pass, check: { finding_overlap: { reference: seeded } } }`, "scorers[0].type", "ratio"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := newEvalHome(t)
			writeEvalFile(t, filepath.Join(home.evals, "seeded.json"), "[]")
			eval := strings.Replace(strings.Replace(reviewScoresEval, "SCORER", c.scorer, 1), "review-loop", c.subject, 1)
			writeEvalFile(t, filepath.Join(home.evals, "review.eval.yaml"), eval)
			requireProblem(t, only(t, home.loadWithBuiltIns(t)), c.path, c.words)
		})
	}
}

func TestAFindingMatchesAtMostOneSeededFinding(t *testing.T) {
	t.Parallel()
	in := seeded()
	in.Roots["reference"] = map[string]any{"seeded": []any{
		map[string]any{"path": "auth/token.go", "start": 40.0, "end": 44.0},
		map[string]any{"path": "auth/token.go", "start": 900.0, "end": 910.0},
	}}
	// One finding spans the whole file; the second sits on the first seed.
	in.Roots["review"] = map[string]any{"findings": []any{
		map[string]any{"path": "auth/token.go", "start": 1.0, "end": 2000.0},
	}}
	const check = `{ name: s, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: seeded } } }`
	got := workflow.ScoreScorer(reviewScorer(t, check), in)
	if got.Value == nil || *got.Value != 0.5 {
		t.Fatalf("one wide finding found both seeds: %+v", got)
	}
	in.Roots["review"] = map[string]any{"findings": []any{
		map[string]any{"path": "auth/token.go", "start": 1.0, "end": 2000.0},
		map[string]any{"path": "auth/token.go", "start": 40.0, "end": 44.0},
	}}
	got = workflow.ScoreScorer(reviewScorer(t, check), in)
	evidence, err := json.Marshal(got.Evidence)
	if err != nil {
		t.Fatal(err)
	}
	// The best overlap is taken first: the exact finding takes the first
	// seed, so the wide one is left for the second.
	want := `{"matches":[{"end":44,"finding":1,"iou":1,"path":"auth/token.go","reference":0,"start":40},` +
		`{"end":910,"finding":0,"iou":0.0055,"path":"auth/token.go","reference":1,"start":900}],"misses":[]}`
	if got.Value == nil || *got.Value != 1 || string(evidence) != want {
		t.Fatalf("score = %+v, evidence =\n%s\nwant\n%s", got, evidence, want)
	}
}

func TestAFindingOverlapComparesCleanedPaths(t *testing.T) {
	t.Parallel()
	in := seeded()
	in.Roots["reference"] = map[string]any{"seeded": []any{
		map[string]any{"path": "./auth/token.go", "start": 40.0, "end": 44.0},
		map[string]any{"path": "cache//lru.go", "start": 10.0, "end": 12.0},
	}}
	in.Roots["review"] = map[string]any{"findings": []any{
		map[string]any{"path": "auth/token.go", "start": 40.0, "end": 44.0},
		map[string]any{"path": "./cache/./lru.go", "start": 10.0, "end": 12.0},
	}}
	got := workflow.ScoreScorer(reviewScorer(t, `{ name: s, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: seeded } } }`), in)
	if got.Value == nil || *got.Value != 1 {
		t.Fatalf("score = %+v", got)
	}
}

// A seeded finding that names a case is one only on a trial of that case
// (LEG-1095): an eval with several review fixtures keeps every case's
// seeds in one reference, and a trial's recall counts only its own.
func TestASeededFindingOfACaseCountsOnlyOnThatCasesTrials(t *testing.T) {
	t.Parallel()
	const check = `{ name: s, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: seeded } } }`
	withCases := func(trialCase string) workflow.ScoreInput {
		in := seeded()
		in.Case = trialCase
		seeds := in.Roots["reference"].(map[string]any)["seeded"].([]any)
		seeds[1].(map[string]any)["case"] = "lru"
		seeds[2].(map[string]any)["case"] = "handler"
		return in
	}
	// The trial of lru: the seed of no case and its own, both found.
	got := workflow.ScoreScorer(reviewScorer(t, check), withCases("lru"))
	if got.Status != workflow.ScoreScored || got.Value == nil || *got.Value != 1 || !strings.Contains(got.Reason, "2 of 2 seeded findings") {
		t.Fatalf("lru's score = %+v (value %v)", got, got.Value)
	}
	// Evidence still names each seed by its place in the reference.
	evidence, _ := json.Marshal(got.Evidence)
	if !strings.Contains(string(evidence), `"reference":1`) || strings.Contains(string(evidence), `"reference":2`) {
		t.Fatalf("lru's evidence = %s", evidence)
	}
	// The trial of handler: its seed missed, lru's left out.
	got = workflow.ScoreScorer(reviewScorer(t, check), withCases("handler"))
	if got.Status != workflow.ScoreScored || got.Value == nil || *got.Value != 0.5 {
		t.Fatalf("handler's score = %+v (value %v)", got, got.Value)
	}
	// A run of no case reads only the seeds of no case.
	got = workflow.ScoreScorer(reviewScorer(t, check), withCases(""))
	if got.Status != workflow.ScoreScored || got.Value == nil || *got.Value != 1 || !strings.Contains(got.Reason, "1 of 1") {
		t.Fatalf("no case's score = %+v (value %v)", got, got.Value)
	}
	// A case none of whose seeds is left is unknown, never a recall of 0.
	in := withCases("other")
	in.Roots["reference"].(map[string]any)["seeded"].([]any)[0].(map[string]any)["case"] = "lru"
	got = workflow.ScoreScorer(reviewScorer(t, check), in)
	if got.Status != workflow.ScoreUnknown || !strings.Contains(got.Reason, `case "other"`) {
		t.Fatalf("other's score = %+v", got)
	}
}
