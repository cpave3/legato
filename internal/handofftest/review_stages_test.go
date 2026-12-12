package handofftest

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// twoReviewers is a Partition that splits a pass between two reviewers.
type twoReviewers struct{}

func (twoReviewers) Partition(context.Context, service.ReviewPartitionInput) (service.ReviewPartition, error) {
	return service.ReviewPartition{Groups: []service.ReviewGroup{{Name: "a"}, {Name: "b"}}}, nil
}

// LEG-1070: a review pass has one reviewer; a preset whose Partition gives
// two groups is refused when the pass starts, and no reviewer starts.
func TestAPartitionOfTwoGroupsIsRefusedAtPassStart(t *testing.T) {
	t.Parallel()
	modules := service.NewReviewModuleRegistry()
	for _, m := range service.BuiltinReviewModules().Modules() {
		if m.Stage == service.ReviewPartitionStage {
			m.Impl = twoReviewers{}
		}
		if err := modules.Register(m); err != nil {
			t.Fatal(err)
		}
	}
	r := newReviewRun(t, ReviewPassOptions{Runtime: func(o service.ReviewPassOptions) service.ReviewPassOptions {
		o.Config, o.Advert = ReviewPassOptions{}.config, ReviewPassOptions{}.advert
		o.ReviewModules = modules
		return o
	}})
	view := r.startLoop(t, pr12)
	r.tick()
	loop := r.loopPhase(t, view.Run.TaskID)
	if loop.Phase != service.ReviewPhaseStuck || !strings.Contains(loop.Reason, "split the pass into 2 groups") || loop.Pass != 0 {
		t.Fatalf("loop = %s %q pass %d", loop.Phase, loop.Reason, loop.Pass)
	}
	if r.reviewer(t, view.Run.TaskID) {
		t.Fatal("a reviewer started")
	}
}
