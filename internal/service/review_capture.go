package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/cpave3/legato/internal/engine/store"
)

// ReviewPublisherCapture is the capture Publisher (LEG-1088): a built-in
// review module that is not part of legato-v1. It posts nothing: each
// review is recorded as a captured effect on the loop's run, and a
// stand-in review is given back. A pure trial's loop uses it in place of
// its preset's Publisher (ReviewPassService.publisher), so the preset the
// trial reports stays the one it froze.
const ReviewPublisherCapture = "capture"

// captureReviewPublisherModule is the capture Publisher as registered.
func captureReviewPublisherModule() ReviewModule {
	return ReviewModule{Stage: ReviewPublisherStage, Name: ReviewPublisherCapture, Version: 1, Impl: captureReviewPublisher{}}
}

// ReviewCaptureSink records a review instead of posting it: the loop
// gives the capture Publisher one for its run (ReviewPublishInput.Capture).
type ReviewCaptureSink interface {
	CaptureReview(ctx context.Context, post ReviewPost) (PostedReview, error)
	// FindCapturedReview finds a review captured before by its marker.
	FindCapturedReview(ctx context.Context, post ReviewPost) (PostedReview, bool, error)
}

// ErrNoCaptureSink is the capture Publisher with nowhere to record: a
// loop with no run.
var ErrNoCaptureSink = errors.New("the capture publisher has no run to record the review on")

type captureReviewPublisher struct{}

func (captureReviewPublisher) Publish(ctx context.Context, in ReviewPublishInput) (PostedReview, error) {
	if in.Capture == nil {
		return PostedReview{}, ErrNoCaptureSink
	}
	return in.Capture.CaptureReview(ctx, in.Post)
}

func (captureReviewPublisher) Find(ctx context.Context, in ReviewPublishInput) (PostedReview, bool, error) {
	if in.Capture == nil {
		return PostedReview{}, false, ErrNoCaptureSink
	}
	return in.Capture.FindCapturedReview(ctx, in.Post)
}

// runReviewCapture captures a loop's reviews on its run
// (captureReviewEffect): one effect per review, on the step the loop's run
// is at, keyed by the review's marker.
type runReviewCapture struct {
	db    *store.Store
	runID string
	// step is the step a review is recorded on; reviewEffectStep when
	// nil.
	step func(ctx context.Context) (path, attempt string, err error)
}

// captureSink is the capture sink of a loop: its run's; nil for a loop
// with no run.
func (s *ReviewPassService) captureSink(ctx context.Context, l ReviewLoop) ReviewCaptureSink {
	rec, err := s.db.CurrentReviewLoop(ctx, l.TaskID)
	if err != nil || rec == nil || rec.RunID == "" {
		return nil
	}
	return runReviewCapture{db: s.db, runID: rec.RunID}
}

// capturedReviewEffect is a review's effect name: one per pull request and
// marker on its step.
func capturedReviewEffect(post ReviewPost) string {
	return ReviewEffectReview + ":" + strconv.Itoa(post.Number) + ":" + post.Marker
}

func (c runReviewCapture) CaptureReview(ctx context.Context, post ReviewPost) (PostedReview, error) {
	payload := reviewCapturePayload(post)
	step := c.step
	if step == nil {
		step = func(ctx context.Context) (string, string, error) { return reviewEffectStep(ctx, c.db, c.runID) }
	}
	path, attempt, err := step(ctx)
	if err == nil {
		err = captureReviewEffectAt(ctx, c.db, c.runID, path, attempt, capturedReviewEffect(post), post.Repo, post.Number, post.Marker, payload)
	}
	if err != nil {
		return PostedReview{}, fmt.Errorf("capturing the review of #%d: %w", post.Number, err)
	}
	return c.standIn(post), nil
}

func (c runReviewCapture) FindCapturedReview(ctx context.Context, post ReviewPost) (PostedReview, bool, error) {
	effects, err := c.db.ListCapturedWorkflowStepEffects(ctx, c.runID)
	if err != nil {
		return PostedReview{}, false, err
	}
	for _, e := range effects {
		if e.Effect == capturedReviewEffect(post) && e.Key == post.Marker {
			found := c.standIn(post)
			found.Existed = true
			return found, true, nil
		}
	}
	return PostedReview{}, false, nil
}

// standIn is the review GitHub would have given back: stand-in IDs, and
// every finding with a place as an inline comment, so the loop's later
// rulings on it are captured too.
func (c runReviewCapture) standIn(post ReviewPost) PostedReview {
	posted := PostedReview{ID: standInID(c.runID, "review", post.Marker), URL: StandIn(c.runID, capturedReviewEffect(post))}
	for i, f := range post.Findings {
		if f.Place != nil && f.Place.Path != "" && f.Place.Line > 0 {
			posted.Inline = append(posted.Inline, i)
			posted.CommentIDs = append(posted.CommentIDs, standInID(c.runID, "review", post.Marker, strconv.Itoa(i)))
		}
	}
	return posted
}

// reviewCapturePayload is what a captured review records: what the post
// would have sent, each finding with its place.
func reviewCapturePayload(post ReviewPost) map[string]any {
	findings := make([]map[string]any, 0, len(post.Findings))
	for _, f := range post.Findings {
		finding := map[string]any{"title": f.Title, "body": f.Body}
		if f.Place != nil {
			finding["path"], finding["line"] = f.Place.Path, f.Place.Line
			if f.Place.StartLine > 0 {
				finding["start_line"] = f.Place.StartLine
			}
			if f.Place.Side != "" {
				finding["side"] = f.Place.Side
			}
		}
		findings = append(findings, finding)
	}
	rulings := post.Rulings
	if rulings == nil {
		rulings = []string{}
	}
	captured := map[string]any{"pr": post.Number, "commit_id": post.CommitID, "event": post.Event, "summary": post.Summary,
		"findings": findings, "rulings": rulings, "footer": post.Footer, "marker": post.Marker}
	if len(post.BodyLines) > 0 {
		captured["body_lines"] = post.BodyLines
	}
	return captured
}
