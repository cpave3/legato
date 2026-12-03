package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// briefLoop opens a review loop on task-1's pull request #12 written by
// task-1's agent, and returns its ID.
func briefLoop(t *testing.T, db *store.Store, agentAuthor bool, cloneDir string, layers ...store.ReviewLoopPR) string {
	t.Helper()
	if len(layers) == 0 {
		layers = []store.ReviewLoopPR{{Number: 12, Branch: "feature", Base: "main", Title: "Add a"}}
	}
	// One loop per host task: each pull request's loop has its own.
	host := fmt.Sprintf("host-%d", layers[0].Number)
	if _, err := db.GetTask(context.Background(), host); err != nil {
		createTask(t, db, host)
	}
	loop, _, err := db.OpenReviewLoop(context.Background(), store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun, RunID: "wr-" + host,
		StepPath: "review/open", AttemptID: "a-1", HostTask: host, Repo: "acme/widget", Scope: "stack", Brief: true, HumanGate: HumanGateReady,
		AgentAuthor: agentAuthor, AuthorTask: authorTask(t, db, agentAuthor, layers[0].Number), CloneDir: cloneDir}, PRs: layers})
	if err != nil {
		t.Fatal(err)
	}
	return loop.ID
}

// authorTask is the agent that wrote a loop's pull request: task-1's for
// #12, another task's for any other (an agent authors one open loop).
func authorTask(t *testing.T, db *store.Store, agent bool, number int) string {
	t.Helper()
	switch {
	case !agent:
		return ""
	case number == 12:
		return "task-1"
	}
	id := fmt.Sprintf("author-%d", number)
	createTask(t, db, id)
	return id
}

// readyBrief writes a ready brief of a loop about task-1 with the given
// items (none: nothing needs the operator).
func readyBrief(t *testing.T, db *store.Store, loopID string, heads string, items ...store.ReviewBriefItem) *store.ReviewBrief {
	t.Helper()
	ctx := context.Background()
	brief, err := db.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: loopID, RunID: "wr-1", AttemptID: "a-brief", HostTask: "host-1", TaskID: "task-1",
		State: store.ReviewBriefBriefing, Heads: heads})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceReviewBriefItems(ctx, brief.ID, items, len(items) == 0, ""); err != nil {
		t.Fatal(err)
	}
	brief, _ = db.GetReviewBrief(ctx, brief.ID)
	return brief
}

func briefItem(id, key, title string) store.ReviewBriefItem {
	return store.ReviewBriefItem{ID: id, Key: key, Kind: BriefKindDecision, Severity: BriefSeverityLow, Title: title, Change: BriefChangeNew}
}

func briefEntries(items []ReviewQueueItem) []ReviewQueueItem {
	var out []ReviewQueueItem
	for _, item := range items {
		if item.Kind == ReviewQueueBrief {
			out = append(out, item)
		}
	}
	return out
}

// With agents.reviews off the task has no tour at all: the brief is a
// queue entry of its own, and the gate's link opens it.
func TestABriefWithNoTourIsAReviewQueueEntryOfItsOwn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, true, "")
	brief := readyBrief(t, db, loopID, "", briefItem("bi-1", "k1", "One"), briefItem("bi-2", "k2", "Two"))

	queue, err := svc.Queue(ctx)
	if err != nil || len(queue) != 1 {
		t.Fatalf("queue %+v, %v", queue, err)
	}
	got := queue[0]
	if got.Kind != ReviewQueueBrief || got.TourID != "" || got.LoopID != loopID || got.BriefID != brief.ID || got.BriefCount != 2 ||
		got.Summary != "PR #12: 2 things need you" || got.TaskID != "task-1" || got.LoopState != store.ReviewLoopOpenState || got.ActivityAt == "" {
		t.Fatalf("entry %+v", got)
	}
	if count, err := svc.QueueCount(ctx); err != nil || count != 1 {
		t.Fatalf("count %d, %v", count, err)
	}
	if link := BriefLink(ctx, db, brief); link != "/review/brief/"+loopID {
		t.Fatalf("link %q", link)
	}
	entry, err := svc.BriefEntry(ctx, loopID)
	if err != nil || entry.Brief.ID != brief.ID || len(entry.Brief.Items) != 2 || entry.TourID != "" || len(entry.PRs) != 1 || entry.PRs[0].Number != 12 ||
		entry.Summary != "PR #12: 2 things need you" || entry.QueueDone {
		t.Fatalf("entry view %+v, %v", entry, err)
	}
}

// The tour every spawn starts capturing never becomes ready with reviews
// off: it neither hides the brief nor adds an entry of its own.
func TestACapturingTourNeitherHidesNorDuplicatesTheBrief(t *testing.T) {
	t.Parallel()
	f := newReviewFixture(t)
	ctx := context.Background()
	loopID := briefLoop(t, f.store, true, "")
	brief := readyBrief(t, f.store, loopID, "", briefItem("bi-1", "k1", "One"))
	queue, err := f.svc.Queue(ctx)
	if err != nil || len(queue) != 1 || queue[0].Kind != ReviewQueueBrief || queue[0].BriefID != brief.ID {
		t.Fatalf("queue %+v, %v", queue, err)
	}
	if link := BriefLink(ctx, f.store, brief); link != "/review/brief/"+loopID {
		t.Fatalf("link %q, want the brief entry, not the capturing tour", link)
	}
}

// A brief that needs nothing still shows, below one with items that need
// the operator.
func TestAnEmptyBriefShowsAndSortsBelowOneThatNeedsTheOperator(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	needs := briefLoop(t, db, true, "", store.ReviewLoopPR{Number: 12, Branch: "a", Base: "main"})
	empty := briefLoop(t, db, true, "", store.ReviewLoopPR{Number: 13, Branch: "b", Base: "main"})
	readyBrief(t, db, needs, "", briefItem("bi-1", "k1", "One"))
	readyBrief(t, db, empty, "") // newer, but needs nothing
	queue, err := svc.Queue(ctx)
	if err != nil || len(queue) != 2 {
		t.Fatalf("queue %+v, %v", queue, err)
	}
	if queue[0].LoopID != needs || queue[1].LoopID != empty {
		t.Fatalf("order %+v", queue)
	}
	if !queue[1].NothingNeeded || queue[1].BriefCount != 0 || queue[1].Summary != "PR #13: nothing needs you" {
		t.Fatalf("empty entry %+v", queue[1])
	}
}

// With reviews on, the ready tour opens on the brief: one entry, the
// tour's, naming the brief. Once every step is reviewed the tour leaves the
// queue and the brief gets its own entry.
func TestAReadyTourCarriesTheBriefInOneEntry(t *testing.T) {
	t.Parallel()
	f := newReviewFixture(t)
	ctx := context.Background()
	writeRepoFile(t, f.repo, "a.go", "package a\n")
	gitCommitAll(t, f.repo, "add a")
	if _, err := f.svc.CreateChapter(ctx, f.tourID, ChapterArgs{Title: "Package A", Includes: []ChapterInclude{{FilePath: "a.go", Hunk: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Ready(ctx, f.tourID, "ready"); err != nil {
		t.Fatal(err)
	}
	loopID := briefLoop(t, f.store, true, "")
	brief := readyBrief(t, f.store, loopID, "", briefItem("bi-1", "k1", "One"))
	queue, err := f.svc.Queue(ctx)
	if err != nil || len(queue) != 1 {
		t.Fatalf("queue %+v, %v", queue, err)
	}
	if queue[0].Kind != ReviewQueueTour || queue[0].TourID != f.tourID || queue[0].BriefID != brief.ID || queue[0].BriefCount != 1 {
		t.Fatalf("tour entry %+v", queue[0])
	}
	if count, _ := f.svc.QueueCount(ctx); count != 1 {
		t.Fatalf("count %d", count)
	}
	if link := BriefLink(ctx, f.store, brief); link != "/review/"+f.tourID+"#brief" {
		t.Fatalf("link %q", link)
	}
	if entry, err := f.svc.BriefEntry(ctx, loopID); err != nil || entry.TourID != f.tourID {
		t.Fatalf("entry %+v, %v", entry, err)
	}
	if err := f.svc.Complete(ctx, f.tourID); err != nil {
		t.Fatal(err)
	}
	queue, _ = f.svc.Queue(ctx)
	if len(queue) != 1 || queue[0].Kind != ReviewQueueBrief || queue[0].BriefID != brief.ID {
		t.Fatalf("after the tour is reviewed %+v", queue)
	}
}

// A later revision updates the same entry, even after the operator
// completed the one before.
func TestALaterBriefRevisionUpdatesTheSameEntry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, true, "")
	readyBrief(t, db, loopID, "", briefItem("bi-1", "k1", "One"))
	second := readyBrief(t, db, loopID, "", store.ReviewBriefItem{ID: "bi-2", Key: "k1", Kind: BriefKindDecision, Severity: "low", Title: "One", Change: BriefChangeUnchanged},
		store.ReviewBriefItem{ID: "bi-3", Key: "k2", Kind: BriefKindDecision, Severity: "low", Title: "Two", Change: BriefChangeNew})
	entries := briefEntries(mustQueue(t, svc))
	if len(entries) != 1 || entries[0].BriefID != second.ID || entries[0].Revision != 2 || entries[0].BriefCount != 2 {
		t.Fatalf("entries %+v", entries)
	}
	if err := svc.CompleteBrief(ctx, loopID, second.ID); err != nil {
		t.Fatal(err)
	}
	if entries := briefEntries(mustQueue(t, svc)); len(entries) != 0 {
		t.Fatalf("completed %+v", entries)
	}
	third := readyBrief(t, db, loopID, "", store.ReviewBriefItem{ID: "bi-4", Key: "k2", Kind: BriefKindDecision, Severity: "low", Title: "Two", Change: BriefChangeChanged},
		store.ReviewBriefItem{ID: "bi-5", Key: "k1", Kind: BriefKindDecision, Severity: "low", Title: "One", Change: BriefChangeResolved})
	entries = briefEntries(mustQueue(t, svc))
	if len(entries) != 1 || entries[0].BriefID != third.ID || entries[0].Revision != 3 || entries[0].BriefCount != 1 {
		t.Fatalf("the next revision %+v", entries)
	}
	entry, err := svc.BriefEntry(ctx, loopID)
	if err != nil || entry.Brief.ID != third.ID || entry.Brief.Items[0].Change != BriefChangeChanged || entry.Brief.Items[1].Change != BriefChangeResolved {
		t.Fatalf("entry %+v, %v", entry, err)
	}
}

func mustQueue(t *testing.T, svc *ReviewService) []ReviewQueueItem {
	t.Helper()
	queue, err := svc.Queue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return queue
}

// An ended loop's entry is removed like a tour's; the brief stays.
func TestAClosedLoopsBriefEntryCanBeRemoved(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, true, "")
	brief := readyBrief(t, db, loopID, "")
	if _, _, err := db.CloseReviewLoop(ctx, loopID, "merged", ""); err != nil {
		t.Fatal(err)
	}
	if entries := briefEntries(mustQueue(t, svc)); len(entries) != 1 || entries[0].LoopState != store.ReviewLoopClosedState {
		t.Fatalf("closed loop's entry %+v", entries)
	}
	if n, err := svc.RemoveBriefs(ctx, []string{loopID, "rl-none"}); err != nil || n != 1 {
		t.Fatalf("removed %d, %v", n, err)
	}
	if queue := mustQueue(t, svc); len(queue) != 0 {
		t.Fatalf("queue %+v", queue)
	}
	if count, _ := svc.QueueCount(ctx); count != 0 {
		t.Fatalf("count %d", count)
	}
	if got, err := db.GetReviewBrief(ctx, brief.ID); err != nil || got.QueueDoneAt == "" {
		t.Fatalf("brief %+v, %v", got, err)
	}
	if entry, err := svc.BriefEntry(ctx, loopID); err != nil || !entry.QueueDone {
		t.Fatalf("entry still opens: %+v, %v", entry, err)
	}
	if err := svc.CompleteBrief(ctx, "rl-none", ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("an unknown loop: %v", err)
	}
}

// Ask needs no tour: the question goes to the loop's author agent, tagged,
// with the command that answers it, and the answer shows beside the item,
// a later revision's item included.
func TestAskingAboutABriefItemNeedsNoTour(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	tmux := newMockTmux()
	svc := NewReviewService(db, tmux, nil)
	if err := tmux.Spawn("legato-task-1", t.TempDir(), 80, 24); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertAgentSession(ctx, store.AgentSession{TaskID: "task-1", TmuxSession: "legato-task-1", Command: "claude", Status: "running", StartedAt: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	loopID := briefLoop(t, db, true, "")
	brief := readyBrief(t, db, loopID, "", briefItem("bi-1", "k1", "Closed loops"))
	if _, err := svc.SetBriefItemOutcome(ctx, brief.ID, "bi-1", BriefAsked, ""); !errors.Is(err, ErrBriefOutcome) {
		t.Fatalf("a question with no text: %v", err)
	}
	view, err := svc.SetBriefItemOutcome(ctx, brief.ID, "bi-1", BriefAsked, "Why may a closed loop take one?")
	if err != nil || view.Items[0].Outcome != BriefAsked || view.Items[0].OutcomeNote != "" {
		t.Fatalf("ask: %+v, %v (the question is a message, not the outcome's note)", view, err)
	}
	lines := tmux.sentLinesFor("legato-task-1")
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "[legato review] Question on the review brief's item \"Closed loops\"") ||
		!strings.Contains(lines[0], "Why may a closed loop take one?") || !strings.Contains(lines[0], "legato review answer bi-1 --file -") {
		t.Fatalf("sent %q", lines)
	}
	if len(view.Messages) != 1 || view.Messages[0].BriefItemID != "bi-1" || view.Messages[0].Kind != "question" || view.Messages[0].DeliveredAt == nil {
		t.Fatalf("messages %+v", view.Messages)
	}
	if err := svc.AnswerBriefItem(ctx, "bi-1", "Closed loops keep their record."); err != nil {
		t.Fatal(err)
	}
	if err := svc.AnswerBriefItem(ctx, "bi-1", "Closed loops keep their whole record."); err != nil {
		t.Fatal(err)
	}
	// A later revision's item with the same key shows the question and its
	// answer.
	readyBrief(t, db, loopID, "", store.ReviewBriefItem{ID: "bi-9", Key: "k1", Kind: BriefKindDecision, Severity: "low", Title: "Closed loops", Change: BriefChangeUnchanged})
	entry, err := svc.BriefEntry(ctx, loopID)
	if err != nil {
		t.Fatal(err)
	}
	msgs := entry.Brief.Messages
	if len(msgs) != 2 || msgs[1].Kind != "answer" || msgs[1].Body != "Closed loops keep their whole record." || msgs[0].BriefItemID != "bi-9" || msgs[1].BriefItemID != "bi-9" {
		t.Fatalf("messages %+v", msgs)
	}
	if err := svc.AnswerBriefItem(ctx, "bi-nope", "x"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("an unknown item: %v", err)
	}
}

// A person author is asked on GitHub, not by Legato.
func TestAskingAPersonAuthorIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, false, "")
	brief := readyBrief(t, db, loopID, "", briefItem("bi-1", "k1", "One"))
	if _, err := svc.SetBriefItemOutcome(ctx, brief.ID, "bi-1", BriefAsked, "why?"); !errors.Is(err, ErrBriefOutcome) || !strings.Contains(err.Error(), "person") {
		t.Fatalf("ask a person: %v", err)
	}
}

// The entry's Remaining changes are the loop's pull request at the brief's
// head, against its merge-base with its base, read from the loop's clone.
func TestABriefsChangesComeFromTheLoopsCloneAtItsHead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	writeRepoFile(t, repo, "a.go", "package a\n")
	head := gitCommitAll(t, repo, "add a")
	writeRepoFile(t, repo, "later.go", "package later\n")
	gitCommitAll(t, repo, "after the brief")

	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, true, repo)
	readyBrief(t, db, loopID, `{"12":"`+head+`"}`)
	layers, err := svc.BriefDiff(ctx, loopID)
	if err != nil || len(layers) != 1 {
		t.Fatalf("diff %+v, %v", layers, err)
	}
	if layers[0].Error != "" || layers[0].Head != head || len(layers[0].Files) != 1 || layers[0].Files[0].NewPath != "a.go" {
		t.Fatalf("layer %+v", layers[0])
	}

	gone := briefLoop(t, db, true, t.TempDir()+"/gone", store.ReviewLoopPR{Number: 14, Branch: "x", Base: "main"})
	readyBrief(t, db, gone, `{"14":"`+head+`"}`)
	if _, err := svc.BriefDiff(ctx, gone); !errors.Is(err, ErrBriefDiffUnavailable) {
		t.Fatalf("a swept clone: %v", err)
	}
	// The repository cache stands in for a swept clone.
	svc.SetRepositoryCache(func(string) string { return repo })
	if layers, err := svc.BriefDiff(ctx, gone); err != nil || len(layers) != 1 || len(layers[0].Files) != 1 {
		t.Fatalf("from the cache %+v, %v", layers, err)
	}
}

// A brief records where each layer's changes start when it is written: once
// the pull request merges and its base branch moves past the approved head,
// Remaining changes still shows the change the brief is about.
func TestABriefsChangesSurviveTheMergeOfItsPullRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepo(t)
	writeRepoFile(t, repo, "a.go", "package a\n")
	head := gitCommitAll(t, repo, "add a")

	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, true, repo)
	layers, err := db.ListReviewLoopPRs(ctx, loopID)
	if err != nil {
		t.Fatal(err)
	}
	heads := map[string]string{"12": head}
	bases := briefLayerBases(ctx, repo, layers, heads)
	if bases["12"] == "" || bases["12"] == head {
		t.Fatalf("bases %v", bases)
	}
	basesJSON, _ := json.Marshal(bases)
	brief, err := db.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: loopID, RunID: "wr-1", AttemptID: "a-brief", HostTask: "host-12", TaskID: "task-1",
		State: store.ReviewBriefBriefing, Heads: `{"12":"` + head + `"}`, Bases: string(basesJSON)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceReviewBriefItems(ctx, brief.ID, nil, true, ""); err != nil {
		t.Fatal(err)
	}
	// The pull request merges: main moves to its head and past it.
	writeRepoFile(t, repo, "later.go", "package later\n")
	later := gitCommitAll(t, repo, "after the merge")
	gitRun(t, repo, "branch", "-f", "main", later)

	diff, err := svc.BriefDiff(ctx, loopID)
	if err != nil || len(diff) != 1 || diff[0].Error != "" || len(diff[0].Files) != 1 || diff[0].Files[0].NewPath != "a.go" || diff[0].Base != bases["12"] {
		t.Fatalf("diff after the merge %+v, %v", diff, err)
	}
}

// Completing a brief with items still open asks first: without the brief's
// ID as the operator's word that its open items are acknowledged, nothing
// changes (LEG-726).
func TestCompletingABriefWithOpenItemsChangesNothingUnconfirmed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, true, "")
	old := readyBrief(t, db, loopID, "", briefItem("bi-0", "k0", "Seen before"))
	brief := readyBrief(t, db, loopID, "", briefItem("bi-1", "k1", "One"), briefItem("bi-2", "k2", "Two"))
	for _, confirmed := range []string{"", old.ID} { // not asked, or asked of a brief since replaced
		var open *BriefItemsOpenError
		if err := svc.CompleteBrief(ctx, loopID, confirmed); !errors.As(err, &open) || open.Count != 2 || open.BriefID != brief.ID {
			t.Fatalf("complete confirmed %q = %v", confirmed, err)
		}
	}
	if entries := briefEntries(mustQueue(t, svc)); len(entries) != 1 || entries[0].BriefCount != 2 {
		t.Fatalf("entries %+v", entries)
	}
	items, _ := db.ListReviewBriefItems(ctx, brief.ID)
	for _, item := range items {
		if item.Outcome != "" {
			t.Fatalf("item %+v", item)
		}
	}
}

// Confirmed, every open item is acknowledged with the completion, a flag
// kept, and the run is told so its gate settles.
func TestCompletingABriefConfirmedAcknowledgesItsOpenItems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	bus := events.New()
	changed := bus.Subscribe(events.EventWorkflowChanged)
	svc := NewReviewService(db, newMockTmux(), bus)
	loopID := briefLoop(t, db, true, "")
	brief := readyBrief(t, db, loopID, "", briefItem("bi-1", "k1", "One"), briefItem("bi-2", "k2", "Asked"), briefItem("bi-3", "k3", "Flagged"))
	for id, outcome := range map[string]string{"bi-2": BriefAsked, "bi-3": BriefFlagged} {
		if err := db.SetReviewBriefItemOutcome(ctx, brief.ID, id, outcome, "my note", "operator", "2026-11-29T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.CompleteBrief(ctx, loopID, brief.ID); err != nil {
		t.Fatal(err)
	}
	items, _ := db.ListReviewBriefItems(ctx, brief.ID)
	got := map[string]string{}
	for _, item := range items {
		got[item.ID] = item.Outcome + "/" + item.OutcomeNote + "/" + item.OutcomeBy
	}
	if got["bi-1"] != "acknowledged//operator" || got["bi-2"] != "acknowledged/my note/operator" || got["bi-3"] != "flagged/my note/operator" {
		t.Fatalf("outcomes %v", got)
	}
	if entries := briefEntries(mustQueue(t, svc)); len(entries) != 0 {
		t.Fatalf("entries %+v", entries)
	}
	select {
	case event := <-changed:
		if payload, ok := event.Payload.(events.WorkflowChangedPayload); !ok || payload.RunID != brief.RunID {
			t.Fatalf("event %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("the run was not told, so its gate would wait for the next tick")
	}
}

// While a gate waits on a brief's open items, its entry stays in the queue
// and can be acted on: removing it does nothing, and one taken out before
// it was held back comes back (LEG-726).
func TestABriefThatHoldsItsGateStaysInTheQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newReviewTestStore(t)
	createTask(t, db, "task-1")
	svc := NewReviewService(db, newMockTmux(), nil)
	loopID := briefLoop(t, db, true, "")
	brief := readyBrief(t, db, loopID, "", briefItem("bi-1", "k1", "One"))
	if n, err := svc.RemoveBriefs(ctx, []string{loopID}); err != nil || n != 0 {
		t.Fatalf("removed %d, %v", n, err)
	}
	// As an older Legato's Complete left it.
	if err := db.CompleteReviewBrief(ctx, loopID, brief.ID, "2026-11-29T00:00:00Z", false); err != nil {
		t.Fatal(err)
	}
	if entries := briefEntries(mustQueue(t, svc)); len(entries) != 1 {
		t.Fatalf("entries %+v", entries)
	}
	if entry, err := svc.BriefEntry(ctx, loopID); err != nil || entry.QueueDone {
		t.Fatalf("entry %+v, %v", entry, err)
	}
	if _, err := svc.SetBriefItemOutcome(ctx, brief.ID, "bi-1", BriefAcknowledged, ""); err != nil {
		t.Fatal(err)
	}
	if entries := briefEntries(mustQueue(t, svc)); len(entries) != 0 {
		t.Fatalf("after the gate releases %+v", entries)
	}
}
