package workflow_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

// prodErrors is a subject workflow like the health check: a step with
// declared outputs inside a run that declares its own.
const prodErrors = `schema_version: 2
name: autopilot-prod-errors
title: Production errors
inputs:
  window: {type: string}
outputs:
  posted: {type: boolean, value: true}
steps:
  - id: check-errors
    title: Check errors
    type: agent.run
    with: {prompt: check}
    outputs:
      issues: {type: json}
  - id: each
    title: Each issue
    loop: {over: "${{ steps.check-errors.outputs.issues }}"}
    steps:
      - id: record
        title: Record
        type: agent.run
        with: {prompt: record}
        outputs:
          note: {type: string}
`

const liveEval = `name: prod-errors
kind: live
subject: { workflow: autopilot-prod-errors, step: check-errors }
mode: shadow
tags: [nightly, health]
variants: [{ name: baseline }, { name: chimera, profile: Fallback }]
references:
  ledger: { engram: autopilot-health, tags: [issue] }
scorers:
  - { name: issues-valid, kind: check, at: { step: check-errors }, type: pass,
      check: { schema: schemas/issues.json, of: outputs.issues } }
  - { name: used-stages, kind: trace, at: { step: check-errors }, type: pass,
      check: { count: { tool: legato/report_stage, at_least: 1 } } }
  - { name: tokens, kind: threshold, at: { step: check-errors }, type: pass,
      metric: trace.tokens.total, threshold: { lt: 2000000 } }
  - { name: operator, kind: human, at: run, type: label, labels: [good, mixed, bad], pass_labels: [good] }
budget: { trials_per_day: 2, tokens_per_day: 3000000, meter_ceiling: 70 }
`

// evalHome is a config folder with a workflows folder holding prodErrors
// and an evals folder beside it.
type evalHome struct {
	workflows, evals string
}

func newEvalHome(t *testing.T) evalHome {
	t.Helper()
	root := t.TempDir()
	home := evalHome{workflows: filepath.Join(root, "workflows"), evals: filepath.Join(root, "evals")}
	writeEvalFile(t, filepath.Join(home.workflows, "prod.workflow.yaml"), prodErrors)
	writeEvalFile(t, filepath.Join(home.evals, "schemas", "issues.json"), `{"type":"array"}`)
	return home
}

func (h evalHome) load(t *testing.T) []workflow.LoadedEval {
	t.Helper()
	folders := workflow.Folders("", filepath.Dir(h.evals)+"/workflows", nil, "")
	return workflow.LoadEvals(workflow.EvalLoad{
		Folders:   workflow.EvalFolders(folders),
		Workflows: workflow.DiscoverFolders(folders).Definitions,
	})
}

func writeEvalFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func only(t *testing.T, loaded []workflow.LoadedEval) workflow.LoadedEval {
	t.Helper()
	if len(loaded) != 1 {
		t.Fatalf("loaded %d evals, want 1: %+v", len(loaded), loaded)
	}
	return loaded[0]
}

func errorsOf(loaded workflow.LoadedEval) []string {
	var out []string
	for _, d := range loaded.Diagnostics {
		if d.Severity == workflow.SeverityError {
			out = append(out, d.Path+": "+d.Message)
		}
	}
	return out
}

func requireProblem(t *testing.T, loaded workflow.LoadedEval, path, words string) {
	t.Helper()
	if loaded.Valid {
		t.Fatalf("eval loaded as valid, want a problem at %s", path)
	}
	for _, d := range loaded.Diagnostics {
		if d.Severity == workflow.SeverityError && d.Path == path && strings.Contains(d.Message, words) {
			if d.Line == 0 {
				t.Fatalf("problem at %s has no line", path)
			}
			return
		}
	}
	t.Fatalf("no error at %s saying %q in %v", path, words, errorsOf(loaded))
}

func TestTheSpecsLiveEvalLoadsFromTheEvalsFolderBesideTheWorkflows(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"), liveEval)

	loaded := only(t, home.load(t))
	if !loaded.Valid {
		t.Fatalf("eval is not valid: %v", errorsOf(loaded))
	}
	if loaded.Name != "prod-errors" || loaded.Folder != "global" || loaded.Path != filepath.Join(home.evals, "prod-errors.eval.yaml") {
		t.Fatalf("loaded = %+v", loaded)
	}
	e := loaded.Eval
	if e.Kind != workflow.EvalLive || e.Subject.Workflow != "autopilot-prod-errors" || e.Subject.Step != "check-errors" || e.Mode != workflow.EvalModeShadow {
		t.Fatalf("eval = %+v", e)
	}
	if strings.Join(e.Tags, ",") != "nightly,health" {
		t.Fatalf("tags = %v", e.Tags)
	}
	if len(e.Variants) != 2 || !e.Variants[0].IsBaseline() || e.Variants[1].Profile != "Fallback" {
		t.Fatalf("variants = %+v", e.Variants)
	}
	if len(e.Scorers) != 4 || !e.Scorers[3].At.Run || e.Scorers[0].At.Step != "check-errors" {
		t.Fatalf("scorers = %+v", e.Scorers)
	}
	if e.Budget == nil || e.Budget.MeterCeiling != 70 || e.Budget.TrialsPerDay != 2 {
		t.Fatalf("budget = %+v", e.Budget)
	}
	if !strings.HasPrefix(loaded.Digest, "sha256:") || len(loaded.ScorerDigests) != 4 {
		t.Fatalf("digests = %q %v", loaded.Digest, loaded.ScorerDigests)
	}
}

func TestAnUnknownStepPathOrCheckKindIsRefusedAtLoad(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, from, to, path, words string
	}{
		{"subject step", "step: check-errors }", "step: check-everything }", "subject.step", `step "check-everything" is not in the subject workflow`},
		{"scorer step", "at: { step: check-errors }, type: pass,\n      check: { schema", "at: { step: nope }, type: pass,\n      check: { schema", "scorers[0].at.step", `step "nope"`},
		{"output path", "of: outputs.issues", "of: outputs.issuez", "scorers[0].check.of", `declares no output "issuez"`},
		{"check kind", "kind: check, at", "kind: regex, at", "scorers[0].kind", "kind must be one of"},
		{"subject workflow", "workflow: autopilot-prod-errors,", "workflow: autopilot-nothing,", "subject.workflow", `workflow "autopilot-nothing" is not found`},
		{"human type", "kind: human, at: run, type: label, labels: [good, mixed, bad], pass_labels: [good]", "kind: human, at: run, type: ratio", "scorers[3].type", "a human scorer's type is label or pass"},
		{"check form", "check: { schema: schemas/issues.json, of: outputs.issues }", "check: { regex: x }", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := newEvalHome(t)
			if !strings.Contains(liveEval, c.from) {
				t.Fatalf("liveEval has no %q", c.from)
			}
			writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"), strings.Replace(liveEval, c.from, c.to, 1))
			loaded := only(t, home.load(t))
			if c.path == "" {
				if loaded.Valid || loaded.Eval != nil {
					t.Fatalf("an unknown check key decoded: %+v", loaded)
				}
				return
			}
			requireProblem(t, loaded, c.path, c.words)
		})
	}
}

func TestAStepScorerReadsALoopStepsOutputsAndTheRunsOwn(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "loop.eval.yaml"), `name: loop
kind: live
subject: { workflow: autopilot-prod-errors }
scorers:
  - { name: noted, kind: check, at: { step: record }, type: pass, check: { field: outputs.note, empty: false } }
  - { name: posted, kind: check, at: run, type: pass, check: { field: outputs.posted, equals: true } }
  - { name: window, kind: check, at: run, type: pass, check: { field: inputs.window, exists: true } }
  - { name: issues, kind: check, at: run, type: amount, unit: count, check: { count: { of: steps.check-errors.outputs.issues, at_least: 1 } } }
`)
	if loaded := only(t, home.load(t)); !loaded.Valid {
		t.Fatalf("eval is not valid: %v", errorsOf(loaded))
	}
}

func TestEditingAScorerChangesOnlyItsDigestAndTheEvals(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	path := filepath.Join(home.evals, "prod-errors.eval.yaml")
	writeEvalFile(t, path, liveEval)
	before := only(t, home.load(t))
	workflowBefore := workflow.Digest(workflow.DiscoverPaths(home.workflows).Definitions[0])

	writeEvalFile(t, path, strings.Replace(liveEval, "lt: 2000000", "lt: 1500000", 1))
	after := only(t, home.load(t))
	if after.Digest == before.Digest {
		t.Fatal("the eval digest did not change")
	}
	for name, digest := range before.ScorerDigests {
		if changed := after.ScorerDigests[name] != digest; changed != (name == "tokens") {
			t.Fatalf("scorer %s digest changed = %v", name, changed)
		}
	}
	if workflow.Digest(workflow.DiscoverPaths(home.workflows).Definitions[0]) != workflowBefore {
		t.Fatal("the workflow's digest changed")
	}

	// Reformatting the file changes nothing: the digest is of the
	// normalized definition.
	writeEvalFile(t, path, "# a comment\n"+strings.Replace(liveEval, "kind: live", "kind:    live", 1))
	if again := only(t, home.load(t)); again.Digest != before.Digest {
		t.Fatal("a comment changed the eval digest")
	}

	// A schema's content is part of its scorer's digest.
	writeEvalFile(t, filepath.Join(home.evals, "schemas", "issues.json"), `{"type":"object"}`)
	schema := only(t, home.load(t))
	if schema.ScorerDigests["issues-valid"] == before.ScorerDigests["issues-valid"] || schema.ScorerDigests["operator"] != before.ScorerDigests["operator"] {
		t.Fatalf("schema edit: %v vs %v", schema.ScorerDigests, before.ScorerDigests)
	}
}

func TestALaterEvalsFolderWinsByNameAndNamesWhatItReplaces(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	project := t.TempDir()
	projectWorkflows := filepath.Join(project, ".legato", "workflows")
	writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"), liveEval)
	writeEvalFile(t, filepath.Join(project, ".legato", "evals", "prod.eval.yaml"), strings.Replace(liveEval, "tags: [nightly, health]", "tags: [project]", 1))
	writeEvalFile(t, filepath.Join(project, ".legato", "evals", "schemas", "issues.json"), `{}`)

	folders := workflow.EvalFolders(workflow.Folders("", home.workflows, nil, projectWorkflows))
	loaded := only(t, workflow.LoadEvals(workflow.EvalLoad{Folders: folders, Workflows: workflow.DiscoverPaths(home.workflows).Definitions}))
	if loaded.Folder != "project" || loaded.Eval.Tags[0] != "project" || !loaded.Valid {
		t.Fatalf("loaded = %+v %v", loaded, errorsOf(loaded))
	}
	if len(loaded.Shadows) != 1 || loaded.Shadows[0] != filepath.Join(home.evals, "prod-errors.eval.yaml") {
		t.Fatalf("shadows = %v", loaded.Shadows)
	}
}

func TestAnEvalThatDoesNotDecodeIsListedByItsFileName(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "broken.eval.yaml"), "name: [\n")
	writeEvalFile(t, filepath.Join(home.evals, "notes.yaml"), "not an eval")
	loaded := only(t, home.load(t))
	if loaded.Name != "broken" || loaded.Valid || loaded.Eval != nil || len(loaded.Errors()) == 0 {
		t.Fatalf("loaded = %+v", loaded)
	}
}

func TestCommandReferencesComeOnlyFromTheXDGEvalsFolder(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	project := t.TempDir()
	withCommand := strings.Replace(liveEval, "ledger: { engram: autopilot-health, tags: [issue] }", "ledger: { engram: autopilot-health, tags: [issue] }\n  insights: { command: az monitor app-insights query }", 1)
	writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"), withCommand)
	if loaded := only(t, home.load(t)); !loaded.Valid {
		t.Fatalf("a command reference in the XDG folder is refused: %v", errorsOf(loaded))
	}

	writeEvalFile(t, filepath.Join(project, ".legato", "evals", "prod-errors.eval.yaml"), withCommand)
	writeEvalFile(t, filepath.Join(project, ".legato", "evals", "schemas", "issues.json"), `{}`)
	folders := workflow.EvalFolders(workflow.Folders("", home.workflows, nil, filepath.Join(project, ".legato", "workflows")))
	loaded := only(t, workflow.LoadEvals(workflow.EvalLoad{Folders: folders, Workflows: workflow.DiscoverPaths(home.workflows).Definitions}))
	requireProblem(t, loaded, "references.insights.command", "XDG")
}

func TestRotateListsABaselineAndAWorkflowHasOneRotateEval(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	rotate := strings.Replace(liveEval, "mode: shadow", "mode: rotate", 1)
	writeEvalFile(t, filepath.Join(home.evals, "a.eval.yaml"), strings.Replace(rotate, "variants: [{ name: baseline }, ", "variants: [", 1))
	requireProblem(t, only(t, home.load(t)), "variants", "rotate needs a baseline")

	writeEvalFile(t, filepath.Join(home.evals, "a.eval.yaml"), rotate)
	if loaded := only(t, home.load(t)); !loaded.Valid {
		t.Fatalf("rotate with a baseline is refused: %v", errorsOf(loaded))
	}
	writeEvalFile(t, filepath.Join(home.evals, "b.eval.yaml"), strings.Replace(rotate, "name: prod-errors", "name: prod-errors-2", 1))
	loaded := home.load(t)
	if len(loaded) != 2 {
		t.Fatalf("loaded %d", len(loaded))
	}
	for _, l := range loaded {
		requireProblem(t, l, "mode", "at most one rotate eval per workflow")
	}
}

func TestScheduleCasesRepeatsAndInlineStepsArePureEvalsOnly(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	for field, text := range map[string]string{
		"schedule": "schedule: { every: daily, at: \"02:00\" }\n",
		"cases":    "cases: [{ name: one, fixture: { files: fx } }]\n",
		"repeats":  "repeats: 3\n",
	} {
		writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"), liveEval+text)
		requireProblem(t, only(t, home.load(t)), field, "")
	}
}

const pureEval = `name: follows-instructions
kind: pure
tags: [nightly]
subject:
  inputs:
    goal: {type: string, required: true}
  steps:
    - id: work
      title: Work
      type: agent.run
      with: {prompt: "${{ workflow.inputs.goal }}"}
      outputs:
        summary: {type: string}
  step: work
variants: [{ name: baseline }, { name: other, agent: some-tool, tier: fast }]
cases:
  - name: small
    inputs: { goal: tidy the readme }
    fixture:
      files: fixtures/small
      task: { title: Tidy the readme, notes: [be brief] }
      knowledge: [{ path: guide.md, text: "# Guide" }]
      reeve: [{ match: readme, text: Keep it short }, { default: true, text: Use your judgement }]
repeats: 2
schedule: { every: daily, at: "02:00" }
scorers:
  - { name: summarized, kind: check, at: { step: work }, type: pass, check: { field: outputs.summary, empty: false } }
  - { name: asked, kind: trace, at: { step: work }, type: pass, check: { count: { tool: legato/message_reeve, at_least: 1 } } }
  - { name: first, kind: trace, at: { step: work }, type: pass, check: { order: { tools: [knowledge/knowledge_search, legato/show_artifact] } } }
  - { name: slop, kind: skill_check, at: run, type: pass, skill: clean-ui, script: scripts/slop-scan.sh }
  - { name: judged, kind: model, at: run, type: ratio, threshold: { gt: 0.8 }, rubric: prompts/rubric.md, sees: [outputs, trace.summary], judge: { agent: some-tool, tier: deep, blind: full }, samples: 3, calibrates: operator }
  - { name: operator, kind: human, at: run, type: label, labels: [good, bad], pass_labels: [good] }
budget: { trials_per_day: 4, tokens_per_week: 9000000, scorer_tokens_per_day: 100000 }
`

func TestAPureEvalDefinesItsSubjectsStepsInline(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "pure.eval.yaml"), pureEval)
	writeEvalFile(t, filepath.Join(home.evals, "fixtures", "small", "README.md"), "# readme")
	writeEvalFile(t, filepath.Join(home.evals, "prompts", "rubric.md"), "Score it.")
	loaded := only(t, home.load(t))
	if !loaded.Valid {
		t.Fatalf("pure eval is not valid: %v", errorsOf(loaded))
	}
	e := loaded.Eval
	subject := e.SubjectDefinition(nil)
	if subject.Source != "eval:"+loaded.Path || len(subject.Steps) != 1 {
		t.Fatalf("subject = %+v", subject)
	}
	if e.ScheduleCatchUp() != workflow.CatchUpSkip || e.Repeats != 2 || e.Cases[0].Fixture.Reeve[1].Default != true {
		t.Fatalf("eval = %+v", e)
	}

	// The inline steps are checked as a workflow's.
	writeEvalFile(t, filepath.Join(home.evals, "pure.eval.yaml"), strings.Replace(pureEval, "workflow.inputs.goal", "workflow.inputs.gaol", 1))
	requireProblem(t, only(t, home.load(t)), "subject.steps[0].with.prompt", "gaol")

	// A case gives every required input, and only declared ones.
	writeEvalFile(t, filepath.Join(home.evals, "pure.eval.yaml"), strings.Replace(pureEval, "inputs: { goal: tidy the readme }", "inputs: { aim: x }", 1))
	requireProblem(t, only(t, home.load(t)), "cases[0].inputs.aim", "not declared")

	// The fixture's files are beside the eval.
	writeEvalFile(t, filepath.Join(home.evals, "pure.eval.yaml"), strings.Replace(pureEval, "files: fixtures/small", "files: fixtures/large", 1))
	requireProblem(t, only(t, home.load(t)), "cases[0].fixture.files", "not beside the eval")
}

func TestVariantsAreAnAgentWithATierOrModelOrAProfile(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "fixtures", "small", "README.md"), "# readme")
	writeEvalFile(t, filepath.Join(home.evals, "prompts", "rubric.md"), "Score it.")
	// An agent alone is its tool on its default model; with a model, that
	// model (LEG-1031).
	for _, variant := range []string{
		"{ name: other, agent: some-tool }",
		"{ name: other, agent: chimera, model: manticore/sol }",
		"{ name: other, agent: some-tool, account: work, model: m }",
	} {
		writeEvalFile(t, filepath.Join(home.evals, "pure.eval.yaml"), strings.Replace(pureEval, "{ name: other, agent: some-tool, tier: fast }", variant, 1))
		if loaded := only(t, home.load(t)); !loaded.Valid {
			t.Fatalf("%s is refused: %v", variant, errorsOf(loaded))
		}
	}
	writeEvalFile(t, filepath.Join(home.evals, "pure.eval.yaml"), strings.Replace(pureEval, "{ name: other, agent: some-tool, tier: fast }", "{ name: other, agent: chimera, model: manticore/sol }", 1))
	if v := only(t, home.load(t)).Eval.Variants[1]; v.Model != "manticore/sol" || v.IsBaseline() {
		t.Fatalf("variant = %+v", v)
	}
	for variant, path := range map[string]string{
		"{ name: other, tier: fast }":                            "variants[1].tier",
		"{ name: other, model: manticore/sol }":                  "variants[1].model",
		"{ name: other, agent: some-tool, tier: f, model: m }":   "variants[1].model",
		"{ name: other, agent: some-tool, model: \"a model\" }":  "variants[1].model",
		"{ name: other, profile: p, model: m }":                  "variants[1]",
		"{ name: other, agent: some-tool, tier: f, profile: p }": "variants[1]",
		"{ name: other, account: work }":                         "variants[1].account",
		"{ name: baseline, profile: p }":                         "variants[1].name",
	} {
		writeEvalFile(t, filepath.Join(home.evals, "pure.eval.yaml"), strings.Replace(pureEval, "{ name: other, agent: some-tool, tier: fast }", variant, 1))
		requireProblem(t, only(t, home.load(t)), path, "")
	}
}

func TestAServiceCheckAddsItsDiagnosticsAnchoredInTheFile(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"), liveEval)
	folders := workflow.Folders("", home.workflows, nil, "")
	loaded := only(t, workflow.LoadEvals(workflow.EvalLoad{
		Folders:   workflow.EvalFolders(folders),
		Workflows: workflow.DiscoverFolders(folders).Definitions,
		Checks: []workflow.EvalCheck{func(e *workflow.Eval) []workflow.Diagnostic {
			return []workflow.Diagnostic{e.Diagnostic(workflow.SeverityError, "variants[1].profile", "profile Fallback is not configured")}
		}},
	}))
	requireProblem(t, loaded, "variants[1].profile", "not configured")
	if d := loaded.Errors()[0]; d.Line != 6 {
		t.Fatalf("line = %d, want 6", d.Line)
	}
}

func TestAnEvalsJSONRoundTripsForATrialsSnapshot(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"), liveEval)
	loaded := only(t, home.load(t))
	data, err := json.Marshal(loaded.Eval)
	if err != nil {
		t.Fatal(err)
	}
	var back workflow.Eval
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if !back.Scorers[3].At.Run || back.Scorers[0].At.Step != "check-errors" || back.Scorers[2].Threshold.LT == nil {
		t.Fatalf("round trip = %+v", back.Scorers)
	}
}

func TestControlledPureSession(t *testing.T) {
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "fixtures", "small", "README.md"), "start")
	for _, tc := range []struct {
		session string
		valid   bool
	}{
		{"context_window: 524288, checkpoints: [{compact: true, reopen: true, prompt: resume}], verify: {answer.txt: yes}", true},
		{"context_window: 0", false}, {"checkpoints: [{compact: true}]", false}, {"verify: {../answer: x}", false},
	} {
		writeEvalFile(t, filepath.Join(home.evals, "prompts", "rubric.md"), "Score it.")
		source := strings.Replace(pureEval, "tier: fast", "session: {"+tc.session+"}", 1)
		source = strings.Replace(source, "      outputs:\n        summary: {type: string}\n", "", 1)
		source = strings.Replace(source, "field: outputs.summary", "field: inputs.goal", 1)
		writeEvalFile(t, filepath.Join(home.evals, "pure.eval.yaml"), source)
		got := only(t, home.load(t))
		if got.Valid != tc.valid {
			t.Errorf("%s: valid %v: %v", tc.session, got.Valid, errorsOf(got))
		}
	}
}
