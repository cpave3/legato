package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// The repository's own review eval (LEG-1095): .legato/evals holds
// review-presets, a pure eval of review-loop comparing legato-v1 and
// scoped on fixtures built from this repository's past pull requests.

// repositoryRoot is this checkout's root.
func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// reviewPresetsProject is a Legato run from a project folder holding a
// copy of the repository's .legato/evals, as it is when run from a
// checkout of this repository.
func reviewPresetsProject(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "project", ".legato", "evals"), os.DirFS(filepath.Join(repositoryRoot(t), ".legato", "evals"))); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "legato.db")
	cfg := "db:\n  path: " + dbPath + "\ndata_dir: " + filepath.Join(dir, "data") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_CONFIG", filepath.Join(dir, "config.yaml"))
	t.Chdir(filepath.Join(dir, "project"))
	storetest.CopyTo(t, dbPath)
}

// AC: the eval loads with the real load checks (the subject, the review
// paths, the reference, the variants' presets) with no error and no
// warning, so it stays valid as the engine changes.
func TestTheRepositorysReviewEvalValidates(t *testing.T) {
	reviewPresetsProject(t)
	var code int
	out := captureStdout(t, func() int {
		code = runCLI([]string{"eval", "validate", "--json"})
		return code
	})
	var got struct {
		OK   bool `json:"ok"`
		Data struct {
			Evals []service.EvalSummary `json:"evals"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || !got.OK || code != 0 {
		t.Fatalf("validate exited %d: %s (%v)", code, out, err)
	}
	if len(got.Data.Evals) != 1 {
		t.Fatalf("evals = %+v", got.Data.Evals)
	}
	e := got.Data.Evals[0]
	if e.Name != "review-presets" || !e.Valid || len(e.Errors) > 0 || len(e.Warnings) > 0 {
		t.Fatalf("%s: valid %v, errors %+v, warnings %+v", e.Name, e.Valid, e.Errors, e.Warnings)
	}
}

// AC (as far as it runs without a model): legato eval run makes a cell of
// each case under each preset, so the scorecard has a row for both.
func TestRunningTheRepositorysReviewEvalMakesACellOfEachCaseUnderBothPresets(t *testing.T) {
	reviewPresetsProject(t)
	out := captureStdout(t, func() int { return runCLI([]string{"eval", "run", "review-presets", "--json"}) })
	var got struct {
		Data struct {
			Runs []struct {
				Cells []struct {
					Case    string `json:"case"`
					Variant string `json:"variant"`
					Status  string `json:"status"`
				} `json:"cells"`
			} `json:"runs"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Data.Runs) != 1 {
		t.Fatalf("run = %s (%v)", out, err)
	}
	var cells []string
	for _, c := range got.Data.Runs[0].Cells {
		cells = append(cells, c.Case+" "+c.Variant+" "+c.Status)
	}
	want := "workflow-agents legato-v1 pending,workflow-agents scoped pending,weakened-test legato-v1 pending,weakened-test scoped pending"
	if strings.Join(cells, ",") != want {
		t.Fatalf("cells = %v, want %s", cells, want)
	}
}

// reviewPresetsEval is the eval file as the engine reads it.
func reviewPresetsEval(t *testing.T) *workflowengine.Eval {
	t.Helper()
	path := filepath.Join(repositoryRoot(t), ".legato", "evals", "review-presets.eval.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	e, diagnostics := workflowengine.CheckEval(path, data)
	if e == nil || len(diagnostics) > 0 {
		t.Fatalf("review-presets: %v", diagnostics)
	}
	return e
}

// What the eval asks for: both presets, and among its fixtures a seeded
// bug, a generated file, a lockfile, a weakened test and a second push,
// every seeded finding in a case's pull requests.
func TestTheRepositorysReviewEvalComparesTheTwoPresetsOnItsSeededFixtures(t *testing.T) {
	t.Parallel()
	e := reviewPresetsEval(t)
	if e.Kind != workflowengine.EvalPure || !e.ReviewsLoop() || len(e.Variants) != 2 ||
		e.Variants[0].ReviewPreset != "legato-v1" || e.Variants[1].ReviewPreset != "scoped" {
		t.Fatalf("eval = %s of %+v, variants %+v", e.Kind, e.Subject, e.Variants)
	}
	if e.Budget == nil || e.Budget.TokensPerDay == 0 || e.Budget.TrialsPerDay < len(e.Cases)*len(e.Variants) {
		t.Fatalf("budget %+v does not let one run of %d cells start in a day", e.Budget, len(e.Cases)*len(e.Variants))
	}
	pushes := 0
	for _, c := range e.Cases {
		pushes += len(c.Fixture.Pushes)
		if c.Inputs["repo"] != c.Fixture.Repo {
			t.Errorf("case %s reviews %v, not its fixture's %s", c.Name, c.Inputs["repo"], c.Fixture.Repo)
		}
	}
	if pushes == 0 {
		t.Fatal("no case has a second push")
	}
	data, err := os.ReadFile(filepath.Join(repositoryRoot(t), ".legato", "evals", e.References["seeded"].File))
	if err != nil {
		t.Fatal(err)
	}
	var seeds []struct {
		Case       string `json:"case"`
		Path       string `json:"path"`
		Start, End int
	}
	if err := json.Unmarshal(data, &seeds); err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{}
	for _, c := range e.Cases {
		cases[c.Name] = true
	}
	for _, s := range seeds {
		if !cases[s.Case] || s.Path == "" || s.Start < 1 || s.End < s.Start {
			t.Errorf("seed %+v names no case of the eval, or no lines", s)
		}
	}
	for c := range cases {
		if !strings.Contains(string(data), `"case": "`+c+`"`) {
			t.Errorf("case %s has no seeded finding, so its recall is unknown", c)
		}
	}
}

// fixtureGit runs git in this checkout, or skips when it cannot: a
// shallow clone, such as CI's, has none of the fixtures' commits.
func fixtureGit(t *testing.T, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	cmd := exec.Command("git", append([]string{"-C", repositoryRoot(t)}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// The fixtures resolve: every ref is a commit of this repository, each
// pull's diff holds what the eval says it does, and each seeded finding's
// lines are in its pull request's head. Skipped in a checkout without
// the history.
func TestTheRepositorysReviewEvalFixturesResolve(t *testing.T) {
	t.Parallel()
	e := reviewPresetsEval(t)
	if fixtureGit(t, "cat-file", "-e", e.Cases[0].Fixture.Ref+"^{commit}") == "" &&
		fixtureGit(t, "rev-parse", "--verify", "--quiet", e.Cases[0].Fixture.Ref+"^{commit}") == "" {
		t.Skip("this checkout lacks the fixtures' commits (a shallow clone)")
	}
	changed := map[string]bool{}
	for _, c := range e.Cases {
		for _, ref := range append(c.Fixture.Refs(), c.Fixture.Ref) {
			if fixtureGit(t, "rev-parse", "--verify", "--quiet", ref+"^{commit}") != ref {
				t.Fatalf("case %s: %s is no commit here", c.Name, ref)
			}
		}
		for _, p := range c.Fixture.Pulls {
			for _, path := range strings.Fields(fixtureGit(t, "diff", "--name-only", p.BaseRef, p.HeadRef)) {
				changed[c.Name+" "+path] = true
			}
		}
		for _, p := range c.Fixture.Pushes {
			pull := pullNumbered(t, c.Fixture.Pulls, p.Pull)
			for _, path := range strings.Fields(fixtureGit(t, "diff", "--name-only", pull.BaseRef, p.HeadRef)) {
				changed[c.Name+" "+path] = true
			}
		}
	}
	for _, want := range []string{
		"workflow-agents internal/cli/bridge_host.go",                   // the seeded bug
		"workflow-agents web/src/generated/workflow.schema.json",        // a generated file
		"workflow-agents web/pnpm-lock.yaml",                            // a lockfile, after the push
		"weakened-test internal/engine/sandbox/seatbelt_darwin_test.go", // the weakened test
	} {
		if !changed[want] {
			t.Errorf("no pull request of the case changes %s", want)
		}
	}
	// The seeded bug's lines are recordsIdentity's in #1's head.
	head := fixtureGit(t, "show", e.Cases[0].Fixture.Pulls[0].HeadRef+":internal/cli/bridge_host.go")
	lines := strings.Split(head, "\n")
	if len(lines) < 129 || !strings.HasPrefix(lines[122], "func recordsIdentity(") || lines[128] != "}" {
		t.Fatalf("bridge_host.go's lines 123 to 129 are not recordsIdentity")
	}
}

// pullNumbered is the fixture's pull request a push names.
func pullNumbered(t *testing.T, pulls []workflowengine.FixturePull, number int) workflowengine.FixturePull {
	t.Helper()
	for _, pull := range pulls {
		if pull.Number == number {
			return pull
		}
	}
	t.Fatalf("a push names pull request %d, which the fixture lacks", number)
	return workflowengine.FixturePull{}
}
