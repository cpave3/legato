package service

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// The repository's own review eval (LEG-1095, .legato/evals/
// review-presets.eval.yaml): under each of its presets, a pass of each
// of its fixtures decides the same manifest every time, so two runs of
// the eval under one preset differ only in what the reviewer does.

// fixtureClone is a clone of this repository sharing its objects, its
// working tree at head, as a pass's checkout is; it skips in a checkout
// without the fixtures' history (a shallow clone, such as CI's).
func fixtureClone(t *testing.T, head string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", root, "cat-file", "-e", head+"^{commit}").Run(); err != nil {
		t.Skipf("this checkout lacks %s (a shallow clone)", head)
	}
	dir := filepath.Join(t.TempDir(), "checkout")
	for _, args := range [][]string{
		{"clone", "-q", "--shared", "--no-checkout", root, dir},
		{"-C", dir, "-c", "advice.detachedHead=false", "checkout", "-q", "--detach", head},
	} {
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func reviewPresetsCases(t *testing.T) []workflowengine.EvalCase {
	t.Helper()
	path := filepath.Join("..", "..", ".legato", "evals", "review-presets.eval.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	e, diagnostics := workflowengine.CheckEval(path, data)
	if e == nil || len(diagnostics) > 0 {
		t.Fatalf("review-presets: %v", diagnostics)
	}
	return e.Cases
}

// fixtureLayers are a fixture's pull requests as a pass pins them, the
// pull pushed to after pass pushedAfter at its pushed head.
func fixtureLayers(c workflowengine.EvalCase, pushedAfter int) []store.HandoffReviewPR {
	var out []store.HandoffReviewPR
	for _, p := range c.Fixture.Pulls {
		base, head := p.BaseRef, p.HeadRef
		for _, push := range c.Fixture.Pushes {
			if push.Pull == p.Number && push.AfterPass <= pushedAfter {
				head = push.HeadRef
				if push.BaseRef != "" {
					base = push.BaseRef
				}
			}
		}
		out = append(out, store.HandoffReviewPR{Number: p.Number, Branch: fixtureBranch(p.HeadRef), Base: fixtureBranch(p.BaseRef),
			HeadSHA: head, BaseSHA: base})
	}
	return out
}

// fixtureManifest is the manifest a pass of the case decides under the
// preset: pass 1, or the pass after its scripted push since pass 1.
func fixtureManifest(t *testing.T, preset ResolvedReviewPreset, c workflowengine.EvalCase, dir string, pass int) string {
	t.Helper()
	ctx := context.Background()
	fp := ReviewConfigFingerprint{PresetDigest: preset.Digest(), Agent: "claude-code"}
	in := ReviewStageInput{Loop: ReviewLoop{TaskID: "loop-1", Repo: TrialReviewRepo("wr-1", c.Fixture.Repo)}, Pass: pass,
		Checkout: GitReviewCheckout{}, Dir: dir, Layers: fixtureLayers(c, pass-1)}
	widen := ReviewWideningInput{ReviewStageInput: in, Fingerprint: fp}
	if pass > 1 {
		widen.Baseline, widen.BaselineLayers, widen.BaselineFingerprint = ReviewBaseline{Pass: pass - 1}, fixtureLayers(c, pass-2), &fp
	}
	plan, err := planReviewPass(ctx, preset, widen)
	if err != nil {
		t.Fatal(err)
	}
	s := &ReviewPassService{db: storetest.New(t)}
	out, err := json.MarshalIndent(s.startManifest(ctx, preset, "loop-1", passSkip{Module: "rebase-carry"}, plan), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestTheReviewPresetsEvalsFixturesGiveTheSameManifestsUnderEachPreset(t *testing.T) {
	t.Parallel()
	for _, c := range reviewPresetsCases(t) {
		passes := 1
		if len(c.Fixture.Pushes) > 0 {
			passes = 2
		}
		top := fixtureLayers(c, passes-1)
		dir := fixtureClone(t, top[len(top)-1].HeadSHA)
		manifests := map[string]string{}
		for _, name := range config.BuiltinReviewPresetNames() {
			preset, err := ResolveReviewPresetIn(&config.Config{}, BuiltinReviewModules(), name)
			if err != nil {
				t.Fatal(err)
			}
			for pass := 1; pass <= passes; pass++ {
				first := fixtureManifest(t, preset, c, dir, pass)
				if again := fixtureManifest(t, preset, c, dir, pass); again != first {
					t.Fatalf("%s pass %d under %s: two runs differ:\n%s\n%s", c.Name, pass, name, first, again)
				}
				manifests[name+" "+string(rune('0'+pass))] = first
			}
		}
		// The presets decide differently: scoped annotates what it reads.
		if manifests["legato-v1 1"] == manifests["scoped 1"] {
			t.Errorf("%s: legato-v1 and scoped decided the same manifest", c.Name)
		}
		// After the push, scoped marks the lockfile it brought for a skim.
		if c.Name == "workflow-agents" && !strings.Contains(manifests["scoped 2"], `"skim-builtin: lockfile (pnpm-lock.yaml)"`) {
			t.Errorf("%s: scoped's pass 2 skims no lockfile:\n%s", c.Name, manifests["scoped 2"])
		}
	}
}

// The rebase-edit case (LEG-1102): after pass 1 its pull request is
// rebased onto a main that moved and a file it did not touch is edited. By fingerprint
// only that file changed since pass 1, while the diff from pass 1's head
// also holds what main brought: what scoped+fingerprints is for.
func TestTheRebaseFixtureChangesOneFileByFingerprint(t *testing.T) {
	t.Parallel()
	var c workflowengine.EvalCase
	for _, each := range reviewPresetsCases(t) {
		if each.Name == "rebase-edit" {
			c = each
		}
	}
	if len(c.Fixture.Pushes) != 1 || c.Fixture.Pushes[0].BaseRef == "" {
		t.Fatalf("rebase-edit = %+v", c)
	}
	before, after := fixtureLayers(c, 0), fixtureLayers(c, 1)
	dir := fixtureClone(t, after[0].HeadSHA)
	ctx := context.Background()
	fingerprints := func(layers []store.HandoffReviewPR) []store.ReviewPassFingerprint {
		files, err := (GitReviewCheckout{}).Fingerprints(ctx, dir, layers[0].BaseSHA, layers[0].HeadSHA)
		if err != nil {
			t.Fatal(err)
		}
		return fingerprintRows(layers[0], files)
	}
	changed, uncompared := changedByFingerprint(after, fingerprints(after), before, fingerprints(before))
	if len(uncompared) > 0 || len(changed) != 1 || len(changed[0].Files) != 1 ||
		changed[0].Files[0].Path != "cmd/legato/reeve_commands.go" || changed[0].Files[0].Reason != ReviewChangedNew {
		t.Fatalf("changed by fingerprint = %+v, uncompared %v", changed, uncompared)
	}
	out, err := exec.Command("git", "-C", dir, "diff", "--name-only", before[0].HeadSHA, after[0].HeadSHA).Output()
	if err != nil {
		t.Fatal(err)
	}
	if files := strings.Fields(string(out)); len(files) < 2 {
		t.Fatalf("the diff from pass 1's head = %v, want main's files too", files)
	}
}
