package service_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// judgeFake is an adapter of no known tool that reports the Judge
// capability at the blindness it is given, or not at all ("").
type judgeFake struct {
	name, blind, reason string
}

func (a judgeFake) Name() string                             { return a.name }
func (a judgeFake) InstallHooks(string) error                { return nil }
func (a judgeFake) UninstallHooks(string) error              { return nil }
func (a judgeFake) EnvVars(string, string) map[string]string { return nil }
func (a judgeFake) Judge() (string, string)                  { return a.blind, a.reason }

// plainFake is an adapter that does not declare the Judge capability.
type plainFake struct{ name string }

func (a plainFake) Name() string                             { return a.name }
func (a plainFake) InstallHooks(string) error                { return nil }
func (a plainFake) UninstallHooks(string) error              { return nil }
func (a plainFake) EnvVars(string, string) map[string]string { return nil }

func judgeAdapters() map[string]service.AIToolAdapter {
	return map[string]service.AIToolAdapter{
		"sees-nothing": judgeFake{name: "sees-nothing", blind: "full"},
		"sees-some":    judgeFake{name: "sees-some", blind: "partial", reason: "state_folders_visible"},
		"no-judge":     plainFake{name: "no-judge"},
		"says-no":      judgeFake{name: "says-no"},
	}
}

const judgeEval = `name: health
kind: live
subject: { workflow: health-check, step: check }
scorers:
  - { name: judged, kind: model, at: run, type: ratio, rubric: rubric.md, sees: [outputs], judge: JUDGE }
`

func checkJudge(t *testing.T, judge string) workflowengine.LoadedEval {
	t.Helper()
	root := t.TempDir()
	writeEvalTestFile(t, filepath.Join(root, "workflows", "health-check.yaml"), variantWorkflow)
	writeEvalTestFile(t, filepath.Join(root, "evals", "rubric.md"), "Judge it.\n")
	writeEvalTestFile(t, filepath.Join(root, "evals", "health.eval.yaml"), strings.Replace(judgeEval, "JUDGE", judge, 1))
	check := service.JudgeCheck(service.JudgeCheckOptions{Adapters: judgeAdapters})
	loaded, err := evalServiceIn(t, root, check).Get(context.Background(), "health")
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

// AC 48 and 49: a judge's tool must report the Judge capability, and a
// scorer that requires a fully blind judge refuses a partly blind one,
// each with the reason; the check reads the capability, never a name.
func TestAJudgeOnAToolWithoutTheCapabilityOrNotBlindEnoughFailsValidationWithTheReason(t *testing.T) {
	t.Parallel()
	for judge, want := range map[string]struct{ path, message string }{
		"{ agent: no-judge, tier: deep }":               {"scorers[0].judge.agent", `no-judge cannot judge: its adapter does not report the Judge capability`},
		"{ agent: says-no, tier: deep }":                {"scorers[0].judge.agent", `says-no cannot judge`},
		"{ agent: gone, tier: deep }":                   {"scorers[0].judge.agent", `"gone" is not an agent tool Legato can start`},
		"{ agent: sees-some, tier: deep, blind: full }": {"scorers[0].judge.blind", `sees-some is only partly blind (state_folders_visible)`},
	} {
		loaded := checkJudge(t, judge)
		if loaded.Valid {
			t.Fatalf("%s: valid", judge)
		}
		found := false
		for _, d := range loaded.Errors() {
			if d.Path == want.path && strings.Contains(d.Message, want.message) {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s: errors %+v, want %s: %s", judge, loaded.Errors(), want.path, want.message)
		}
	}
}

func TestAJudgeOnAToolThatCanJudgeIsValid(t *testing.T) {
	t.Parallel()
	for _, judge := range []string{
		"{ agent: sees-nothing, tier: deep, blind: full }",
		"{ agent: sees-nothing, tier: deep }",
		// A partly blind judge runs unless full blindness is required; its
		// scores are marked not_fully_blind when it judges (LEG-932).
		"{ agent: sees-some, tier: deep }",
	} {
		if loaded := checkJudge(t, judge); !loaded.Valid {
			t.Fatalf("%s: invalid: %+v", judge, loaded.Errors())
		}
	}
}

// The judge picker lists only the tools whose adapters report the
// capability, each with its blindness, in name order.
func TestJudgeToolsListsOnlyTheAdaptersThatCanJudgeWithTheirBlindness(t *testing.T) {
	t.Parallel()
	got := service.JudgeTools(judgeAdapters())
	want := []service.JudgeTool{
		{Agent: "sees-nothing", Blind: "full"},
		{Agent: "sees-some", Blind: "partial", Reason: "state_folders_visible"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("JudgeTools = %+v, want %+v", got, want)
	}
}
