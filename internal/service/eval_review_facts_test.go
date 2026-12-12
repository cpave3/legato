package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// Review scorers (LEG-1089): a captured trial's scores, read from its
// review loop's submissions and manifests.

const reviewScoresGoldenDir = "testdata/review_scores"

// capturedTrial is a pure trial's review loop as its passes left it:
// pass 1 asked for changes with two blocking findings and a nit, pass 2
// came out clean. Three findings were seeded; the review found two.
func capturedTrial() ([]store.ReviewLoopPass, []store.ReviewLoopFinding) {
	manifest := func(bytes int) *string {
		text := fmt.Sprintf(`{"preset":"legato-v1","digest":"sha256:v1","prompt":{"sections":[],"bytes":%d,"sha256":"sha256:p"}}`, bytes)
		return &text
	}
	passes := []store.ReviewLoopPass{
		{LoopID: "rl-trial", Pass: 1, State: "posted", Verdict: VerdictChanges, Manifest: manifest(18250)},
		{LoopID: "rl-trial", Pass: 2, State: "posted", Verdict: VerdictClean, Manifest: manifest(9400)},
	}
	findings := []store.ReviewLoopFinding{
		{LoopID: "rl-trial", ID: "f-1", Pass: 1, PR: 7, Severity: SeverityBlocking, Title: "Token never expires", Path: "auth/token.go", StartLine: 42, Line: 47},
		{LoopID: "rl-trial", ID: "f-2", Pass: 1, PR: 7, Severity: SeverityBlocking, Title: "Eviction off by one", Path: "cache/lru.go", Line: 11},
		{LoopID: "rl-trial", ID: "f-3", Pass: 1, PR: 7, Severity: SeverityNit, Title: "Name it", Path: "api/handler.go", Line: 20},
	}
	return passes, findings
}

// capturedTrialFacts are the facts of the trial's run: two pass steps,
// each having reported its pass.
func capturedTrialFacts() *scoreFacts {
	passes, findings := capturedTrial()
	view := &store.WorkflowRunView{Run: store.WorkflowRun{ID: "wr-trial", TrialMode: store.TrialPure}}
	for i := 1; i <= 2; i++ {
		path := fmt.Sprintf("review/%d/pass", i)
		outputs := fmt.Sprintf(`{"state":"posted","verdict":%q,"pass":%d,"loop_id":"rl-trial"}`, passes[i-1].Verdict, i)
		view.Steps = append(view.Steps, store.WorkflowStep{RunID: "wr-trial", Path: path, StepID: "pass", ExecutorType: ReviewPassStepType,
			Status: "succeeded", LatestAttempt: 1, OutputsJSON: outputs})
		view.Attempts = append(view.Attempts, store.WorkflowStepAttempt{ID: fmt.Sprintf("wa-%d", i), RunID: "wr-trial", Path: path, AttemptNumber: 1, Status: "succeeded"})
	}
	return &scoreFacts{run: view.Run, view: view, trace: &RunTrace{RunID: "wr-trial"}, review: buildEvalReview("rl-trial", passes, findings)}
}

const reviewScorersEval = `name: review-scores
kind: live
subject: { workflow: review-loop }
references: { seeded: { file: seeded.json } }
scorers:
  - { name: recall, kind: check, at: run, type: ratio, check: { finding_overlap: { reference: seeded } } }
  - { name: blocking-per-pass, kind: check, at: { step: review/pass }, type: amount, unit: count, check: { count: { of: review.pass.blocking, at_least: 0 } } }
  - { name: blocking-in-all, kind: check, at: run, type: amount, unit: count, check: { count: { of: review.blocking, at_least: 0 } } }
  - { name: approved-by-pass-2, kind: check, at: run, type: pass, check: { field: review.passes_to_approval, lt: 3 } }
  - { name: approved-first-pass, kind: check, at: run, type: pass, check: { field: review.passes_to_approval, lt: 2 } }
  - { name: prompt-under-16k, kind: check, at: { step: review/pass }, type: pass, check: { field: review.pass.prompt_bytes, lt: 16000 } }
`

func TestACapturedTrialsReviewScoresAreGolden(t *testing.T) {
	t.Parallel()
	e, diagnostics := workflowengine.CheckEval("review.eval.yaml", []byte(reviewScorersEval))
	if e == nil || len(diagnostics) > 0 {
		t.Fatalf("eval: %v", diagnostics)
	}
	facts := capturedTrialFacts()
	seeded := []any{
		map[string]any{"path": "auth/token.go", "start": 40.0, "end": 44.0, "blocking": true},
		map[string]any{"path": "cache/lru.go", "start": 10.0, "end": 12.0, "blocking": true},
		map[string]any{"path": "api/handler.go", "start": 80.0, "end": 85.0},
	}
	var lines []string
	for _, scorer := range e.Scorers {
		targets := []scoreTarget{{}}
		if scorer.At.Step != "" {
			targets = []scoreTarget{{path: "review/1/pass", attempt: &facts.view.Attempts[0]}, {path: "review/2/pass", attempt: &facts.view.Attempts[1]}}
		}
		for _, target := range targets {
			in := facts.input(facts.view, target)
			in.Roots["reference"] = map[string]any{"seeded": seeded}
			out := workflowengine.ScoreScorer(scorer, in)
			encoded, err := json.Marshal(map[string]any{"status": out.Status, "code": out.Code, "value": out.Value, "pass": out.Pass, "reason": out.Reason, "evidence": out.Evidence})
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, fmt.Sprintf("%s %s: %s", scorer.Name, orRun(target.path), encoded))
		}
	}
	assertReviewScoresGolden(t, "captured-trial", strings.Join(lines, "\n")+"\n")
}

func orRun(path string) string {
	if path == "" {
		return "run"
	}
	return path
}

func assertReviewScoresGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(reviewScoresGoldenDir, name+".golden")
	if *updateBriefs {
		if err := os.MkdirAll(reviewScoresGoldenDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (-update writes it)", path, err)
	}
	if string(want) != got {
		t.Errorf("%s differs (-update rewrites it):\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}

func TestARunWithNoReviewLoopReadsTheReviewUnknown(t *testing.T) {
	t.Parallel()
	facts := capturedTrialFacts()
	facts.review = nil
	in := facts.input(facts.view, scoreTarget{})
	if _, ok := in.Roots["review"]; ok || in.Unknown["review"] != "not_captured (no_review_loop)" {
		t.Fatalf("review root %v, unknown %q", in.Roots["review"], in.Unknown["review"])
	}
}

func TestAPassStepThatReportedNoPassOfItsOwnReadsReviewPassUnknown(t *testing.T) {
	t.Parallel()
	facts := capturedTrialFacts()
	facts.view.Steps[1].OutputsJSON = `{"state":"closed","verdict":"","pass":2,"loop_id":"rl-trial"}`
	in := facts.input(facts.view, scoreTarget{path: "review/2/pass", attempt: &facts.view.Attempts[1]})
	if in.Unknown["review.pass"] != "not_applicable (no_pass)" {
		t.Fatalf("unknown = %v", in.Unknown)
	}
	in = facts.input(facts.view, scoreTarget{path: "review/1/pass", attempt: &facts.view.Attempts[0]})
	pass, _ := in.Roots["review"].(map[string]any)["pass"].(map[string]any)
	if pass["pass"] != 1 || len(pass["blocking"].([]any)) != 2 || pass["prompt_bytes"] != 18250 {
		t.Fatalf("review.pass = %v", pass)
	}
}

// The root is read from the store: the run's newest loop, its passes and
// its findings.
func TestTheReviewRootIsReadFromTheRunsNewestLoop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := &linkFixture{t: t, db: storetest.New(t)}
	f.task("card")
	f.run("wr-1", "card", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card"}, store.ReviewLoopPR{Number: 7})
	prompt := "Review this."
	f.exec(`INSERT INTO review_loop_passes (loop_id, pass, state, verdict, prompt, started_at) VALUES (?, 1, 'posted', 'clean', ?, '2026-11-30T05:01:00Z')`, loop, prompt)
	f.exec(`INSERT INTO review_loop_findings (loop_id, id, pass, pr, severity, title, body, path, line, start_line, status) VALUES (?, 'f-1', 1, 7, 'nit', 'Name it', 'b', 'a.go', 9, 0, 'open')`, loop)
	got, err := readEvalReview(ctx, f.db, "wr-1")
	if err != nil {
		t.Fatal(err)
	}
	root := got.root
	if root["loop"] != loop || root["passes_to_approval"] != 1 || root["approved"] != true || root["prompt_bytes"] != len(prompt) {
		t.Fatalf("root = %v", root)
	}
	findings := root["findings"].([]any)
	if len(findings) != 1 || findings[0].(map[string]any)["start"] != 9 || findings[0].(map[string]any)["blocking"] != false || len(root["blocking"].([]any)) != 0 {
		t.Fatalf("findings = %v, blocking %v", findings, root["blocking"])
	}
	if none, err := readEvalReview(ctx, f.db, "wr-none"); err != nil || none != nil {
		t.Fatalf("a run with no loop: %v, %v", none, err)
	}
}

// A finding_overlap's matches and misses are kept with the score's
// evidence, beside the run.
func TestAFindingOverlapsMatchesAndMissesAreKeptAsTheScoresEvidence(t *testing.T) {
	t.Parallel()
	score := store.EvalScore{RunID: "wr-trial"}
	outcome := workflowengine.ScoreOutcome{Status: workflowengine.ScoreScored, Evidence: map[string]any{"matches": []any{}, "misses": []any{map[string]any{"reference": 0}}, "run": "not this"}}
	fillScore(&score, outcome, capturedTrialFacts(), evalReferenceRead{}, scoreTarget{})
	if score.EvidenceJSON != `{"matches":[],"misses":[{"reference":0}],"run":"wr-trial"}` {
		t.Fatalf("evidence = %s", score.EvidenceJSON)
	}
}

// Only a posted clean pass approves, as only one moves the loop to clean:
// a clean pass discarded when its head moved, or submitted and not yet
// posted, is no approval.
func TestOnlyAPostedCleanPassCountsAsTheApproval(t *testing.T) {
	t.Parallel()
	passes := []store.ReviewLoopPass{
		{LoopID: "rl", Pass: 1, State: ReviewPassDiscarded, Verdict: VerdictClean},
		{LoopID: "rl", Pass: 2, State: ReviewPassSubmitted, Verdict: VerdictClean},
	}
	root := buildEvalReview("rl", passes, nil).root
	if root["approved"] != false || root["passes_to_approval"] != nil {
		t.Fatalf("unposted clean passes: approved %v, passes_to_approval %v", root["approved"], root["passes_to_approval"])
	}
	passes = append(passes, store.ReviewLoopPass{LoopID: "rl", Pass: 3, State: ReviewPassPosted, Verdict: VerdictClean})
	root = buildEvalReview("rl", passes, nil).root
	if root["approved"] != true || root["passes_to_approval"] != 3 {
		t.Fatalf("posted clean pass 3: approved %v, passes_to_approval %v", root["approved"], root["passes_to_approval"])
	}
}

// A pure trial's run is scored with its case, so a finding_overlap
// counts the seeds of that case (LEG-1095); any other run has none.
func TestAPureTrialsRunIsScoredWithItsCase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := &linkFixture{t: t, db: storetest.New(t)}
	f.task("card")
	f.run("wr-pure", "card", "")
	f.run("wr-live", "card", "")
	if err := f.db.InsertEvalTrial(ctx, store.EvalTrial{ID: "et-1", EvalName: "e", EvalJSON: "{}", Mode: store.TrialPure,
		Status: store.EvalTrialPending, CaseName: "stack", Repeat: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.SetEvalTrialRun(ctx, "et-1", "wr-pure"); err != nil {
		t.Fatal(err)
	}
	for run, want := range map[string]string{"wr-pure": "stack", "wr-live": ""} {
		got, err := trialCaseOf(ctx, f.db, run)
		if err != nil || got != want {
			t.Fatalf("%s's case = %q, %v; want %q", run, got, err, want)
		}
	}
	facts := capturedTrialFacts()
	facts.trialCase = "stack"
	if in := facts.input(facts.view, scoreTarget{}); in.Case != "stack" {
		t.Fatalf("input case = %q", in.Case)
	}
}
