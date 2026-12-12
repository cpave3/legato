package service

import (
	"context"
	"testing"
)

// Every legato-v1 Prompt section is implemented, and the determinism
// harness runs each.
func TestTheDeterminismHarnessRunsEveryLegatoV1PromptSection(t *testing.T) {
	t.Parallel()
	ran := checkReviewModulesDeterministic(t, BuiltinReviewModules().Modules(), reviewDeterminismFixture())
	held := map[ReviewModuleRef]bool{}
	for _, ref := range ran {
		held[ref] = true
	}
	for _, name := range legatoV1Stages[ReviewPromptSectionsStage] {
		if ref := (ReviewModuleRef{Stage: ReviewPromptSectionsStage, Name: name}); !held[ref] {
			t.Errorf("%s did not run", ref)
		}
	}
}

// On a pass with no baseline, the later pass's sections give nothing,
// whatever else the input holds.
func TestALaterPassSectionGivesNothingOnAPassWithNoBaseline(t *testing.T) {
	t.Parallel()
	in := reviewDeterminismFixture().Prompt
	in.Baseline = ReviewBaseline{}
	for _, name := range []string{"since-last-pass", "rebase"} {
		impl := legatoV1Impls[ReviewModuleRef{Stage: ReviewPromptSectionsStage, Name: name}].(ReviewPromptSection)
		got, err := impl.Section(context.Background(), in)
		if err != nil || got != "" {
			t.Errorf("%s gave %q, %v", name, got, err)
		}
	}
}
