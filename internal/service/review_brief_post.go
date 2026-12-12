package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// Posting a review brief to its pull requests (review brief 3/3): one
// comment per open pull request of the loop, as the reviewer App (never an
// agent's token), holding that pull request's items, with the stack-wide
// ones (no lines) on the top pull request. A later post updates the same
// comment, one whose items all resolved included; one GitHub no longer has
// is posted again.

// ReviewBriefGitHub updates a comment Legato posted (ReviewPublisher); the
// review engine's GitHub must have it to post briefs.
type ReviewBriefGitHub interface {
	UpdateIssueComment(ctx context.Context, who GitHubIdentity, repo string, commentID int64, body string, marker CommentMarker) error
}

// ErrBriefPostUnavailable is a post this Legato cannot make: no reviewer
// App, or a brief not written yet.
var ErrBriefPostUnavailable = errors.New("the review brief cannot be posted")

// briefPostMarker names the comment of a loop's brief on one pull request.
func briefPostMarker(loopID string, pr int) CommentMarker {
	return CommentMarker{Kind: MarkerBrief, Key: fmt.Sprintf("brief:%s:%d", loopID, pr)}
}

// PostBrief posts a ready brief to its loop's open pull requests, or
// updates the comments an earlier post made, and returns what each pull
// request holds now.
func (s *ReviewPassService) PostBrief(ctx context.Context, briefID string) ([]store.ReviewBriefPost, error) {
	brief, err := s.db.GetReviewBrief(ctx, briefID)
	if err != nil {
		return nil, err
	}
	if brief.State == BriefStale {
		return nil, fmt.Errorf("%w: %w", ErrBriefPostUnavailable, ErrBriefStale)
	}
	if brief.State != store.ReviewBriefReady {
		return nil, fmt.Errorf("%w: brief %s is %s, not written yet", ErrBriefPostUnavailable, brief.ID, brief.State)
	}
	view, err := reviewBriefView(ctx, s.db, brief)
	if err != nil {
		return nil, err
	}
	rec, err := s.db.GetReviewLoop(ctx, brief.LoopID)
	if err != nil {
		return nil, err
	}
	gh := s.github(ctx, rec.Repo)
	poster, ok := gh.(ReviewBriefGitHub)
	if gh == nil || !ok {
		return nil, fmt.Errorf("%w: this Legato has no reviewer App to post with", ErrBriefPostUnavailable)
	}
	layers, err := s.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	var open []store.ReviewLoopPR
	for _, l := range layers {
		if l.State == "" || l.State == "open" {
			open = append(open, l)
		}
	}
	if len(open) == 0 {
		return nil, fmt.Errorf("%w: none of the loop's pull requests is open", ErrBriefPostUnavailable)
	}
	top := open[len(open)-1].Number
	var posts []store.ReviewBriefPost
	for _, layer := range open {
		var mine []ReviewBriefItemView
		for _, item := range view.Items {
			if item.Change == BriefChangeResolved {
				continue
			}
			on := top
			if len(item.Anchors) > 0 {
				on = item.Anchors[0].PR
			}
			if on == layer.Number {
				mine = append(mine, item)
			}
		}
		if len(mine) == 0 && layer.Number != top {
			// Only the top says when nothing needs a person, unless an
			// earlier brief left a comment here: it is brought up to date.
			if _, err := s.db.ReviewBriefPost(ctx, rec.ID, layer.Number); err != nil {
				continue
			}
		}
		body := briefCommentBody(rec.Repo, view, mine, layer.Number, top, len(open) > 1)
		post, err := s.postBriefComment(ctx, poster, rec, brief.ID, layer.Number, body)
		if err != nil {
			return posts, fmt.Errorf("posting the brief to #%d: %w", layer.Number, err)
		}
		posts = append(posts, post)
	}
	return posts, nil
}

// postBriefComment updates the comment a loop's brief has on a pull
// request, or posts one (again, when GitHub no longer has it).
func (s *ReviewPassService) postBriefComment(ctx context.Context, poster ReviewBriefGitHub, rec *store.ReviewLoop, briefID string, pr int, body string) (store.ReviewBriefPost, error) {
	marker := briefPostMarker(rec.ID, pr)
	post := store.ReviewBriefPost{LoopID: rec.ID, PR: pr, Marker: marker.Key, BriefID: briefID, PostedAt: s.now()}
	if earlier, err := s.db.ReviewBriefPost(ctx, rec.ID, pr); err == nil && earlier.CommentID != 0 {
		err := poster.UpdateIssueComment(ctx, AsReviewer, rec.Repo, earlier.CommentID, body, marker)
		if err == nil {
			post.CommentID = earlier.CommentID
			return post, s.db.SaveReviewBriefPost(ctx, post)
		}
		if !errors.Is(err, ErrCommentGone) {
			return post, err
		}
	}
	id, err := s.github(ctx, rec.Repo).PostIssueComment(ctx, AsReviewer, rec.Repo, pr, body, marker)
	if err != nil {
		return post, err
	}
	post.CommentID = id
	return post, s.db.SaveReviewBriefPost(ctx, post)
}

// autoPostBrief posts a brief that was just written when
// review_passes.brief_post is on, once: a failure is logged and noted on
// the brief, never the step's.
func (c *ReviewRunCaller) autoPostBrief(ctx context.Context, brief *store.ReviewBrief) {
	if !c.engine.config().BriefPost {
		return
	}
	if posts, err := c.engine.db.ReviewBriefPostsOf(ctx, brief.LoopID); err == nil {
		for _, p := range posts {
			if p.BriefID == brief.ID {
				return // posted already
			}
		}
	}
	if _, err := c.engine.PostBrief(ctx, brief.ID); err != nil {
		log.Printf("review passes: posting brief %s: %v", brief.ID, err)
		_, _ = c.engine.db.UpdateReviewBrief(ctx, brief.ID, func(b *store.ReviewBrief) error {
			b.Reason = "not posted to GitHub: " + err.Error()
			return nil
		})
	}
}

// briefOutcomeLine is what a brief comment says of an item's outcome: the
// revision it was given in when carried over, or an earlier outcome of an
// item that changed since; "" for none.
func briefOutcomeLine(item ReviewBriefItemView) string {
	switch {
	case item.Outcome != "" && item.CarriedRevision > 0:
		return fmt.Sprintf("\n_The operator %s it in revision %d._\n", item.Outcome, item.CarriedRevision)
	case item.Outcome != "":
		return fmt.Sprintf("\n_The operator %s it._\n", item.Outcome)
	case item.PriorOutcome != "":
		return fmt.Sprintf("\n_The operator %s it in revision %d; it has changed since._\n", item.PriorOutcome, item.PriorRevision)
	}
	return ""
}

// noMentions keeps text posted to GitHub from mentioning anyone.
func noMentions(text string) string { return strings.ReplaceAll(text, "@", "@​") }

// briefCommentBody is a brief's comment on one pull request: its items,
// each with why a person must look, the check, the source and the lines,
// or that nothing needs a human.
func briefCommentBody(repo string, view *ReviewBriefView, items []ReviewBriefItemView, pr, top int, stack bool) string {
	var b strings.Builder
	b.WriteString("## Review brief\n\n")
	switch {
	case len(items) == 0:
		b.WriteString("Nothing needs a human.")
		if stack {
			b.WriteString(" (The stack's other pull requests carry their own items, if any.)")
		}
		b.WriteString("\n")
	case len(items) == 1:
		b.WriteString("1 thing needs a human here.\n")
	default:
		fmt.Fprintf(&b, "%d things need a human here.\n", len(items))
	}
	if stack && pr == top {
		b.WriteString("\nItems about the whole stack are on this pull request.\n")
	}
	for i, item := range items {
		fmt.Fprintf(&b, "\n### %d. %s: %s (%s)\n\n", i+1, BriefKindLabel(item.Kind), noMentions(item.Title), item.Severity)
		fmt.Fprintf(&b, "**Why a human:** %s\n\n", noMentions(item.WhyHuman))
		if item.Recommendation != "" {
			fmt.Fprintf(&b, "**Recommendation:** %s\n\n", noMentions(item.Recommendation))
		}
		fmt.Fprintf(&b, "**Check:** %s\n", noMentions(item.Check))
		if item.Source.Type != "" {
			source := item.Source.Type
			if item.Source.Ref != "" {
				source += " " + item.Source.Ref
			}
			fmt.Fprintf(&b, "\n**Source:** %s\n", noMentions(source))
		}
		for _, a := range item.Anchors {
			sha := a.HeadSHA
			if sha == "" {
				sha = view.Heads[strconv.Itoa(a.PR)]
			}
			fmt.Fprintf(&b, "\n**Where:** [`%s:%d–%d`](https://github.com/%s/blob/%s/%s#L%d-L%d)\n", a.Path, a.StartLine, a.EndLine, repo, sha, a.Path, a.StartLine, a.EndLine)
		}
		b.WriteString(briefOutcomeLine(item))
	}
	fmt.Fprintf(&b, "\n---\nReview brief revision %d, written by Legato after the review loop approved.", view.Revision)
	return b.String()
}
