package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func briefFixture(loopID, task string) ReviewBrief {
	return ReviewBrief{LoopID: loopID, RunID: "run-1", AttemptID: "a-brief", StepPath: "review/brief", HostTask: "host-run-1",
		TaskID: task, State: ReviewBriefCollecting, Heads: `{"12":"abc"}`, Signals: `{}`, StartedAt: loopAt}
}

func TestAReviewBriefRoundTripsWithItsItemsAndOutcomes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	brief, err := s.InsertReviewBrief(ctx, briefFixture("rl-1", "card-1"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(brief.ID, "rb-") || brief.Revision != 1 || brief.State != ReviewBriefCollecting {
		t.Fatalf("inserted %+v", brief)
	}
	if got, err := s.ReviewBriefForAttempt(ctx, "run-1", "a-brief"); err != nil || got.ID != brief.ID {
		t.Fatalf("for attempt: %v, %+v", err, got)
	}
	if _, err := s.ReviewBriefForAttempt(ctx, "run-1", "other"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another attempt: %v", err)
	}
	updated, err := s.UpdateReviewBrief(ctx, brief.ID, func(b *ReviewBrief) error {
		b.State, b.ExecutionID = ReviewBriefBriefing, "exec-1"
		return nil
	})
	if err != nil || updated.State != ReviewBriefBriefing || updated.ExecutionID != "exec-1" {
		t.Fatalf("update: %v, %+v", err, updated)
	}
	items := []ReviewBriefItem{
		{ID: "bi-1", Key: "k1", Kind: "decision", Severity: "high", Title: "One", WhyHuman: "w", CheckText: "c", Source: `{"type":"triage"}`, Anchors: `[]`, Change: "new"},
		{ID: "bi-2", Key: "k2", Kind: "unverified", Severity: "low", Title: "Two", WhyHuman: "w", CheckText: "c", Source: `{}`, Anchors: `[]`, Change: "new"},
	}
	if err := s.ReplaceReviewBriefItems(ctx, brief.ID, items, false, loopAt); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetReviewBrief(ctx, brief.ID)
	if err != nil || got.State != ReviewBriefReady || got.EndedAt != loopAt || got.NothingNeeded {
		t.Fatalf("after items: %v, %+v", err, got)
	}
	listed, err := s.ListReviewBriefItems(ctx, brief.ID)
	if err != nil || len(listed) != 2 || listed[0].ID != "bi-1" || listed[0].Seq != 1 || listed[1].Seq != 2 {
		t.Fatalf("items: %v, %+v", err, listed)
	}
	if err := s.SetReviewBriefItemOutcome(ctx, brief.ID, "bi-2", "acknowledged", "fine", "operator", loopAt); err != nil {
		t.Fatal(err)
	}
	if err := s.SetReviewBriefItemOutcome(ctx, brief.ID, "bi-9", "acknowledged", "", "", loopAt); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown item: %v", err)
	}
	listed, _ = s.ListReviewBriefItems(ctx, brief.ID)
	if listed[1].Outcome != "acknowledged" || listed[1].OutcomeNote != "fine" || listed[1].OutcomeBy != "operator" || listed[1].OutcomeAt != loopAt {
		t.Fatalf("outcome: %+v", listed[1])
	}
	// Replacing the items again replaces them all.
	if err := s.ReplaceReviewBriefItems(ctx, brief.ID, nil, true, loopAt); err != nil {
		t.Fatal(err)
	}
	if listed, _ := s.ListReviewBriefItems(ctx, brief.ID); len(listed) != 0 {
		t.Fatalf("items after replace: %+v", listed)
	}
	if got, _ := s.GetReviewBrief(ctx, brief.ID); !got.NothingNeeded {
		t.Fatal("nothing_needed not kept")
	}
}

func TestReviewBriefsAreRevisionedPerLoopAndFoundLatestByLoopAndTask(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	first, err := s.InsertReviewBrief(ctx, briefFixture("rl-1", "card-1"))
	if err != nil {
		t.Fatal(err)
	}
	second := briefFixture("rl-1", "card-1")
	second.AttemptID, second.PreviousID = "a-2", first.ID
	got, err := s.InsertReviewBrief(ctx, second)
	if err != nil || got.Revision != 2 || got.PreviousID != first.ID {
		t.Fatalf("second: %v, %+v", err, got)
	}
	other, err := s.InsertReviewBrief(ctx, briefFixture("rl-2", "card-2"))
	if err != nil || other.Revision != 1 {
		t.Fatalf("another loop's: %v, %+v", err, other)
	}
	if latest, err := s.LatestReviewBrief(ctx, "rl-1"); err != nil || latest.ID != got.ID {
		t.Fatalf("latest by loop: %v, %+v", err, latest)
	}
	if latest, err := s.LatestReviewBriefForTask(ctx, "card-1"); err != nil || latest.ID != got.ID {
		t.Fatalf("latest by task: %v, %+v", err, latest)
	}
	if _, err := s.LatestReviewBrief(ctx, "rl-none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no brief: %v", err)
	}
	if _, err := s.LatestReviewBriefForTask(ctx, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no task: %v", err)
	}
	if all, err := s.ListReviewBriefs(ctx, "rl-1"); err != nil || len(all) != 2 || all[0].Revision != 1 {
		t.Fatalf("list: %v, %+v", err, all)
	}
	// One revision per loop: a second row at the same revision is refused.
	dup := briefFixture("rl-1", "card-1")
	dup.ID, dup.Revision = NewReviewBriefID(), 2
	if _, err := s.db.NamedExecContext(ctx, `INSERT INTO review_briefs (`+reviewBriefColumns+`) VALUES (`+reviewBriefValues+`)`, dup); err == nil {
		t.Fatal("a second brief at revision 2 was taken")
	}
}

func TestAReviewBriefPostIsSavedOncePerPullRequest(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.ReviewBriefPost(ctx, "rl-1", 12); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before: %v", err)
	}
	if err := s.SaveReviewBriefPost(ctx, ReviewBriefPost{LoopID: "rl-1", PR: 12, CommentID: 7, Marker: "m", BriefID: "rb-1", PostedAt: loopAt}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveReviewBriefPost(ctx, ReviewBriefPost{LoopID: "rl-1", PR: 12, CommentID: 7, Marker: "m", BriefID: "rb-2", PostedAt: loopAt}); err != nil {
		t.Fatal(err)
	}
	post, err := s.ReviewBriefPost(ctx, "rl-1", 12)
	if err != nil || post.CommentID != 7 || post.BriefID != "rb-2" {
		t.Fatalf("post: %v, %+v", err, post)
	}
}

func TestReviewBriefOutcomesAreCountedByKind(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	brief, _ := s.InsertReviewBrief(ctx, briefFixture("rl-1", "card-1"))
	items := []ReviewBriefItem{
		{ID: "bi-1", Key: "k1", Kind: "decision", Severity: "high", Change: "new"},
		{ID: "bi-2", Key: "k2", Kind: "decision", Severity: "low", Change: "new"},
		{ID: "bi-3", Key: "k3", Kind: "unverified", Severity: "low", Change: "new"},
		{ID: "bi-4", Key: "k4", Kind: "unverified", Severity: "low", Change: "resolved", Outcome: "acknowledged"},
	}
	if err := s.ReplaceReviewBriefItems(ctx, brief.ID, items, false, loopAt); err != nil {
		t.Fatal(err)
	}
	_ = s.SetReviewBriefItemOutcome(ctx, brief.ID, "bi-1", "acknowledged", "", "", loopAt)
	_ = s.SetReviewBriefItemOutcome(ctx, brief.ID, "bi-2", "acknowledged", "", "", loopAt)
	counts, err := s.ReviewBriefOutcomeCounts(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, c := range counts {
		got[c.Kind+"/"+c.Outcome] = c.Count
	}
	// A resolved row is the earlier brief's item, counted there.
	if len(got) != 2 || got["decision/acknowledged"] != 2 || got["unverified/"] != 1 {
		t.Fatalf("counts %v", got)
	}
}

func TestTheLatestReviewBriefOfAPullRequestIsFoundThroughItsLoops(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	loop := mustOpen(t, s, runLoop(t, s, "run-1", "acme/widget", 12, 13))
	if _, err := s.LatestReviewBriefForPR(ctx, "acme/widget", 13); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before: %v", err)
	}
	first, _ := s.InsertReviewBrief(ctx, briefFixture(loop.ID, "card-1"))
	second := briefFixture(loop.ID, "card-1")
	second.AttemptID = "a-2"
	latest, _ := s.InsertReviewBrief(ctx, second)
	got, err := s.LatestReviewBriefForPR(ctx, "ACME/widget", 13)
	if err != nil || got.ID != latest.ID || got.ID == first.ID {
		t.Fatalf("latest for #13: %v, %+v", err, got)
	}
	if _, err := s.LatestReviewBriefForPR(ctx, "acme/widget", 14); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another pull request: %v", err)
	}
}

// The review queue holds each loop's newest ready brief until the operator
// completes or removes it; a later revision enters it again.
func TestEachLoopsNewestReadyBriefIsQueuedUntilMarkedDone(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	ready := func(loopID string) *ReviewBrief {
		t.Helper()
		b, err := s.InsertReviewBrief(ctx, briefFixture(loopID, "card-1"))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ReplaceReviewBriefItems(ctx, b.ID, nil, true, ""); err != nil {
			t.Fatal(err)
		}
		return b
	}
	first := ready("rl-1")
	second := ready("rl-1")
	other := ready("rl-2")
	if _, err := s.InsertReviewBrief(ctx, briefFixture("rl-1", "card-1")); err != nil { // rev 3, still collecting
		t.Fatal(err)
	}
	queued, err := s.ListQueuedReviewBriefs(ctx)
	if err != nil || len(queued) != 2 {
		t.Fatalf("queued %v, %+v", err, queued)
	}
	ids := map[string]bool{queued[0].ID: true, queued[1].ID: true}
	if !ids[second.ID] || !ids[other.ID] || ids[first.ID] {
		t.Fatalf("queued %+v, want %s and %s", queued, second.ID, other.ID)
	}
	done, err := s.MarkReviewBriefsQueueDone(ctx, []string{"rl-1", "rl-1", "rl-9"}, "")
	if err != nil || len(done) != 1 || done[0] != "rl-1" {
		t.Fatalf("done %v, %v", done, err)
	}
	queued, _ = s.ListQueuedReviewBriefs(ctx)
	if len(queued) != 1 || queued[0].ID != other.ID {
		t.Fatalf("after done %+v", queued)
	}
	third := ready("rl-1")
	queued, _ = s.ListQueuedReviewBriefs(ctx)
	if len(queued) != 2 || (queued[0].ID != third.ID && queued[1].ID != third.ID) {
		t.Fatalf("a new revision is queued again: %+v", queued)
	}
	if got, err := s.LatestWrittenReviewBrief(ctx, "rl-1"); err != nil || got.ID != third.ID {
		t.Fatalf("latest written %v, %+v", err, got)
	}
	// Stale, it leaves the queue, and no older revision takes its place.
	if _, err := s.UpdateReviewBrief(ctx, third.ID, func(b *ReviewBrief) error {
		b.State = ReviewBriefStale
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if queued, err = s.ListQueuedReviewBriefs(ctx); err != nil || len(queued) != 1 || queued[0].ID != other.ID {
		t.Fatalf("with the newest stale %+v, %v", queued, err)
	}
	if got, err := s.LatestWrittenReviewBrief(ctx, "rl-1"); err != nil || got.ID != third.ID {
		t.Fatalf("latest written, stale %v, %+v", err, got)
	}
}

// A brief item's questions and answers are kept by the loop and the item's
// key, so a later revision's item answers the same question.
func TestABriefItemsAnswerReplacesTheAnswerToItsNewestQuestion(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	if _, err := s.ReplaceLatestReviewBriefAnswer(ctx, ReviewBriefMessage{LoopID: "rl-1", ItemKey: "k", Author: "agent", Body: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an answer with no question: %v", err)
	}
	q, err := s.InsertReviewBriefMessage(ctx, ReviewBriefMessage{LoopID: "rl-1", BriefID: "rb-1", ItemID: "bi-1", ItemKey: "k", TaskID: "t", Kind: "question", Author: "user", Body: "why?"})
	if err != nil || q.DeliveredAt != nil {
		t.Fatalf("question %v, %+v", err, q)
	}
	if err := s.MarkReviewBriefMessageDelivered(ctx, q.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReplaceLatestReviewBriefAnswer(ctx, ReviewBriefMessage{LoopID: "rl-1", ItemKey: "k", Author: "agent", Body: "first"}); err != nil {
		t.Fatal(err)
	}
	a, err := s.ReplaceLatestReviewBriefAnswer(ctx, ReviewBriefMessage{LoopID: "rl-1", ItemKey: "k", Author: "agent", Body: "second"})
	if err != nil || a.ItemID != "bi-1" || a.BriefID != "rb-1" || a.Kind != "answer" {
		t.Fatalf("answer %v, %+v", err, a)
	}
	msgs, _ := s.ListReviewBriefMessages(ctx, "rl-1")
	if len(msgs) != 2 || msgs[0].DeliveredAt == nil || msgs[1].Body != "second" {
		t.Fatalf("messages %+v", msgs)
	}
	if item, err := s.ReviewBriefItemByID(ctx, "bi-nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown item %v, %+v", err, item)
	}
}

// An outcome carried over from an earlier revision keeps the revision it
// was given in, and the earlier outcome of a reopened item is kept beside
// it; a new outcome given here is no longer carried (LEG-775).
func TestABriefItemKeepsWhereACarriedOrEarlierOutcomeCameFrom(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	brief, _ := s.InsertReviewBrief(ctx, briefFixture("rl-1", "card-1"))
	items := []ReviewBriefItem{
		{ID: "bi-1", Key: "k1", Kind: "decision", Severity: "high", Change: "unchanged",
			Outcome: "acknowledged", OutcomeNote: "seen", OutcomeBy: "operator", OutcomeAt: loopAt, CarriedRevision: 1},
		{ID: "bi-2", Key: "k2", Kind: "decision", Severity: "low", Change: "changed",
			PriorOutcome: "flagged", PriorOutcomeNote: "bound it", PriorRevision: 2},
	}
	if err := s.ReplaceReviewBriefItems(ctx, brief.ID, items, false, loopAt); err != nil {
		t.Fatal(err)
	}
	listed, _ := s.ListReviewBriefItems(ctx, brief.ID)
	if listed[0].CarriedRevision != 1 || listed[0].Outcome != "acknowledged" || listed[0].OutcomeNote != "seen" {
		t.Fatalf("carried item %+v", listed[0])
	}
	if listed[1].PriorOutcome != "flagged" || listed[1].PriorOutcomeNote != "bound it" || listed[1].PriorRevision != 2 || listed[1].Outcome != "" {
		t.Fatalf("reopened item %+v", listed[1])
	}
	if err := s.SetReviewBriefItemOutcome(ctx, brief.ID, "bi-1", "flagged", "look again", "operator", loopAt); err != nil {
		t.Fatal(err)
	}
	if listed, _ := s.ListReviewBriefItems(ctx, brief.ID); listed[0].CarriedRevision != 0 || listed[0].Outcome != "flagged" {
		t.Fatalf("after a new outcome %+v", listed[0])
	}
}

// An acknowledgement carried into a later revision is counted once, in
// the brief where the operator gave it.
func TestACarriedOutcomeIsCountedOnce(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	brief, _ := s.InsertReviewBrief(ctx, briefFixture("rl-1", "card-1"))
	items := []ReviewBriefItem{
		{ID: "bi-1", Key: "k1", Kind: "decision", Severity: "high", Change: "new", Outcome: "acknowledged"},
		{ID: "bi-2", Key: "k1", Kind: "decision", Severity: "high", Change: "unchanged", Outcome: "acknowledged", CarriedRevision: 1},
	}
	if err := s.ReplaceReviewBriefItems(ctx, brief.ID, items, false, loopAt); err != nil {
		t.Fatal(err)
	}
	counts, err := s.ReviewBriefOutcomeCounts(ctx, "")
	if err != nil || len(counts) != 1 || counts[0].Count != 1 {
		t.Fatalf("counts %+v, %v", counts, err)
	}
}

// A brief item keeps the briefer's recommendation; one written without it
// has none (LEG-778).
func TestABriefItemKeepsItsRecommendation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	brief, err := s.InsertReviewBrief(ctx, briefFixture("rl-1", "card-1"))
	if err != nil {
		t.Fatal(err)
	}
	items := []ReviewBriefItem{
		{ID: "bi-1", Key: "k1", Kind: "decision", Severity: "high", Title: "One", Recommendation: "Keep the default; revisit after a week."},
		{ID: "bi-2", Key: "k2", Kind: "decision", Severity: "low", Title: "Two"},
	}
	if err := s.ReplaceReviewBriefItems(ctx, brief.ID, items, false, loopAt); err != nil {
		t.Fatal(err)
	}
	listed, err := s.ListReviewBriefItems(ctx, brief.ID)
	if err != nil || listed[0].Recommendation != "Keep the default; revisit after a week." || listed[1].Recommendation != "" {
		t.Fatalf("items %+v, %v", listed, err)
	}
}

// Restoring a loop's entry clears the queue-done mark of its newest ready
// brief, so the entry returns; a loop with no such mark restores nothing
// (LEG-778).
func TestRestoringABriefEntryPutsItBackInTheQueue(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	ready := func(loopID string) *ReviewBrief {
		t.Helper()
		b, err := s.InsertReviewBrief(ctx, briefFixture(loopID, "card-1"))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ReplaceReviewBriefItems(ctx, b.ID, nil, true, ""); err != nil {
			t.Fatal(err)
		}
		return b
	}
	ready("rl-1")
	second := ready("rl-1")
	other := ready("rl-2")
	if _, err := s.MarkReviewBriefsQueueDone(ctx, []string{"rl-1"}, ""); err != nil {
		t.Fatal(err)
	}
	restored, err := s.RestoreReviewBriefsQueue(ctx, []string{"rl-1", "rl-1", "rl-2", "rl-9", ""})
	if err != nil || len(restored) != 1 || restored[0] != "rl-1" {
		t.Fatalf("restored %v, %v", restored, err)
	}
	queued, _ := s.ListQueuedReviewBriefs(ctx)
	ids := map[string]bool{}
	for _, b := range queued {
		ids[b.ID] = true
	}
	if len(queued) != 2 || !ids[second.ID] || !ids[other.ID] {
		t.Fatalf("queued %+v", queued)
	}
}
