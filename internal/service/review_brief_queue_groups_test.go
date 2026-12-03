package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// askedItem is a brief item the operator asked about.
func askedItem(id, key, title, severity string) store.ReviewBriefItem {
	item := briefItem(id, key, title)
	item.Severity, item.Outcome, item.OutcomeBy = severity, BriefAsked, "operator"
	return item
}

// askQuestion keeps a question about an item, as Ask does.
func askQuestion(t *testing.T, db *store.Store, brief *store.ReviewBrief, itemID, key string) *store.ReviewBriefMessage {
	t.Helper()
	m, err := db.InsertReviewBriefMessage(context.Background(), store.ReviewBriefMessage{LoopID: brief.LoopID, BriefID: brief.ID, ItemID: itemID, ItemKey: key,
		TaskID: "task-1", Kind: "question", Author: "user", Body: "why?"})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A queue entry says how its brief's items stand: what needs the operator,
// what the agent answered, what waits on the agent and what is settled,
// the most severe item that needs them, when the question still waiting
// was asked, whether the gate holds, and what the author agent is doing
// (LEG-778).
func TestABriefEntrySaysHowItsItemsStand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	if err := db.InsertAgentSession(ctx, store.AgentSession{TaskID: "task-1", TmuxSession: "legato-task-1", Command: "claude", Status: "running",
		StartedAt: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateAgentActivity(ctx, "task-1", "working"); err != nil {
		t.Fatal(err)
	}
	loopID := briefLoop(t, db, true, "")
	open := briefItem("bi-1", "k1", "Open")
	open.Severity = BriefSeverityMedium
	acknowledged, flagged, carried, resolved := briefItem("bi-4", "k4", "Acknowledged"), briefItem("bi-5", "k5", "Flagged"), briefItem("bi-6", "k6", "Carried"), briefItem("bi-7", "k7", "Resolved")
	acknowledged.Outcome, flagged.Outcome = BriefAcknowledged, BriefFlagged
	carried.Outcome, carried.CarriedRevision = BriefAcknowledged, 1
	resolved.Severity, resolved.Change = BriefSeverityHigh, BriefChangeResolved
	brief := readyBrief(t, db, loopID, "", open, askedItem("bi-2", "k2", "Answered", BriefSeverityHigh), askedItem("bi-3", "k3", "Waiting", BriefSeverityHigh),
		acknowledged, flagged, carried, resolved)
	askQuestion(t, db, brief, "bi-2", "k2")
	if _, err := db.ReplaceLatestReviewBriefAnswer(ctx, store.ReviewBriefMessage{LoopID: loopID, ItemKey: "k2", Author: "agent", Body: "Because."}); err != nil {
		t.Fatal(err)
	}
	question := askQuestion(t, db, brief, "bi-3", "k3")

	entries := briefEntries(mustQueue(t, svc))
	if len(entries) != 1 {
		t.Fatalf("entries %+v", entries)
	}
	got := entries[0]
	if got.BriefNeed != 1 || got.BriefAnswered != 1 || got.BriefWaiting != 1 || got.BriefSettled != 3 || got.BriefCount != 3 {
		t.Fatalf("counts need %d answered %d waiting %d settled %d (count %d)", got.BriefNeed, got.BriefAnswered, got.BriefWaiting, got.BriefSettled, got.BriefCount)
	}
	if got.BriefTop == nil || got.BriefTop.Severity != BriefSeverityHigh || got.BriefTop.Title != "Answered" {
		t.Fatalf("top %+v", got.BriefTop)
	}
	if asked, err := time.Parse(time.RFC3339, got.BriefAskedAt); err != nil || got.BriefAskedAt != question.CreatedAt {
		t.Fatalf("asked at %q (%v), want %q", got.BriefAskedAt, asked, question.CreatedAt)
	}
	if !got.Held || got.AgentState != "working" {
		t.Fatalf("held %v, agent state %q", got.Held, got.AgentState)
	}
	entry, err := svc.BriefEntry(ctx, loopID)
	if err != nil || entry.Agent == nil || entry.Agent.TaskID != "task-1" || entry.Agent.State != "working" {
		t.Fatalf("entry agent %+v, %v", entry.Agent, err)
	}
}

// With nothing that needs the operator and nothing asked, an entry has no
// top item and no question time; a person author has no agent; an agent
// that is not running has no state.
func TestABriefEntryWithNothingOpenHasNoTopItem(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	person := briefLoop(t, db, false, "", store.ReviewLoopPR{Number: 13, Branch: "b", Base: "main"})
	settled := briefItem("bi-1", "k1", "Settled")
	settled.Outcome = BriefAcknowledged
	readyBrief(t, db, person, "", settled)
	agent := briefLoop(t, db, true, "")
	readyBrief(t, db, agent, "")
	for _, got := range briefEntries(mustQueue(t, svc)) {
		if got.BriefTop != nil || got.BriefAskedAt != "" || got.BriefNeed != 0 || got.Held || got.AgentState != "" {
			t.Fatalf("entry %+v", got)
		}
	}
	if entry, err := svc.BriefEntry(ctx, person); err != nil || entry.Agent != nil {
		t.Fatalf("a person author's entry %+v, %v", entry, err)
	}
	if entry, err := svc.BriefEntry(ctx, agent); err != nil || entry.Agent == nil || entry.Agent.TaskID != "task-1" || entry.Agent.State != "" {
		t.Fatalf("an agent author not running %+v, %v", entry.Agent, err)
	}
}

// Of items equally severe, the brief's first is the top.
func TestABriefsTopItemIsTheFirstOfTheMostSevere(t *testing.T) {
	t.Parallel()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, true, "")
	low, first, second := briefItem("bi-1", "k1", "Low"), briefItem("bi-2", "k2", "First"), briefItem("bi-3", "k3", "Second")
	first.Severity, second.Severity = BriefSeverityMedium, BriefSeverityMedium
	readyBrief(t, db, loopID, "", low, first, second)
	if got := briefEntries(mustQueue(t, svc)); len(got) != 1 || got[0].BriefTop == nil || got[0].BriefTop.Title != "First" {
		t.Fatalf("entries %+v", got)
	}
}

// The queue falls in three groups: what needs the operator, the most severe
// first and then the oldest; what waits on the agent; and what needs
// nothing; the last two newest first (LEG-778).
func TestTheReviewQueueIsGroupedByWhatNeedsTheOperator(t *testing.T) {
	t.Parallel()
	top := func(severity string) *ReviewQueueTop { return &ReviewQueueTop{Severity: severity, Title: severity} }
	items := []ReviewQueueItem{
		{Summary: "nothing old", Kind: ReviewQueueBrief, ActivityAt: "2026-12-01 00:00:01", BriefSettled: 2},
		{Summary: "waiting old", Kind: ReviewQueueBrief, ActivityAt: "2026-12-01 00:00:02", BriefWaiting: 1},
		{Summary: "low new", Kind: ReviewQueueBrief, ActivityAt: "2026-12-01 00:00:09", BriefNeed: 1, BriefTop: top(BriefSeverityLow)},
		{Summary: "tour", Kind: ReviewQueueTour, ActivityAt: "2026-12-01 00:00:03", Unreviewed: 2},
		{Summary: "high answered", Kind: ReviewQueueBrief, ActivityAt: "2026-12-01 00:00:08", BriefAnswered: 1, BriefWaiting: 1, BriefTop: top(BriefSeverityHigh)},
		{Summary: "low old", Kind: ReviewQueueBrief, ActivityAt: "2026-12-01 00:00:04", BriefNeed: 2, BriefTop: top(BriefSeverityLow)},
		{Summary: "nothing new", Kind: ReviewQueueBrief, ActivityAt: "2026-12-01 00:00:07", NothingNeeded: true},
		{Summary: "waiting new", Kind: ReviewQueueBrief, ActivityAt: "2026-12-01 00:00:06", BriefWaiting: 2, BriefSettled: 1},
		{Summary: "medium", Kind: ReviewQueueTour, ActivityAt: "2026-12-01 00:00:05", Unreviewed: 1, BriefTop: top(BriefSeverityMedium), BriefNeed: 1},
	}
	SortReviewQueue(items)
	want := []string{"high answered", "medium", "low old", "low new", "tour", "waiting new", "waiting old", "nothing new", "nothing old"}
	groups := map[string]string{"high answered": ReviewQueueNeeds, "medium": ReviewQueueNeeds, "low old": ReviewQueueNeeds, "low new": ReviewQueueNeeds,
		"tour": ReviewQueueNeeds, "waiting new": ReviewQueueWaiting, "waiting old": ReviewQueueWaiting, "nothing new": ReviewQueueNothing, "nothing old": ReviewQueueNothing}
	for i, item := range items {
		if item.Summary != want[i] {
			t.Fatalf("position %d is %q, want %q (order %v)", i, item.Summary, want[i], summaries(items))
		}
		if group := ReviewQueueGroup(item); group != groups[item.Summary] {
			t.Errorf("%q is in %q, want %q", item.Summary, group, groups[item.Summary])
		}
	}
}

func summaries(items []ReviewQueueItem) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.Summary)
	}
	return out
}

// The Review badge counts only the entries that need the operator.
func TestTheReviewQueueCountIsWhatNeedsTheOperator(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	needs := briefLoop(t, db, true, "")
	readyBrief(t, db, needs, "", briefItem("bi-1", "k1", "Open"))
	waiting := briefLoop(t, db, true, "", store.ReviewLoopPR{Number: 13, Branch: "b", Base: "main"})
	asked := readyBrief(t, db, waiting, "", askedItem("bi-2", "k2", "Asked", BriefSeverityLow))
	askQuestion(t, db, asked, "bi-2", "k2")
	nothing := briefLoop(t, db, true, "", store.ReviewLoopPR{Number: 14, Branch: "c", Base: "main"})
	readyBrief(t, db, nothing, "")
	if queue := mustQueue(t, svc); len(queue) != 3 {
		t.Fatalf("queue %+v", queue)
	}
	if count, err := svc.QueueCount(ctx); err != nil || count != 1 {
		t.Fatalf("count %d, %v", count, err)
	}
}

// Restoring entries is the undo of Complete and Remove: each comes back,
// but items Complete acknowledged stay acknowledged, and the web is told
// (LEG-778).
func TestRestoringBriefEntriesPutsThemBackInTheQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	bus := events.New()
	changed := bus.Subscribe(events.EventReviewChanged)
	svc := NewReviewService(db, newMockTmux(), bus)
	completed := briefLoop(t, db, true, "")
	brief := readyBrief(t, db, completed, "", briefItem("bi-1", "k1", "One"))
	removed := briefLoop(t, db, true, "", store.ReviewLoopPR{Number: 13, Branch: "b", Base: "main"})
	readyBrief(t, db, removed, "")
	if err := svc.CompleteBrief(ctx, completed, brief.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.RemoveBriefs(ctx, []string{removed}); err != nil || n != 1 {
		t.Fatalf("removed %d, %v", n, err)
	}
	if entries := briefEntries(mustQueue(t, svc)); len(entries) != 0 {
		t.Fatalf("entries %+v", entries)
	}
	for len(changed) > 0 {
		<-changed
	}
	n, err := svc.RestoreBriefs(ctx, []string{completed, removed, "rl-none"})
	if err != nil || n != 2 {
		t.Fatalf("restored %d, %v", n, err)
	}
	entries := briefEntries(mustQueue(t, svc))
	if len(entries) != 2 {
		t.Fatalf("entries %+v", entries)
	}
	for _, entry := range entries {
		if entry.LoopID == completed && (entry.BriefSettled != 1 || entry.BriefNeed != 0) {
			t.Fatalf("the completed entry's item is no longer acknowledged: %+v", entry)
		}
	}
	select {
	case event := <-changed:
		if payload, _ := event.Payload.(events.ReviewChangedPayload); payload.TaskID != "task-1" {
			t.Fatalf("event %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("restoring told no one, so the queue on the web would not refresh")
	}
}

// Questions asked through a tour before briefs kept their own (migration
// 171) stay in the tour's transcript; an answer there counts as one, so the
// entry needs the operator rather than waiting on the agent.
func TestATourTranscriptAnswerCountsAsAnswered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, true, "")
	readyBrief(t, db, loopID, "", askedItem("bi-1", "k1", "Answered in the tour", BriefSeverityLow), askedItem("bi-2", "k2", "Asked in the tour", BriefSeverityLow))
	for _, m := range []store.ReviewMessage{
		{TaskID: "task-1", TourID: "rt-1", StepID: "s", Kind: "question", Author: "user", Body: "why?", BriefItemID: "bi-1"},
		{TaskID: "task-1", TourID: "rt-1", StepID: "s", Kind: "answer", Author: "agent", Body: "because", BriefItemID: "bi-1"},
		{TaskID: "task-1", TourID: "rt-1", StepID: "s", Kind: "question", Author: "user", Body: "and this?", BriefItemID: "bi-2"},
	} {
		if _, err := db.InsertReviewMessage(ctx, m, true); err != nil {
			t.Fatal(err)
		}
	}
	entries := briefEntries(mustQueue(t, svc))
	if len(entries) != 1 {
		t.Fatalf("entries %+v", entries)
	}
	got := entries[0]
	if got.BriefAnswered != 1 || got.BriefWaiting != 1 || ReviewQueueGroup(got) != "needs" {
		t.Fatalf("answered %d waiting %d group %q", got.BriefAnswered, got.BriefWaiting, ReviewQueueGroup(got))
	}
	if _, err := time.Parse(time.RFC3339, got.BriefAskedAt); err != nil {
		t.Fatalf("asked at %q: %v", got.BriefAskedAt, err)
	}
	// The brief page shows them too, though no tour carries the brief.
	entry, err := svc.BriefEntry(ctx, loopID)
	if err != nil {
		t.Fatal(err)
	}
	var answers []string
	for _, m := range entry.Brief.Messages {
		if m.Kind == "answer" {
			answers = append(answers, m.BriefItemID+":"+m.Body)
		}
	}
	if len(entry.Brief.Messages) != 3 || len(answers) != 1 || answers[0] != "bi-1:because" {
		t.Fatalf("messages %+v", entry.Brief.Messages)
	}
}
