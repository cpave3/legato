package handofftest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/service"
)

// What the review loop writes to a pull request (LEG-1113): only what a
// reader on GitHub needs. Checks, Legato's own items and "nothing new" stay
// in Legato.

// PR #2772: seven checks GitHub held (action_required) because the branch
// conflicted with main made seven check items, and each answer became a
// top-level comment. Checks that did not run make no items and nothing is
// posted; the pull request's status says once that they did not run, and
// why.
func TestChecksGitHubHeldForAConflictMakeNoItemsAndPostNothing(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	var held []service.CheckResult
	for _, name := range []string{"Maintenance Mode", "lint", "test", "build", "e2e", "docs", "deploy-preview"} {
		held = append(held, service.CheckResult{Name: name, State: service.CheckNotRun, Conclusion: "action_required"})
	}
	r.worker.ReviewGitHub.SetChecks("aaa111", held...)
	r.worker.ReviewGitHub.SetMergeable(7, "CONFLICTING", "DIRTY")

	r.finish(t)
	if _, err := r.submit(t, service.ReviewSubmission{Summary: "Good."}); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		r.worker.Clock.Advance(3 * time.Minute)
		r.tick()
	}
	if checks := r.checkItems(t); len(checks) != 0 {
		t.Fatalf("check items %+v; want none for checks that did not run", checks)
	}
	if comments, replies := r.worker.ReviewGitHub.Comments(), r.worker.ReviewGitHub.Replies(); len(comments) != 0 || len(replies) != 0 {
		t.Fatalf("posted to the pull request: comments %v, replies %v", comments, replies)
	}
	if typed := r.worker.typedTo("legato-" + r.card); strings.Contains(typed, "failing check") {
		t.Fatalf("the author was told of failing checks: %q", typed)
	}

	rows, err := r.worker.Store.PRStatuses(context.Background(), "acme/widget", []int{7})
	if err != nil || rows[7].Status == "" {
		t.Fatalf("no status of #7: %+v, %v", rows, err)
	}
	var status service.PRStatus
	if err := json.Unmarshal([]byte(rows[7].Status), &status); err != nil {
		t.Fatal(err)
	}
	status.ReadAt = r.worker.Clock.Now()
	verdict := status.Verdict()
	said := 0
	for _, note := range verdict.Notes {
		if strings.Contains(note, "did not run") {
			said++
			if !strings.Contains(note, "conflicts with main") {
				t.Fatalf("the note does not say why: %q", note)
			}
		}
	}
	if said != 1 || verdict.Has(service.PRFailing) {
		t.Fatalf("verdict %+v; want one note that the checks did not run, and no failure", verdict)
	}
}

// Top-level comments from people are answered in one comment on the pull
// request, posted once every one of them is answered, never one each.
func TestAnswersToTopLevelCommentsArePostedAsOneComment(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	issue := service.PRComment{Kind: "issue", ID: 41, Author: "bob", Association: "OWNER", Body: "Does this need a migration?", URL: "i41"}
	r.worker.ReviewGitHub.SetComments(7, ownersReview, issue)
	r.tick()
	r.worker.Clock.Advance(3 * time.Minute)
	r.tick()
	ids := r.commentIDs(t)
	if len(ids) != 2 {
		t.Fatalf("comment items %v", ids)
	}

	r.answer(t, ids[0], service.AnswerReplied, "Split into its own commit.")
	r.tick()
	if comments := r.worker.ReviewGitHub.Comments(); len(comments) != 0 {
		t.Fatalf("posted before every top-level comment was answered: %v", comments)
	}
	r.answer(t, ids[1], service.AnswerReplied, "No: the column is new.")
	r.tick()
	r.tick()
	comments := r.worker.ReviewGitHub.Comments()
	if len(comments) != 1 || !strings.HasPrefix(comments[0], "author: ") ||
		!strings.Contains(comments[0], "Split into its own commit.") || !strings.Contains(comments[0], "No: the column is new.") {
		t.Fatalf("comments %v; want both answers in one", comments)
	}
	for _, id := range ids {
		if item, _ := r.worker.Store.GetHandoffReviewItem(context.Background(), r.card, id); item == nil || !item.Posted {
			t.Fatalf("%s not marked posted: %+v", id, item)
		}
	}
}

// A clean pass after a push says nothing new: when legato-reviews' earlier
// approval still stands on GitHub, nothing is posted; when it was
// dismissed, one approval with a one-line body is.
func TestACleanPassWithNothingNewPostsNoReviewWhileTheApprovalStands(t *testing.T) {
	t.Parallel()
	for _, dismissed := range []bool{false, true} {
		t.Run(fmt.Sprintf("dismissed=%v", dismissed), func(t *testing.T) {
			t.Parallel()
			r := newReviewed(t, ReviewPassOptions{})
			r.finish(t)
			if _, err := r.submit(t, service.ReviewSubmission{Summary: "Good."}); err != nil {
				t.Fatal(err)
			}
			if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 1 || posted[0].Event != service.ReviewApprove {
				t.Fatalf("pass 1 posted %+v", posted)
			}

			// A comment sends it back; the author pushes and finishes.
			r.worker.Clock.Advance(2 * time.Minute)
			r.worker.ReviewGitHub.SetComments(7, ownersReview)
			r.tick()
			r.worker.Clock.Advance(3 * time.Minute)
			r.tick()
			r.answer(t, "c-r-1", service.AnswerFixed, "split it out")
			r.worker.Checkout.Commit(r.branch, "bbb222")
			r.worker.ReviewGitHub.OpenPR(7, r.branch, "bbb222")
			if dismissed {
				r.worker.ReviewGitHub.DismissApproval(7)
				r.worker.ReviewGitHub.SetReviewDecision(7, "REVIEW_REQUIRED")
			}
			r.finish(t)
			if loop := r.loop(t); loop.Pass != 2 {
				t.Fatalf("loop %+v; want pass 2", loop)
			}
			if _, err := r.submit(t, service.ReviewSubmission{Summary: "Verified: the split keeps every caller.\n\nLong detail."}); err != nil {
				t.Fatal(err)
			}
			posted := r.worker.ReviewGitHub.Posted()
			if !dismissed {
				if len(posted) != 1 {
					t.Fatalf("posted %+v; want no second review while the approval stands", posted)
				}
				// The kept pin names the approval it keeps, so its
				// dismissal is seen at the new head.
				pins, err := r.worker.Store.ListHandoffReviewPRs(context.Background(), r.card, 2)
				if err != nil || len(pins) != 1 || pins[0].Event != service.ReviewKept || pins[0].ReviewID != 1 {
					t.Fatalf("pass 2's pins %+v, %v; want pass 1's approval kept by its ID", pins, err)
				}
				if state := r.handoffState(t); state != "done" {
					t.Fatalf("handoff %s; want done on the standing approval", state)
				}
				return
			}
			if len(posted) != 2 || posted[1].Event != service.ReviewApprove || posted[1].CommitID != "bbb222" {
				t.Fatalf("posted %+v; want a new approval at bbb222", posted)
			}
			if got := posted[1]; got.Summary != "No new issues since pass 1." || len(got.BodyLines) != 0 || got.Footer != "" {
				t.Fatalf("approval body %+v; want one line", got)
			}
		})
	}
}

// approvedAt fails the test unless the newest pass of task's loop left pull
// request number approved at head: an APPROVE posted there, or the earlier
// one kept, as GitHub still counts it (LEG-1113).
func approvedAt(t *testing.T, w *Worker, task string, number int, head string) {
	t.Helper()
	ctx := context.Background()
	loop, err := w.Store.GetHandoffReview(ctx, task)
	if err != nil || loop == nil {
		t.Fatalf("loop of %s: %+v, %v", task, loop, err)
	}
	pins, err := w.Store.ListHandoffReviewPRs(ctx, task, loop.Pass)
	if err != nil {
		t.Fatal(err)
	}
	for _, pin := range pins {
		if pin.Number == number && pin.HeadSHA == head && (pin.Event == service.ReviewApprove || pin.Event == service.ReviewKept) {
			return
		}
	}
	t.Fatalf("pass %d left #%d unapproved at %s: %+v", loop.Pass, number, head, pins)
}
