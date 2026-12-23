package handofftest

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// Review passes judge against the ticket as it is now (LEG-1119): each
// pass reads it from its source, and a change since the build started
// reaches the reviewer and the posted review.

// tickets is each card's ticket as its source has it now, or err.
type tickets struct {
	mu  sync.Mutex
	now map[string]store.Task
	err error
}

func (f *tickets) RefreshTicket(_ context.Context, taskID string, _ bool) (*store.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	t, ok := f.now[taskID]
	if !ok {
		return nil, service.ErrNotATicket
	}
	return &t, nil
}

func withTickets(source *tickets) ReviewPassOptions {
	return ReviewPassOptions{Runtime: func(o service.ReviewPassOptions) service.ReviewPassOptions {
		o.Config, o.Advert = ReviewPassOptions{}.config, ReviewPassOptions{}.advert
		o.Tickets = source
		return o
	}}
}

// burnliteTicket is LEG-7 as Burnlite has it, with text.
func burnliteTicket(text string) store.Task {
	provider, key := service.BurnliteIntegration, "LEG-7"
	return store.Task{ID: "LEG-7", Title: "Fix login", Status: "Doing", Provider: &provider, RemoteID: &key, RemoteDescriptionMD: text}
}

// passPrompt is pass's recorded prompt on the loop of the review-loop run.
func (s ship) passPrompt(t *testing.T, pass int) string {
	t.Helper()
	rec, err := s.worker.Store.GetHandoffReviewPass(context.Background(), s.child(t).Run.TaskID, pass)
	if err != nil || rec.Prompt == nil {
		t.Fatalf("pass %d: %+v, %v", pass, rec, err)
	}
	return *rec.Prompt
}

// postedLines are the body lines of every review posted.
func (s ship) postedLines() string {
	var lines []string
	for _, post := range s.worker.ReviewGitHub.Posted() {
		lines = append(lines, post.BodyLines...)
	}
	return strings.Join(lines, "\n")
}

// A Burnlite ticket changed between the build and pass 1: pass 1's
// reviewer is given the change and told to block on it, and its review
// says so.
func TestATicketChangedSinceTheBuildReachesPassOneAndItsReview(t *testing.T) {
	source := &tickets{now: map[string]store.Task{"LEG-7": burnliteTicket("Also log out every other session.")}}
	s := startShip(t, withTickets(source))
	s.tick()
	prompt := s.passPrompt(t, 1)
	for _, want := range []string{"Also log out every other session.", "### The ticket changed since the build started", "+Also log out every other session.", "`blocking`"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("pass 1's prompt lacks %q:\n%s", want, prompt)
		}
	}
	s.submit(t, s.child(t).Run.TaskID, service.ReviewSubmission{Summary: "The other sessions stay logged in.", Findings: []service.SubmittedFinding{{
		PR: 12, Severity: "blocking", Title: "Other sessions are not logged out", Body: "The ticket now asks for it (changed since the build).",
		FailureScenario: "A stolen session stays valid after the password reset."}}})
	s.tick()
	if got := s.postedLines(); !strings.Contains(got, "Requirements: the ticket changed since the build started") {
		t.Errorf("the posted review's lines:\n%s", got)
	}
}

// An unchanged ticket gives no word of requirements in the prompt or the
// review.
func TestAnUnchangedTicketAddsNothingToTheReview(t *testing.T) {
	source := &tickets{now: map[string]store.Task{"LEG-7": burnliteTicket("")}}
	s := startShip(t, withTickets(source))
	s.tick()
	prompt := s.passPrompt(t, 1)
	for _, noise := range []string{"changed since", "could not read", "card's copy"} {
		if strings.Contains(prompt, noise) {
			t.Errorf("pass 1's prompt says %q:\n%s", noise, prompt)
		}
	}
	s.submit(t, s.child(t).Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	s.tick()
	if got := s.postedLines(); strings.Contains(got, "Requirements") {
		t.Errorf("the posted review's lines:\n%s", got)
	}
}

// Burnlite unreachable: the pass runs on the card's copy and says so.
func TestAnUnreachableTicketSourceStillReviewsAndSaysSo(t *testing.T) {
	source := &tickets{err: errors.New("burnlite: connection refused")}
	s := startShip(t, withTickets(source))
	s.tick()
	prompt := s.passPrompt(t, 1)
	if !strings.Contains(prompt, "Legato could not read LEG-7 from Burnlite now (burnlite: connection refused)") {
		t.Errorf("pass 1's prompt:\n%s", prompt)
	}
	s.submit(t, s.child(t).Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	s.tick()
	if got := s.postedLines(); !strings.Contains(got, "used the last version it knew") {
		t.Errorf("the posted review's lines:\n%s", got)
	}
}
