package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// evalInstance is an instance whose XDG folder holds a workflow, health,
// and an evals folder with a valid eval of it and one naming a step it
// lacks.
func evalInstance(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legato.db")
	cfgPath := filepath.Join(dir, "config.yaml")
	files := map[string]string{
		"config.yaml":                    "db:\n  path: " + dbPath + "\ndata_dir: " + filepath.Join(dir, "data") + "\n",
		"workflows/health.workflow.yaml": "schema_version: 2\nname: health\ntitle: Health\nsteps:\n  - {id: check, title: Check, type: agent.run, with: {prompt: check}}\n",
		"evals/health.eval.yaml":         "name: health\nkind: live\nsubject: { workflow: health, step: check }\ntags: [nightly]\nscorers:\n  - { name: operator, kind: human, at: run, type: pass }\n",
		"evals/lost.eval.yaml":           "name: lost\nkind: live\nsubject: { workflow: health, step: gone }\nscorers:\n  - { name: operator, kind: human, at: run, type: pass }\n",
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LEGATO_CONFIG", cfgPath)
	t.Chdir(dir)
	storetest.CopyTo(t, dbPath)
	return dir
}

func TestEvalValidateReportsEachEvalsProblemsAndFails(t *testing.T) {
	dir := evalInstance(t)
	var code int
	stderr := captureStderr(t, func() { code = runCLI([]string{"eval", "validate"}) })
	if code != exitUsage || !strings.Contains(stderr, `lost.eval.yaml:3:36: error: step "gone" is not in the subject workflow`) || !strings.Contains(stderr, "health: valid") {
		t.Fatalf("code %d, stderr:\n%s", code, stderr)
	}

	out := captureStdout(t, func() int {
		return runCLI([]string{"eval", "validate", filepath.Join(dir, "evals", "health.eval.yaml"), "--json"})
	})
	var got struct {
		OK   bool `json:"ok"`
		Data struct {
			Evals []struct {
				Name  string `json:"name"`
				Valid bool   `json:"valid"`
			} `json:"evals"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || !got.OK || len(got.Data.Evals) != 1 || !got.Data.Evals[0].Valid {
		t.Fatalf("output = %s (%v)", out, err)
	}
}

func TestEvalListAndShow(t *testing.T) {
	evalInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"eval", "list", "--tag", "nightly"}) })
	if !strings.HasPrefix(out, "health  ok\n  live of health (step check); tags nightly\n") || strings.Contains(out, "lost") {
		t.Fatalf("list =\n%s", out)
	}
	out = captureStdout(t, func() int { return runCLI([]string{"eval", "show", "lost", "--json"}) })
	var got struct {
		Data struct {
			Eval struct {
				Valid  bool `json:"valid"`
				Errors []struct {
					Path string `json:"path"`
				} `json:"errors"`
			} `json:"eval"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Data.Eval.Valid || got.Data.Eval.Errors[0].Path != "subject.step" {
		t.Fatalf("show = %s (%v)", out, err)
	}
	if code := runCLI([]string{"eval", "show", "nothing"}); code != exitNotFound {
		t.Fatalf("show nothing = %d", code)
	}
}

// The import reads a scratch instance's database and the transcripts under
// the home the test binary isolates: it fills an ended Claude Code
// execution's calls, says what it read, and a second run adds nothing.
func TestEvalImportToolCallsFillsAnEndedExecution(t *testing.T) {
	dir := evalInstance(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	session := filepath.Join(home, ".claude", "projects", "-eval-import", "session.jsonl")
	if err := os.MkdirAll(filepath.Dir(session), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(session, []byte(`{"type":"assistant","timestamp":"2026-11-06T02:00:02Z","isSidechain":false,"message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]}}
{"type":"user","timestamp":"2026-11-06T02:00:03Z","isSidechain":false,"message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"a"}]}}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.New(filepath.Join(dir, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	started := time.Date(2026, 11, 6, 2, 0, 0, 0, time.UTC)
	ended := started.Add(time.Hour)
	if err := db.CreateExecution(ctx, store.Execution{ID: "ex-import", Kind: store.ExecutionInteractive, Status: store.ExecutionSucceeded,
		AgentKind: "claude-code", StartedAt: started, EndedAt: &ended}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddUsageTranscript(ctx, session, "ex-import", "", started); err != nil {
		t.Fatal(err)
	}
	db.Close()

	type importOutput struct {
		OK   bool                         `json:"ok"`
		Data service.ToolCallImportReport `json:"data"`
	}
	run := func() importOutput {
		out := captureStdout(t, func() int { return runCLI([]string{"eval", "import-tool-calls", "--json"}) })
		var got importOutput
		if err := json.Unmarshal([]byte(out), &got); err != nil || !got.OK {
			t.Fatalf("output = %s (%v)", out, err)
		}
		return got
	}
	first := run()
	if first.Data.ExecutionsFilled != 1 || first.Data.CallsAdded != 1 || first.Data.TranscriptsRead != 1 {
		t.Fatalf("first import = %+v", first.Data)
	}
	if second := run(); second.Data.CallsAdded != 0 || second.Data.ExecutionsFilled != 1 {
		t.Fatalf("second import = %+v", second.Data)
	}
	text := captureStdout(t, func() int { return runCLI([]string{"eval", "import-tool-calls"}) })
	if !strings.Contains(text, "1 execution filled") {
		t.Fatalf("text = %s", text)
	}
}

func TestEvalTraceGivesARunsTraceAndFailsForAnUnknownRun(t *testing.T) {
	dir := evalInstance(t)
	ctx := context.Background()
	db, err := store.New(filepath.Join(dir, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CreateWorkflowRun(ctx, store.WorkflowRun{ID: "run-1", WorkflowName: "health", WorkflowTitle: "Health", DefinitionJSON: "{}", InputsJSON: "{}", Status: "running"},
		[]store.WorkflowStep{{RunID: "run-1", Path: "check", StepID: "check", Title: "Check", ExecutorType: "agent.run", DefinitionJSON: "{}", ResolvedInputsJSON: "{}", OutputsJSON: "{}", Status: "pending"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.StartWorkflowStepAttempt(ctx, store.WorkflowStepAttempt{ID: "att-1", RunID: "run-1", Path: "check", StepID: "check", AttemptNumber: 1, ExecutorType: "agent.run", Status: "running"}, "{}"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	out := captureStdout(t, func() int { return runCLI([]string{"eval", "trace", "run-1", "--json"}) })
	var got struct {
		OK   bool `json:"ok"`
		Data struct {
			RunID string `json:"run_id"`
			Steps []struct {
				Attempts []struct {
					WallMS struct {
						Coverage struct{ State string } `json:"coverage"`
					} `json:"wall_ms"`
					Tokens struct {
						Value    any                            `json:"value"`
						Coverage struct{ State, Reason string } `json:"coverage"`
					} `json:"tokens"`
				} `json:"attempts"`
			} `json:"steps"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || !got.OK || got.Data.RunID != "run-1" || len(got.Data.Steps) != 1 {
		t.Fatalf("trace = %s (%v)", out, err)
	}
	attempt := got.Data.Steps[0].Attempts[0]
	if attempt.WallMS.Coverage.State != "captured" || attempt.Tokens.Value != nil || attempt.Tokens.Coverage.State != "not_applicable" {
		t.Fatalf("attempt = %+v", attempt)
	}
	text := captureStdout(t, func() int { return runCLI([]string{"eval", "trace", "run-1"}) })
	if !strings.Contains(text, "attempt 1  running") || !strings.Contains(text, "tokens not applicable (no_agent)") {
		t.Fatalf("text =\n%s", text)
	}
	if code := runCLI([]string{"eval", "trace", "nothing"}); code != exitNotFound {
		t.Fatalf("trace nothing = %d", code)
	}
}

// AC 48 and 49 through the real adapters: a judge on a tool that does not
// report the Judge capability, and a fully blind judge required of a tool
// that is only partly blind, each fail validate with the reason, while a
// fully blind tool's judge loads.
func TestEvalValidateChecksAJudgesToolByItsCapability(t *testing.T) {
	dir := evalInstance(t)
	judged := func(judge string) string {
		return "name: judged\nkind: live\nsubject: { workflow: health, step: check }\nscorers:\n  - { name: judged, kind: model, at: run, type: ratio, rubric: rubric.md, sees: [outputs], judge: " + judge + " }\n"
	}
	for name, data := range map[string]string{
		"rubric.md":         "Judge it.\n",
		"codex.eval.yaml":   strings.Replace(judged("{ agent: codex, tier: deep }"), "name: judged", "name: on-codex", 1),
		"partial.eval.yaml": strings.Replace(judged("{ agent: chimera, tier: deep, blind: full }"), "name: judged", "name: needs-full", 1),
		"full.eval.yaml":    strings.Replace(judged("{ agent: claude-code, tier: deep, blind: full }"), "name: judged", "name: fully-blind", 1),
	} {
		if err := os.WriteFile(filepath.Join(dir, "evals", name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var code int
	stderr := captureStderr(t, func() { code = runCLI([]string{"eval", "validate"}) })
	for _, want := range []string{
		"codex cannot judge: its adapter does not report the Judge capability",
		"requires a fully blind judge, but chimera is only partly blind (state_folders_visible)",
		"fully-blind: valid",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if code != exitUsage {
		t.Errorf("code %d", code)
	}
}

// LEG-1031: a variant may name its agent tool alone (its default model),
// or with a model; a tool Legato cannot start is refused by name.
func TestEvalValidateTakesAVariantsToolAloneOrWithAModel(t *testing.T) {
	dir := evalInstance(t)
	variants := func(name, list string) string {
		return "name: " + name + "\nkind: live\nmode: shadow\nsubject: { workflow: health, step: check }\nvariants:\n" + list + "scorers:\n  - { name: operator, kind: human, at: run, type: pass }\n"
	}
	for name, data := range map[string]string{
		"tools.eval.yaml": variants("compare-tools", "  - { name: baseline }\n  - { name: claude-code, agent: claude-code }\n  - { name: chimera, agent: chimera, model: manticore/sol }\n  - { name: antigravity, agent: antigravity }\n"),
		"gone.eval.yaml":  variants("unknown-tool", "  - { name: baseline }\n  - { name: other, agent: no-such-tool }\n"),
	} {
		if err := os.WriteFile(filepath.Join(dir, "evals", name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var code int
	stderr := captureStderr(t, func() { code = runCLI([]string{"eval", "validate"}) })
	for _, want := range []string{"compare-tools: valid", `"no-such-tool" is not an agent tool Legato can start`} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	if code != exitUsage {
		t.Errorf("code %d", code)
	}
}

// AC 12: legato eval score prints the count first, scores each run of the
// window, and a second call changes nothing.
func TestEvalScoreRescoresTheRunsOfAWindowOnce(t *testing.T) {
	dir := evalInstance(t)
	for name, data := range map[string]string{
		"workflows/posted.workflow.yaml": "schema_version: 2\nname: posted\ntitle: Posted\noutputs:\n  posted: {type: boolean, value: true}\nsteps:\n  - {id: post, title: Post, type: agent.run, with: {prompt: post}}\n",
		"evals/posted.eval.yaml":         "name: posted\nkind: live\nsubject: { workflow: posted }\nscorers:\n  - { name: posted, kind: check, at: run, type: pass, check: { field: outputs.posted, equals: true } }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	db, err := store.New(filepath.Join(dir, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	for id, ended := range map[string]string{"run-in": "2026-11-15 12:00:00", "run-out": "2026-10-01 12:00:00"} {
		if err := db.CreateWorkflowRun(ctx, store.WorkflowRun{ID: id, WorkflowName: "posted", WorkflowTitle: "Posted", DefinitionJSON: "{}", InputsJSON: "{}", OutputsJSON: `{"posted": true}`, Status: "succeeded"},
			[]store.WorkflowStep{{RunID: id, Path: "post", StepID: "post", Title: "Post", ExecutorType: "agent.run", DefinitionJSON: "{}", ResolvedInputsJSON: "{}", OutputsJSON: "{}", Status: "succeeded"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.DB().Exec(`UPDATE workflow_runs SET status = 'succeeded', outputs_json = '{"posted": true}', completed_at = ? WHERE id = ?`, ended, id); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	text := captureStdout(t, func() int {
		return runCLI([]string{"eval", "score", "posted", "--since", "2026-11-10", "--until", "2026-11-20"})
	})
	plan, wrote, _ := strings.Cut(text, "Wrote")
	if !strings.Contains(plan, "1 run") || !strings.Contains(plan, "Will write 1 score") || !strings.Contains(wrote, "1 scored") {
		t.Fatalf("first score =\n%s", text)
	}
	out := captureStdout(t, func() int {
		return runCLI([]string{"eval", "score", "posted", "--since", "2026-11-10", "--until", "2026-11-20", "--json"})
	})
	var got struct {
		OK   bool                      `json:"ok"`
		Data service.EvalRescoreResult `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || !got.OK || got.Data.Plan.Runs != 1 || got.Data.Plan.Scores != 0 || got.Data.Plan.Kept != 1 || got.Data.Scored != 0 {
		t.Fatalf("second score = %s (%v)", out, err)
	}
	if code := runCLI([]string{"eval", "score", "nothing"}); code != exitNotFound {
		t.Fatalf("score nothing = %d", code)
	}
	if code := runCLI([]string{"eval", "score", "posted", "--since", "someday"}); code != exitUsage {
		t.Fatalf("score with a bad since = %d", code)
	}
}

// legato eval show lists a shadow eval's trials with their state and
// reason (LEG-919); since LEG-922 its shadows start, so it says nothing of
// a gate.
func TestEvalShowListsAShadowEvalsTrials(t *testing.T) {
	dir := evalInstance(t)
	shadowEval := "name: shadowed\nkind: live\nsubject: { workflow: health, step: check }\nmode: shadow\nvariants: [{ name: baseline }, { name: fallback, profile: Fallback }]\nscorers:\n  - { name: operator, kind: human, at: run, type: pass }\n"
	if err := os.WriteFile(filepath.Join(dir, "evals", "shadowed.eval.yaml"), []byte(shadowEval), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.New(filepath.Join(dir, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InsertEvalTrial(context.Background(), store.EvalTrial{ID: "et-1", EvalName: "shadowed", EvalJSON: "{}", EvalDigest: "d",
		Mode: store.TrialShadow, VariantName: "fallback", PrimaryRunID: "wr-1", Status: store.EvalTrialSkipped, Reason: service.EvalSkipSandboxOff}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	text := captureStdout(t, func() int { return runCLI([]string{"eval", "show", "shadowed"}) })
	if strings.Contains(text, service.ShadowStartDisabledNote) || !strings.Contains(text, "et-1  shadow fallback  skipped (sandbox_off)  shadow of wr-1") {
		t.Fatalf("show =\n%s", text)
	}
	out := captureStdout(t, func() int { return runCLI([]string{"eval", "show", "shadowed", "--json"}) })
	var got struct {
		Data struct {
			ShadowStart string `json:"shadow_start"`
			Trials      []struct {
				ID, Status, Reason string
			} `json:"trials"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Data.ShadowStart != "" || len(got.Data.Trials) != 1 || got.Data.Trials[0].Reason != "sandbox_off" {
		t.Fatalf("show --json = %s (%v)", out, err)
	}
}

// legato eval run makes a pure eval's cells, interleaved by repeat; --tag
// runs every pure eval with the tag; a live eval does not run.
func TestEvalRunMakesAPureEvalsCells(t *testing.T) {
	dir := evalInstance(t)
	pure := "name: tidy\nkind: pure\ntags: [nightly]\nsubject:\n  steps:\n    - {id: work, title: Work, type: agent.run, with: {prompt: tidy}}\n  step: work\n" +
		"cases:\n  - { name: small, fixture: { files: fixtures/small } }\n  - { name: large, fixture: { files: fixtures/small } }\nrepeats: 2\n" +
		"scorers:\n  - { name: operator, kind: human, at: run, type: pass }\n"
	for name, data := range map[string]string{"evals/tidy.eval.yaml": pure, "evals/fixtures/small/README.md": "app\n"} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	text := captureStdout(t, func() int { return runCLI([]string{"eval", "run", "tidy"}) })
	if !strings.HasPrefix(text, "tidy: 4 cells, pending\n") || !strings.Contains(text, "large · (no variant) #2") {
		t.Fatalf("run =\n%s", text)
	}
	out := captureStdout(t, func() int { return runCLI([]string{"eval", "run", "--tag", "nightly", "--json"}) })
	var got struct {
		Data struct {
			Runs []struct {
				Eval  string `json:"eval"`
				Cells []struct {
					Case    string `json:"case"`
					Variant string `json:"variant"`
					Repeat  int    `json:"repeat"`
					Status  string `json:"status"`
				} `json:"cells"`
			} `json:"runs"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Data.Runs) != 1 || got.Data.Runs[0].Eval != "tidy" || len(got.Data.Runs[0].Cells) != 4 {
		t.Fatalf("run --tag = %s (%v)", out, err)
	}
	if c := got.Data.Runs[0].Cells; c[1].Case != "large" || c[1].Repeat != 1 || c[2].Case != "small" || c[2].Repeat != 2 || c[0].Status != store.EvalTrialPending {
		t.Fatalf("cells = %+v", c)
	}
	var code int
	captureStderr(t, func() { code = runCLI([]string{"eval", "run", "health"}) })
	if code != exitUsage {
		t.Fatalf("running a live eval exited %d", code)
	}
}
