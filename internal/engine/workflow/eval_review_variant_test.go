package workflow_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

// reviewLoopEval is a live eval of the built-in review-loop with VARIANT
// beside its baseline.
const reviewLoopEval = `name: review-presets
kind: live
subject: { workflow: review-loop }
mode: rotate
variants:
  - { name: baseline }
  - VARIANT
scorers:
  - { name: operator, kind: human, at: run, type: pass }
`

// loadWithBuiltIns loads the evals against the workflows folder and the
// built-ins, review-loop among them, as the service does.
func (h evalHome) loadWithBuiltIns(t *testing.T) []workflow.LoadedEval {
	t.Helper()
	folders := workflow.Folders("", filepath.Dir(h.evals)+"/workflows", nil, "")
	return workflow.LoadEvals(workflow.EvalLoad{
		Folders:   workflow.EvalFolders(folders),
		Workflows: workflow.WithBuiltIns(workflow.DiscoverFolders(folders), workflow.BuiltInReviewLoop()).Definitions,
	})
}

func TestAReviewLoopVariantNamesAPresetAndTheReviewersToolTierModelAndAccount(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	for _, variant := range []string{
		"{ name: scoped, review_preset: scoped }",
		// A tier, a model or an account alone is the default reviewer
		// tool's.
		"{ name: scoped-fast, review_preset: scoped, tier: fast }",
		"{ name: sol, model: manticore/sol }",
		"{ name: work, review_preset: scoped, account: work }",
		"{ name: codex, review_preset: scoped, agent: codex, tier: careful, account: work }",
	} {
		writeEvalFile(t, filepath.Join(home.evals, "review.eval.yaml"), strings.Replace(reviewLoopEval, "VARIANT", variant, 1))
		if loaded := only(t, home.loadWithBuiltIns(t)); !loaded.Valid {
			t.Fatalf("%s is refused: %v", variant, errorsOf(loaded))
		}
	}
	writeEvalFile(t, filepath.Join(home.evals, "review.eval.yaml"), strings.Replace(reviewLoopEval, "VARIANT", "{ name: scoped, review_preset: scoped, tier: fast }", 1))
	v := only(t, home.loadWithBuiltIns(t)).Eval.Variants[1]
	if v.ReviewPreset != "scoped" || v.Tier != "fast" || v.IsBaseline() {
		t.Fatalf("variant = %+v", v)
	}
	if v := (workflow.Variant{Name: "p", ReviewPreset: "scoped"}); v.IsBaseline() {
		t.Fatal("a variant naming only a preset is the baseline")
	}
}

func TestAReviewPresetBelongsToAReviewLoopVariantAndAProfileToNone(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	// Another subject: the preset has nothing to run on.
	writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"),
		strings.Replace(liveEval, "{ name: chimera, profile: Fallback }", "{ name: scoped, agent: chimera, review_preset: scoped }", 1))
	requireProblem(t, only(t, home.loadWithBuiltIns(t)), "variants[1].review_preset", "review-loop")

	for variant, want := range map[string]struct{ path, message string }{
		// The reviewer reads no usage profile, whatever else the variant
		// names.
		"{ name: p, profile: Fallback }":                        {"variants[1].profile", "not a profile"},
		"{ name: p, profile: Fallback, review_preset: scoped }": {"variants[1].profile", "not a profile"},
		"{ name: m, model: m, tier: fast }":                     {"variants[1].model", ""},
		"{ name: baseline, review_preset: scoped }":             {"variants[1].name", ""},
		"{ name: m, agent: codex, model: \"two words\" }":       {"variants[1].model", ""},
		"{ name: m, review_preset: scoped, tier: f, model: m }": {"variants[1].model", ""},
	} {
		writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"), strings.Replace(reviewLoopEval, "VARIANT", variant, 1))
		requireProblem(t, only(t, home.loadWithBuiltIns(t)), want.path, want.message)
	}
}
