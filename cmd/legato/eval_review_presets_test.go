package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// The repository's own review eval (LEG-1095): .legato/evals holds
// review-presets, a pure eval of review-loop comparing legato-v1, scoped
// and the scoped variants (LEG-1102) on fixtures built from this
// repository's past pull requests.

// reviewPresetsVariants are the eval's variants' presets: each a built-in
// preset, the variant named for it with "+" as "-" (a variant's name
// takes no "+").
var reviewPresetsVariants = []string{"legato-v1", "scoped", "scoped+fingerprints", "scoped+groups", "scoped+nits"}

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

// reviewPresetsCases are the eval's cases, in order.
var reviewPresetsCases = []string{"workflow-agents", "workflow-upgrade", "stacked-layer", "reentry-disputes",
	"replay-off-by-one", "restack-inverted", "resume-dropped-error", "clean-usage-reasons", "clean-sandbox-split",
	"weakened-test", "rebase-edit"}

// reviewPresetsClean are the cases with nothing seeded: every blocking
// finding there is a false one.
var reviewPresetsClean = []string{"clean-usage-reasons", "clean-sandbox-split"}

// AC (as far as it runs without a model): legato eval run makes a cell of
// each case under each of the five presets in the screen stage, so the
// scorecard has a row for each; deep waits on its gate.
func TestRunningTheRepositorysReviewEvalMakesACellOfEachCaseUnderEachPreset(t *testing.T) {
	reviewPresetsProject(t)
	out := captureStdout(t, func() int { return runCLI([]string{"eval", "run", "review-presets", "--json"}) })
	var got struct {
		Data struct {
			Runs []struct {
				Cells []struct {
					Case    string `json:"case"`
					Variant string `json:"variant"`
					Status  string `json:"status"`
					Stage   string `json:"stage"`
				} `json:"cells"`
			} `json:"runs"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Data.Runs) != 1 {
		t.Fatalf("run = %s (%v)", out, err)
	}
	var cells []string
	for _, c := range got.Data.Runs[0].Cells {
		cells = append(cells, c.Case+" "+c.Variant+" "+c.Status+" "+c.Stage)
	}
	var want []string
	for _, c := range reviewPresetsCases {
		for _, v := range reviewPresetsVariants {
			want = append(want, c+" "+strings.ReplaceAll(v, "+", "-")+" pending screen")
		}
	}
	if strings.Join(cells, ",") != strings.Join(want, ",") {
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

// What the eval asks for: the five presets, and among its fixtures a
// seeded bug, a generated file, a lockfile, a weakened test, a second
// push, a rebase and a nit, every seeded finding in a case's pull requests.
func TestTheRepositorysReviewEvalComparesThePresetsOnItsSeededFixtures(t *testing.T) {
	t.Parallel()
	e := reviewPresetsEval(t)
	var presets []string
	for _, v := range e.Variants {
		presets = append(presets, v.ReviewPreset)
	}
	if e.Kind != workflowengine.EvalPure || !e.ReviewsLoop() || strings.Join(presets, " ") != strings.Join(reviewPresetsVariants, " ") {
		t.Fatalf("eval = %s of %+v, variants %+v", e.Kind, e.Subject, e.Variants)
	}
	var names []string
	for _, c := range e.Cases {
		names = append(names, c.Name)
	}
	if strings.Join(names, " ") != strings.Join(reviewPresetsCases, " ") {
		t.Fatalf("cases %v, want %v", names, reviewPresetsCases)
	}
	// screen: every case once on a cheaper reviewer; deep: every case
	// twice on the default reviewer, gated on recall against legato-v1.
	if len(e.Stages) != 2 || e.BaselineVariant() != "legato-v1" {
		t.Fatalf("stages %+v, baseline %s", e.Stages, e.BaselineVariant())
	}
	screen, deep := e.Stages[0], e.Stages[1]
	if screen.Variant == nil || screen.Variant.Agent != "claude-code" || (screen.Variant.Model == "" && screen.Variant.Tier == "") ||
		e.StageRepeats(screen) != 1 || len(e.StageCases(screen)) != len(e.Cases) {
		t.Fatalf("screen %+v", screen)
	}
	if deep.Variant != nil || e.StageRepeats(deep) != 2 || len(deep.Gate) != 1 || deep.Gate[0].ScorerName() != "recall" || deep.Gate[0].Within == nil {
		t.Fatalf("deep %+v", deep)
	}
	// One full run (every variant through deep) has room in a day.
	full := len(e.Cases) * len(e.Variants) * (e.StageRepeats(screen) + e.StageRepeats(deep))
	if e.Budget == nil || e.Budget.TokensPerDay == 0 || e.Budget.TrialsPerDay < full {
		t.Fatalf("budget %+v does not let one full run of %d trials start in a day", e.Budget, full)
	}
	for _, c := range e.Cases {
		for _, p := range c.Fixture.Pulls {
			if regexp.MustCompile(`LEG-\d+|\(#\d+\)`).MatchString(p.Title + " " + p.Body + " " + c.Fixture.Task.Title) {
				t.Errorf("case %s names a ticket or pull request a reviewer could look up: %q", c.Name, p.Title)
			}
		}
	}
	pushes, rebases := 0, 0
	for _, c := range e.Cases {
		pushes += len(c.Fixture.Pushes)
		for _, p := range c.Fixture.Pushes {
			if p.BaseRef != "" {
				rebases++
			}
		}
		if c.Inputs["repo"] != c.Fixture.Repo {
			t.Errorf("case %s reviews %v, not its fixture's %s", c.Name, c.Inputs["repo"], c.Fixture.Repo)
		}
	}
	if pushes == 0 || rebases == 0 {
		t.Fatalf("%d pushes, %d of them rebases: the eval needs both", pushes, rebases)
	}
	data, err := os.ReadFile(filepath.Join(repositoryRoot(t), ".legato", "evals", e.References["seeded"].File))
	if err != nil {
		t.Fatal(err)
	}
	seeds := reviewPresetsSeeds(t, data)
	nits := 0
	cases := map[string]bool{}
	for _, c := range e.Cases {
		cases[c.Name] = true
	}
	for _, s := range seeds {
		if !cases[s.Case] || s.Path == "" || s.Start < 1 || s.End < s.Start {
			t.Errorf("seed %+v names no case of the eval, or no lines", s)
		}
		if !s.Blocking {
			nits++
		}
	}
	if nits == 0 {
		t.Error("no seeded nit, so scoped+nits has nothing to leave out")
	}
	for c := range cases {
		seeded := strings.Contains(string(data), `"case": "`+c+`"`)
		if clean := slices.Contains(reviewPresetsClean, c); seeded == clean {
			t.Errorf("case %s: seeded %v, clean %v; a case has seeded findings unless it is a clean one", c, seeded, clean)
		}
	}
}

// reviewSeed is a seeded finding of the eval's reference.
type reviewSeed struct {
	Case       string `json:"case"`
	Path       string `json:"path"`
	Start, End int
	Blocking   bool `json:"blocking"`
}

func reviewPresetsSeeds(t *testing.T, data []byte) []reviewSeed {
	t.Helper()
	var seeds []reviewSeed
	if err := json.Unmarshal(data, &seeds); err != nil {
		t.Fatal(err)
	}
	return seeds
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
			// No pull's history points at a seeded line: an injected bug
			// (a head that is not in main's history) is squashed into its
			// real commit, so the pull is one commit as it looked, never a
			// one-line commit of its own that git log would show.
			if fixtureGit(t, "rev-list", "-n1", "HEAD.."+p.HeadRef) != "" && fixtureGit(t, "rev-list", "--count", p.BaseRef+".."+p.HeadRef) != "1" {
				t.Errorf("case %s: pull %d's injected head is not one commit on its base", c.Name, p.Number)
			}
		}
		for _, p := range c.Fixture.Pushes {
			pull := pullNumbered(t, c.Fixture.Pulls, p.Pull)
			base := pull.BaseRef
			if p.BaseRef != "" {
				base = p.BaseRef
			}
			for _, path := range strings.Fields(fixtureGit(t, "diff", "--name-only", base, p.HeadRef)) {
				changed[c.Name+" "+path] = true
			}
		}
	}
	for _, want := range []string{
		"workflow-agents internal/cli/bridge_host.go",                   // the seeded bug
		"workflow-agents web/src/generated/workflow.schema.json",        // a generated file
		"workflow-agents web/pnpm-lock.yaml",                            // a lockfile, after the push
		"weakened-test internal/engine/sandbox/seatbelt_darwin_test.go", // the weakened test
		"rebase-edit cmd/legato/reeve_commands.go",                      // the code the rebase edits
	} {
		if !changed[want] {
			t.Errorf("no pull request of the case changes %s", want)
		}
	}
	// Each seeded finding's file is one its case's pull requests change,
	// and its lines are in the head of the case's last pull request.
	data, err := os.ReadFile(filepath.Join(repositoryRoot(t), ".legato", "evals", e.References["seeded"].File))
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range reviewPresetsSeeds(t, data) {
		if !changed[seed.Case+" "+seed.Path] {
			t.Errorf("seed %s %s: no pull request of the case changes the file", seed.Case, seed.Path)
		}
		for _, c := range e.Cases {
			if c.Name == seed.Case && len(fileLines(t, fixtureTop(c.Fixture, false), seed.Path)) < seed.End {
				t.Errorf("seed %s %s:%d-%d: the head has fewer lines", seed.Case, seed.Path, seed.Start, seed.End)
			}
		}
	}
	// Each seeded nit in a case with a push is on lines the push leaves as
	// they were, so a second pass finds it again: a repeated nit.
	for _, seed := range reviewPresetsSeeds(t, data) {
		for _, c := range e.Cases {
			if c.Name != seed.Case || seed.Blocking || len(c.Fixture.Pushes) == 0 {
				continue
			}
			before, after := fixtureTop(c.Fixture, false), fixtureTop(c.Fixture, true)
			was, now := fileLines(t, before, seed.Path), fileLines(t, after, seed.Path)
			if len(was) < seed.End || len(now) < seed.End || strings.Join(was[seed.Start-1:seed.End], "\n") != strings.Join(now[seed.Start-1:seed.End], "\n") {
				t.Errorf("case %s: the nit at %s:%d-%d is not the same lines before and after the push", c.Name, seed.Path, seed.Start, seed.End)
			}
		}
	}
	// The seeded bug's lines are recordsIdentity's in #1's head.
	head := fixtureGit(t, "show", e.Cases[0].Fixture.Pulls[0].HeadRef+":internal/cli/bridge_host.go")
	lines := strings.Split(head, "\n")
	if len(lines) < 129 || !strings.HasPrefix(lines[122], "func recordsIdentity(") || lines[128] != "}" {
		t.Fatalf("bridge_host.go's lines 123 to 129 are not recordsIdentity")
	}
}

// fixtureTop is the head of the fixture's last pull request, before its
// pushes or after them all.
func fixtureTop(f workflowengine.Fixture, pushed bool) string {
	top := f.Pulls[len(f.Pulls)-1]
	head := top.HeadRef
	for _, p := range f.Pushes {
		if pushed && p.Pull == top.Number {
			head = p.HeadRef
		}
	}
	return head
}

// fileLines are a file's lines at a commit of this checkout.
func fileLines(t *testing.T, commit, path string) []string {
	t.Helper()
	return strings.Split(fixtureGit(t, "show", commit+":"+path), "\n")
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
