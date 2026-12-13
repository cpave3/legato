package handofftest

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// twoReviewers is a Partition that splits a pass between two reviewers.
type twoReviewers struct{}

func (twoReviewers) Partition(context.Context, service.ReviewPartitionInput) (service.ReviewPartition, error) {
	return service.ReviewPartition{Groups: []service.ReviewGroup{{Name: "a"}, {Name: "b"}}}, nil
}

// LEG-1070, LEG-1098: a pass is split into review parts only when each
// part can be reviewed; a Partition of two groups that name no pull
// request is refused when the pass starts, and no reviewer starts.
func TestAPartitionOfGroupsNamingNoPullRequestIsRefusedAtPassStart(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{Runtime: withPartition(twoReviewers{})})
	view := r.startLoop(t, pr12)
	r.tick()
	loop := r.loopPhase(t, view.Run.TaskID)
	if loop.Phase != service.ReviewPhaseStuck || !strings.Contains(loop.Reason, `group "a" naming no pull request`) || loop.Pass != 0 {
		t.Fatalf("loop = %s %q pass %d", loop.Phase, loop.Reason, loop.Pass)
	}
	if r.reviewer(t, view.Run.TaskID) {
		t.Fatal("a reviewer started")
	}
}

// withPartition is the review runtime with partition as legato-v1's
// Partition module.
func withPartition(partition service.ReviewPartitioner) func(service.ReviewPassOptions) service.ReviewPassOptions {
	return func(o service.ReviewPassOptions) service.ReviewPassOptions {
		modules := service.NewReviewModuleRegistry()
		for _, m := range service.BuiltinReviewModules().Modules() {
			if m.Stage == service.ReviewPartitionStage {
				m.Impl = partition
			}
			if err := modules.Register(m); err != nil {
				panic(err)
			}
		}
		o.Config, o.Advert = ReviewPassOptions{}.config, ReviewPassOptions{}.advert
		o.ReviewModules = modules
		return o
	}
}

// capturePublisher is a Publisher that posts nothing to GitHub: it keeps
// every review it is given.
type capturePublisher struct {
	mu    sync.Mutex
	posts []service.ReviewPost
}

func (p *capturePublisher) Publish(_ context.Context, in service.ReviewPublishInput) (service.PostedReview, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.posts = append(p.posts, in.Post)
	return service.PostedReview{ID: int64(len(p.posts)), URL: "capture://" + in.Post.Marker}, nil
}

func (p *capturePublisher) Find(context.Context, service.ReviewPublishInput) (service.PostedReview, bool, error) {
	return service.PostedReview{}, false, nil
}

func (p *capturePublisher) events() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var events []string
	for _, post := range p.posts {
		events = append(events, post.Event)
	}
	return events
}

// LEG-1070: the later APPROVE once a pull request's checks settle goes
// through the loop's Publisher, as the pass's own review does, so a preset
// whose Publisher is not github posts nothing to GitHub.
func TestTheLaterApprovalOnceChecksSettleGoesThroughThePublisher(t *testing.T) {
	t.Parallel()
	capture := &capturePublisher{}
	modules := service.NewReviewModuleRegistry()
	for _, m := range service.BuiltinReviewModules().Modules() {
		if m.Stage == service.ReviewPublisherStage {
			m.Impl = capture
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
	withBoardAuthor(t, r)
	r.worker.ReviewGitHub.SetChecks("bbb222", failingGo)
	ctx := context.Background()
	view := r.start(t, agentAuthored)
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	r.tick()
	if err := service.AnswerReviewItem(ctx, r.worker.Store, "board-1", "k-12-go", service.AnswerReplied, "A flaky test, tracked in #99.", r.worker.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	r.tick()
	r.tick()

	want := []string{service.ReviewComment, service.ReviewApprove}
	if got := capture.events(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the Publisher was given %v, want %v", got, want)
	}
	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 0 {
		t.Fatalf("posted to GitHub around the Publisher: %+v", posted)
	}
}
