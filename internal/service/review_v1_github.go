package service

import "context"

// githubReviewPublisher is legato-v1's Publisher, github: it posts one pull
// request's review as the reviewer App, and finds one by its marker before
// a post is tried again. Nothing else: the verdict, the X2 guard, footers,
// markers, retries and bookkeeping stay with the loop (post, and
// approveSettled for the later APPROVE).
type githubReviewPublisher struct{}

func (githubReviewPublisher) Publish(ctx context.Context, in ReviewPublishInput) (PostedReview, error) {
	return in.GitHub.PostReview(ctx, in.Post)
}

func (githubReviewPublisher) Find(ctx context.Context, in ReviewPublishInput) (PostedReview, bool, error) {
	return in.GitHub.FindReview(ctx, in.Post)
}
