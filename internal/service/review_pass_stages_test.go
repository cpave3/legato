package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// twoGroups is a Partition that splits a pass between two reviewers.
type twoGroups struct{}

func (twoGroups) Partition(_ context.Context, in ReviewPartitionInput) (ReviewPartition, error) {
	return ReviewPartition{Groups: []ReviewGroup{{Name: "a", PRs: []int{12}}, {Name: "b", PRs: []int{13}}}}, nil
}

// registryWith is the built-in review modules with one module's
// implementation replaced.
func registryWith(t *testing.T, stage ReviewStage, name string, impl any) *ReviewModuleRegistry {
	t.Helper()
	r := NewReviewModuleRegistry()
	for _, m := range BuiltinReviewModules().Modules() {
		if m.Stage == stage && m.Name == name {
			m.Impl = impl
		}
		if err := r.Register(m); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func legatoV1(t *testing.T) ResolvedReviewPreset {
	t.Helper()
	p, err := BuiltinReviewModules().Resolve(LegatoV1ReviewPreset())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var twoLayers = []store.HandoffReviewPR{{Number: 12, HeadSHA: "aaa"}, {Number: 13, HeadSHA: "bbb"}}

func TestLegatoV1PlansAPassAsOneReviewerOfEveryLayerAndDecidesNothingElse(t *testing.T) {
	t.Parallel()
	in := ReviewStageInput{Loop: ReviewLoop{TaskID: "loop-1"}, Pass: 2, Layers: twoLayers}
	plan, err := planReviewPass(context.Background(), legatoV1(t), ReviewWideningInput{ReviewStageInput: in, Baseline: ReviewBaseline{Pass: 1}})
	if err != nil {
		t.Fatal(err)
	}
	want := reviewPassPlan{Baseline: ReviewBaseline{Pass: 1}, Group: ReviewGroup{Name: ReviewGroupAll, PRs: []int{12, 13}}}
	if !reflect.DeepEqual(plan, want) {
		t.Fatalf("plan = %+v, want %+v", plan, want)
	}
}

func TestAPartitionOfTwoGroupsIsRefused(t *testing.T) {
	t.Parallel()
	preset, err := legatoV1(t).runFrom(registryWith(t, ReviewPartitionStage, "one-reviewer", twoGroups{}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = planReviewPass(context.Background(), preset, ReviewWideningInput{ReviewStageInput: ReviewStageInput{Layers: twoLayers}, Baseline: ReviewBaseline{}})
	var refused *ReviewPartitionError
	if !errors.As(err, &refused) || refused.Groups != 2 || !strings.Contains(err.Error(), "exactly one reviewer") {
		t.Fatalf("err = %v", err)
	}
}

func TestAPresetRunsOnlyFromRegistriesThatHoldItsModules(t *testing.T) {
	t.Parallel()
	if _, err := legatoV1(t).runFrom(NewReviewModuleRegistry()); err == nil || !strings.Contains(err.Error(), "skip/rebase-carry at version 1") {
		t.Fatalf("err = %v", err)
	}
	stub := registryWith(t, ReviewPartitionStage, "one-reviewer", nil)
	preset, err := legatoV1(t).runFrom(stub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := planReviewPass(context.Background(), preset, ReviewWideningInput{ReviewStageInput: ReviewStageInput{}, Baseline: ReviewBaseline{}}); err == nil || !strings.Contains(err.Error(), "has no implementation") {
		t.Fatalf("a stub ran: %v", err)
	}
}

// recordingWriter is GitHub as the Publisher writes through it.
type recordingWriter struct{ posted, found []ReviewPost }

func (w *recordingWriter) PostReview(_ context.Context, post ReviewPost) (PostedReview, error) {
	w.posted = append(w.posted, post)
	return PostedReview{ID: 7}, nil
}

func (w *recordingWriter) FindReview(_ context.Context, post ReviewPost) (PostedReview, bool, error) {
	w.found = append(w.found, post)
	return PostedReview{ID: 8, Existed: true}, true, nil
}

func TestTheGitHubPublisherOnlyWritesTheReviewItIsGiven(t *testing.T) {
	t.Parallel()
	gh := &recordingWriter{}
	pub := passPublisher{module: githubReviewPublisher{}, github: gh}
	post := ReviewPost{Repo: "acme/widget", Number: 12, Marker: "m"}
	if got, err := pub.publish(context.Background(), post); err != nil || got.ID != 7 {
		t.Fatalf("publish = %+v, %v", got, err)
	}
	if got, ok, err := pub.find(context.Background(), post); err != nil || !ok || got.ID != 8 {
		t.Fatalf("find = %+v, %v, %v", got, ok, err)
	}
	if !reflect.DeepEqual(gh.posted, []ReviewPost{post}) || !reflect.DeepEqual(gh.found, []ReviewPost{post}) {
		t.Fatalf("posted %+v, found %+v", gh.posted, gh.found)
	}
}
