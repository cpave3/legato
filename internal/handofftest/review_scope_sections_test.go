package handofftest

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// LEG-1083: a preset with the scope-manifest and size-tier Prompt sections
// and no File annotators gives its reviewer every file of the pull request
// and the change's size tier, which the pass's manifest records and the
// run page reads.
func TestAPassWithTheScopeSectionsListsItsFilesAndRecordsItsSizeTier(t *testing.T) {
	t.Parallel()
	spec := service.LegatoV1ReviewPreset()
	spec.Name = "scope-sections"
	spec.Stages[service.ReviewPromptSectionsStage] = append(spec.Stages[service.ReviewPromptSectionsStage],
		service.ReviewModuleChoice{Module: "scope-manifest"}, service.ReviewModuleChoice{Module: "size-tier"})
	preset, err := service.BuiltinReviewModules().Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	r := newReviewed(t, ReviewPassOptions{
		Presets: func(context.Context, string) (service.ResolvedReviewPreset, error) { return preset, nil },
	})
	r.worker.Checkout.Stat("aaa111", "login.go", 40, 2, false)
	r.finish(t)

	brief := lastBrief(t, r.worker)
	for _, want := range []string{"## Scope\n", "### #7\n", "- `login.go` (modified, +40/-2)", "You may open any file", "## Size\n", "This change is normal in size"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief lacks %q:\n%s", want, brief)
		}
	}
	m := manifestOf(t, r.pass(t, 1))
	if m.SizeTier == nil || m.SizeTier.Tier != service.ReviewSizeNormal || m.SizeTier.Lines != 42 || m.SizeTier.Files != 1 {
		t.Fatalf("the manifest's size tier = %+v", m.SizeTier)
	}
	if len(m.Files) != 1 || m.Files[0].Class != service.ReviewFileClassReview {
		t.Fatalf("the manifest's files = %+v", m.Files)
	}
}
