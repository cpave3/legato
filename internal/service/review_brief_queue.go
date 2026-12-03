package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	gitpkg "github.com/cpave3/legato/internal/engine/git"
	"github.com/cpave3/legato/internal/engine/store"
)

// A review loop's brief in the review queue (sn1xq0e4). With agents.reviews
// off no agent makes a tour ready, so the brief is the review: each loop's
// newest ready brief is a queue entry of its own, backed by the brief and
// its loop, until the operator completes or removes it. A later revision
// enters the queue again. When the task's ready tour carries the brief (the
// tour's Brief tab shows it), the tour's entry names it and the brief has
// no entry of its own.

// briefShownInTour is the ready tour that carries a brief in the queue: the
// brief is its task's newest, and the task has a ready tour with steps to
// review, which opens on the brief. False when no tour carries it.
func briefShownInTour(ctx context.Context, db *store.Store, brief *store.ReviewBrief) (string, bool) {
	if brief == nil || brief.TaskID == "" {
		return "", false
	}
	latest, err := db.LatestReviewBriefForTask(ctx, brief.TaskID)
	if err != nil || latest.ID != brief.ID {
		return "", false
	}
	tours, err := db.ListReviewToursByTask(ctx, brief.TaskID)
	if err != nil {
		return "", false
	}
	for _, tour := range tours {
		if tour.Status != "ready" {
			continue
		}
		if n, err := unreviewedTourCount(ctx, db, tour.ID); err == nil && n > 0 {
			return tour.ID, true
		}
	}
	return "", false
}

// briefQueue is the queue's brief entries: each loop's newest ready brief
// not completed or removed, unless a listed tour carries it, which then
// names the brief.
func (r *ReviewService) briefQueue(ctx context.Context, tours []ReviewQueueItem) ([]ReviewQueueItem, error) {
	briefs, err := r.store.ListQueuedReviewBriefs(ctx)
	if err != nil {
		return nil, err
	}
	var out []ReviewQueueItem
	for i := range briefs {
		brief := &briefs[i]
		read, err := r.readQueuedBrief(ctx, brief)
		if err != nil {
			return nil, err
		}
		if tourID, shown := briefShownInTour(ctx, r.store, brief); shown {
			for j := range tours {
				if tours[j].TourID == tourID {
					read.name(&tours[j])
				}
			}
			continue
		}
		out = append(out, r.briefEntry(ctx, read))
	}
	return out, nil
}

// queuedBrief is what the queue reads of one brief: its items, its loop's
// pull requests, questions and record (nil when the loop is gone).
type queuedBrief struct {
	brief   *store.ReviewBrief
	items   []store.ReviewBriefItem
	layers  []store.ReviewLoopPR
	msgs    []store.ReviewBriefMessage
	rec     *store.ReviewLoop
	pending int
}

func (r *ReviewService) readQueuedBrief(ctx context.Context, brief *store.ReviewBrief) (*queuedBrief, error) {
	read := &queuedBrief{brief: brief}
	var err error
	if read.items, err = r.store.ListReviewBriefItems(ctx, brief.ID); err != nil {
		return nil, err
	}
	if read.layers, err = r.store.ListReviewLoopPRs(ctx, brief.LoopID); err != nil {
		return nil, err
	}
	// A tour's older questions come first: briefs kept their own after.
	if read.msgs, err = r.store.ListReviewTranscriptBriefMessages(ctx, brief.LoopID); err != nil {
		return nil, err
	}
	own, err := r.store.ListReviewBriefMessages(ctx, brief.LoopID)
	if err != nil {
		return nil, err
	}
	read.msgs = append(read.msgs, own...)
	if read.rec, err = r.store.GetReviewLoop(ctx, brief.LoopID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	read.pending = briefPending(read.items)
	return read, nil
}

// name gives a queue entry the brief: a tour that carries it, or the
// brief's own entry.
func (q *queuedBrief) name(item *ReviewQueueItem) {
	item.BriefID, item.LoopID, item.Revision = q.brief.ID, q.brief.LoopID, q.brief.Revision
	item.BriefCount, item.NothingNeeded, item.PRs = q.pending, q.brief.NothingNeeded, layerNumbers(q.layers)
	briefQueueState(q.items, q.msgs).apply(item)
	item.Held = q.rec != nil && briefHoldsGate(q.rec, q.pending)
}

// briefEntry is a brief's own queue entry.
func (r *ReviewService) briefEntry(ctx context.Context, q *queuedBrief) ReviewQueueItem {
	brief := q.brief
	entry := ReviewQueueItem{Kind: ReviewQueueBrief, TaskID: brief.TaskID, Status: ReviewQueueBrief,
		UpdatedAt: queueTime(brief.UpdatedAt), ReadyAt: queueTime(brief.EndedAt)}
	q.name(&entry)
	entry.Summary = briefNeedTitle(entry.PRs, q.pending)
	entry.ActivityAt = entry.ReadyAt
	if entry.ActivityAt == "" {
		entry.ActivityAt = entry.UpdatedAt
	}
	if q.rec != nil {
		entry.LoopState = q.rec.State
		if entry.TaskID == "" {
			entry.TaskID = q.rec.HostTask
		}
		entry.Title = briefEntryTitle(q.rec.Repo, q.layers)
		if agent := r.briefAgent(ctx, q.rec, brief); agent != nil {
			entry.AgentState = agent.State
		}
	}
	if task, err := r.store.GetTask(ctx, entry.TaskID); err == nil && task.Title != "" {
		entry.Title = task.Title
	}
	return entry
}

// briefEntryTitle names a brief with no task: its pull requests.
func briefEntryTitle(repo string, layers []store.ReviewLoopPR) string {
	if len(layers) == 1 && layers[0].Title != "" {
		return layers[0].Title
	}
	title := strings.TrimSuffix(briefNeedTitle(layerNumbers(layers), 0), ": nothing needs you")
	if repo != "" {
		title = repo + " " + title
	}
	return title
}

// queueTime is a brief's RFC 3339 time in the tours' form (UTC
// "2006-01-02 15:04:05"), so the queue sorts them together.
func queueTime(at string) string {
	if at == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, at); err == nil {
			return t.UTC().Format("2006-01-02 15:04:05")
		}
	}
	return at
}

// briefStanding is how a brief's items stand, for its queue entry.
type briefStanding struct {
	need, answered, waiting, settled int
	top                              *ReviewQueueTop
	askedAt                          string
}

func (s briefStanding) apply(item *ReviewQueueItem) {
	item.BriefNeed, item.BriefAnswered, item.BriefWaiting, item.BriefSettled = s.need, s.answered, s.waiting, s.settled
	item.BriefTop, item.BriefAskedAt = s.top, s.askedAt
}

// briefQueueState reads a brief's items with its loop's questions and
// answers, matched to the items by key across revisions (briefMessages):
// an asked item is answered when the newest message about it is the
// agent's answer, which is written after the question it answers, and
// waits on the agent otherwise. Resolved items count in nothing.
func briefQueueState(items []store.ReviewBriefItem, msgs []store.ReviewBriefMessage) briefStanding {
	newest, question := map[string]store.ReviewBriefMessage{}, map[string]store.ReviewBriefMessage{}
	for _, m := range msgs { // in the order they were written
		newest[m.ItemKey] = m
		if m.Kind == "question" {
			question[m.ItemKey] = m
		}
	}
	var s briefStanding
	consider := func(item store.ReviewBriefItem) {
		if s.top == nil || briefSeverityRank[item.Severity] > briefSeverityRank[s.top.Severity] {
			s.top = &ReviewQueueTop{Severity: item.Severity, Title: item.Title}
		}
	}
	for _, item := range items {
		if item.Change == BriefChangeResolved {
			continue
		}
		switch item.Outcome {
		case "":
			s.need++
			consider(item)
		case BriefAcknowledged, BriefFlagged:
			s.settled++
		case BriefAsked:
			if m, ok := newest[item.Key]; ok && m.Kind == "answer" && m.Author == "agent" {
				s.answered++
				consider(item)
				continue
			}
			s.waiting++
			if q, ok := question[item.Key]; ok && q.CreatedAt > s.askedAt {
				s.askedAt = q.CreatedAt
			}
		}
	}
	return s
}

// The groups of the review queue, in order (LEG-778).
const (
	// ReviewQueueNeeds: brief items with no outcome or answered by the
	// agent, or a tour with steps to review.
	ReviewQueueNeeds = "needs"
	// ReviewQueueWaiting: questions the agent has not answered, and
	// nothing else that needs the operator.
	ReviewQueueWaiting = "waiting"
	// ReviewQueueNothing: everything else.
	ReviewQueueNothing = "nothing"
)

// ReviewQueueGroup is the group a queue entry is in.
func ReviewQueueGroup(item ReviewQueueItem) string {
	switch {
	case item.BriefNeed+item.BriefAnswered > 0, item.Kind == ReviewQueueTour && item.Unreviewed > 0:
		return ReviewQueueNeeds
	case item.BriefWaiting > 0:
		return ReviewQueueWaiting
	}
	return ReviewQueueNothing
}

var reviewQueueGroupRank = map[string]int{ReviewQueueNeeds: 0, ReviewQueueWaiting: 1, ReviewQueueNothing: 2}

// SortReviewQueue orders queue entries in their groups: what needs the
// operator first, its most severe item first (an entry with none last),
// then the oldest first, so nothing waits for ever under newer work; then
// what waits on the agent, then what needs nothing, each newest first.
func SortReviewQueue(items []ReviewQueueItem) {
	severity := func(item ReviewQueueItem) int {
		if item.BriefTop == nil {
			return 0
		}
		return briefSeverityRank[item.BriefTop.Severity]
	}
	sort.SliceStable(items, func(i, j int) bool {
		gi, gj := ReviewQueueGroup(items[i]), ReviewQueueGroup(items[j])
		if gi != gj {
			return reviewQueueGroupRank[gi] < reviewQueueGroupRank[gj]
		}
		if gi == ReviewQueueNeeds {
			if si, sj := severity(items[i]), severity(items[j]); si != sj {
				return si > sj
			}
			return items[i].ActivityAt < items[j].ActivityAt
		}
		return items[i].ActivityAt > items[j].ActivityAt
	})
}

// ReviewBriefEntryPR is one pull request of a brief's loop, at the head
// the brief was written for.
type ReviewBriefEntryPR struct {
	Number int    `json:"number"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
	Branch string `json:"branch,omitempty"`
	Base   string `json:"base,omitempty"`
	Head   string `json:"head,omitempty"`
	State  string `json:"state,omitempty"`
}

// ReviewBriefEntryView is a review loop's brief as its queue entry opens
// it: the newest ready brief (else the newest), its loop and pull
// requests. TourID names the ready tour that carries the brief, when one
// does; QueueDone says the operator completed or removed the entry.
type ReviewBriefEntryView struct {
	LoopID      string               `json:"loop_id"`
	LoopState   string               `json:"loop_state"`
	Repo        string               `json:"repo"`
	TaskID      string               `json:"task_id,omitempty"`
	Title       string               `json:"title"`
	Summary     string               `json:"summary"`
	AgentAuthor bool                 `json:"agent_author"`
	PRs         []ReviewBriefEntryPR `json:"prs"`
	Brief       *ReviewBriefView     `json:"brief"`
	QueueDone   bool                 `json:"queue_done"`
	TourID      string               `json:"tour_id,omitempty"`
	// Agent is the loop's author agent, when an agent wrote it (LEG-778).
	Agent *ReviewBriefAgent `json:"agent,omitempty"`
}

// ReviewBriefAgent is the agent a brief's questions go to (briefAskTarget)
// and what it is doing: its running session's activity (working, waiting,
// idle, ...), "" when none runs.
type ReviewBriefAgent struct {
	TaskID string `json:"task_id"`
	State  string `json:"state"`
}

// briefAgent is a loop's author agent and what it is doing; nil for a
// person author, or a loop that names no agent.
func (r *ReviewService) briefAgent(ctx context.Context, rec *store.ReviewLoop, brief *store.ReviewBrief) *ReviewBriefAgent {
	if !rec.AgentAuthor {
		return nil
	}
	target, err := r.briefAskTarget(ctx, rec, brief)
	if err != nil {
		return nil
	}
	agent := &ReviewBriefAgent{TaskID: target}
	if session, err := r.store.GetAgentSessionByTaskID(ctx, target); err == nil {
		agent.State = session.Activity
		if agent.State == "" {
			agent.State = "idle"
		}
	}
	return agent
}

// entryBrief is the brief a loop's entry shows: its newest written one
// (ready or stale), else its newest.
func (r *ReviewService) entryBrief(ctx context.Context, loopID string) (*store.ReviewBrief, error) {
	brief, err := r.store.LatestWrittenReviewBrief(ctx, loopID)
	if errors.Is(err, store.ErrNotFound) {
		return r.store.LatestReviewBrief(ctx, loopID)
	}
	return brief, err
}

// BriefEntry is a review loop's brief entry (GET /api/review/briefs/{loop}).
// Keyed by the loop, so a later revision opens at the same address.
func (r *ReviewService) BriefEntry(ctx context.Context, loopID string) (*ReviewBriefEntryView, error) {
	rec, err := r.store.GetReviewLoop(ctx, loopID)
	if err != nil {
		return nil, err
	}
	brief, err := r.entryBrief(ctx, loopID)
	if err != nil {
		return nil, err
	}
	view, err := reviewBriefView(ctx, r.store, brief)
	if err != nil {
		return nil, err
	}
	// The entry has no tour to show a tour's older questions, so it
	// carries them first; the tour view shows its own transcript.
	legacy, err := r.store.ListReviewTranscriptBriefMessages(ctx, loopID)
	if err != nil {
		return nil, err
	}
	view.Messages = append(briefMessageViews(view, legacy), view.Messages...)
	layers, err := r.store.ListReviewLoopPRs(ctx, loopID)
	if err != nil {
		return nil, err
	}
	pending := 0
	if items, err := r.store.ListReviewBriefItems(ctx, brief.ID); err == nil {
		pending = briefPending(items)
	}
	entry := &ReviewBriefEntryView{LoopID: rec.ID, LoopState: rec.State, Repo: rec.Repo, TaskID: brief.TaskID, AgentAuthor: rec.AgentAuthor,
		Summary: briefNeedTitle(layerNumbers(layers), pending), Brief: view, QueueDone: brief.QueueDoneAt != "" && !briefHoldsGate(rec, pending), PRs: []ReviewBriefEntryPR{},
		Title: briefEntryTitle(rec.Repo, layers)}
	if entry.TaskID == "" {
		entry.TaskID = rec.HostTask
	}
	if task, err := r.store.GetTask(ctx, entry.TaskID); err == nil && task.Title != "" {
		entry.Title = task.Title
	}
	if brief.State == BriefStale {
		// Out of the queue until the brief of the new heads enters it.
		entry.QueueDone = true
		entry.Summary = briefStaleTitle(layerNumbers(layers))
	}
	for _, l := range layers {
		entry.PRs = append(entry.PRs, ReviewBriefEntryPR{Number: l.Number, Title: l.Title, URL: l.URL, Branch: l.Branch, Base: l.Base,
			Head: layerHead(view.Heads, l), State: l.State})
	}
	if tourID, shown := briefShownInTour(ctx, r.store, brief); shown {
		entry.TourID = tourID
	}
	entry.Agent = r.briefAgent(ctx, rec, brief)
	return entry, nil
}

// layerHead is the head a brief was written for on a layer: the brief's
// own, else the layer's clean head, else its pinned head.
func layerHead(heads map[string]string, l store.ReviewLoopPR) string {
	if head := heads[strconv.Itoa(l.Number)]; head != "" {
		return head
	}
	if l.CleanHead != "" {
		return l.CleanHead
	}
	return l.PinnedHead
}

// BriefItemsOpenError refuses to complete a brief with items the operator
// has neither acknowledged nor flagged: they confirm first, naming the
// brief (CompleteBrief).
type BriefItemsOpenError struct {
	BriefID string
	Count   int
}

func (e *BriefItemsOpenError) Error() string {
	return fmt.Sprintf("%d open %s: acknowledge and complete, or work through them first", e.Count, plural(e.Count, "item", "items"))
}

// CompleteBrief takes a loop's brief entry out of the review queue
// (POST /api/review/briefs/{loop}/complete). A brief with open items is
// completed only when confirmed names it (the brief whose items the
// operator saw): each open item is acknowledged with the completion, so no
// gate waits on a completed brief. Unconfirmed, or confirmed for a brief a
// newer one replaced, it is refused with BriefItemsOpenError and nothing
// changes. A stale brief is refused with ErrBriefStale.
func (r *ReviewService) CompleteBrief(ctx context.Context, loopID, confirmed string) error {
	if _, err := r.store.GetReviewLoop(ctx, loopID); err != nil {
		return err
	}
	brief, err := r.store.LatestWrittenReviewBrief(ctx, loopID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // no ready brief, so no entry
	}
	if err != nil {
		return err
	}
	if brief.State == BriefStale {
		return ErrBriefStale
	}
	items, err := r.store.ListReviewBriefItems(ctx, brief.ID)
	if err != nil {
		return err
	}
	open := briefPending(items)
	if open > 0 && confirmed != brief.ID {
		return &BriefItemsOpenError{BriefID: brief.ID, Count: open}
	}
	if err := r.store.CompleteReviewBrief(ctx, loopID, brief.ID, time.Now().UTC().Format(time.RFC3339), confirmed == brief.ID); err != nil {
		return err
	}
	if open > 0 {
		r.briefChanged(brief)
	}
	r.publishEvent("", brief.TaskID, "", "brief_done")
	return nil
}

// briefHoldsGate says whether a loop's human gate waits on a brief with
// this many open items.
func briefHoldsGate(rec *store.ReviewLoop, pending int) bool {
	return pending > 0 && rec.State == store.ReviewLoopOpenState && rec.Brief && humanGate(rec) == HumanGateReady
}

// RemoveBriefs takes loops' brief entries out of the review queue (POST
// /api/review/briefs/bulk-remove). The briefs and their loops stay, so the
// gate, the Reports page and a post to the pull request still read them;
// a later revision enters the queue again. A brief its loop's human gate
// waits on stays, so its items can be acted on. It returns how many it took out.
func (r *ReviewService) RemoveBriefs(ctx context.Context, loopIDs []string) (int, error) {
	done, err := r.store.MarkReviewBriefsQueueDone(ctx, loopIDs, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	for _, loopID := range done {
		taskID := ""
		if brief, err := r.store.LatestReviewBrief(ctx, loopID); err == nil {
			taskID = brief.TaskID
		}
		r.publishEvent("", taskID, "", "brief_done")
	}
	return len(done), nil
}

// RestoreBriefs puts loops' brief entries back in the review queue (POST
// /api/review/briefs/bulk-restore), the undo of CompleteBrief and
// RemoveBriefs: the queue-done mark of each loop's newest written brief is
// cleared. It does not open again the items CompleteBrief acknowledged with
// acknowledge_open: those acknowledgements stand, and the gate they
// released stays released. It returns how many it put back.
func (r *ReviewService) RestoreBriefs(ctx context.Context, loopIDs []string) (int, error) {
	restored, err := r.store.RestoreReviewBriefsQueue(ctx, loopIDs)
	if err != nil {
		return 0, err
	}
	for _, loopID := range restored {
		taskID := ""
		if brief, err := r.store.LatestReviewBrief(ctx, loopID); err == nil {
			taskID = brief.TaskID
		}
		r.publishEvent("", taskID, "", "brief_restored")
	}
	return len(restored), nil
}

// ErrBriefDiffUnavailable: neither the loop's clone nor the repository
// cache has its changes on this machine.
var ErrBriefDiffUnavailable = errors.New("the review loop's changes are not on this machine: its clone is gone and the repository is not cached")

// ReviewBriefLayerDiff is what one pull request of a brief's loop changes
// at the head the brief was written for. Error says why a layer has no
// diff.
type ReviewBriefLayerDiff struct {
	PR    int               `json:"pr"`
	Title string            `json:"title,omitempty"`
	Base  string            `json:"base,omitempty"`
	Head  string            `json:"head,omitempty"`
	Files []gitpkg.FileDiff `json:"files"`
	Error string            `json:"error,omitempty"`
}

// SetRepositoryCache names where the repository cache keeps a repository,
// so a brief's changes still show once its loop's clone is gone.
func (r *ReviewService) SetRepositoryCache(path func(repo string) string) { r.repoCache = path }

// BriefDiff is what a loop's pull requests change at the heads of the brief
// its entry shows, in stack order (GET /api/review/briefs/{loop}/diff): a
// layer on the one below against that layer's head, any other against its
// merge-base with its base branch, as recorded when the brief was written
// (review_briefs.bases), so a merge since changes nothing. Read from the
// loop's clone, else the repository cache.
func (r *ReviewService) BriefDiff(ctx context.Context, loopID string) ([]ReviewBriefLayerDiff, error) {
	rec, err := r.store.GetReviewLoop(ctx, loopID)
	if err != nil {
		return nil, err
	}
	brief, err := r.entryBrief(ctx, loopID)
	if err != nil {
		return nil, err
	}
	view, err := reviewBriefView(ctx, r.store, brief)
	if err != nil {
		return nil, err
	}
	var dirs []string
	if rec.CloneDir != "" {
		dirs = append(dirs, rec.CloneDir)
	}
	if r.repoCache != nil && rec.Repo != "" {
		dirs = append(dirs, r.repoCache(rec.Repo))
	}
	var present []string
	for _, dir := range dirs {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			present = append(present, dir)
		}
	}
	if len(present) == 0 {
		return nil, ErrBriefDiffUnavailable
	}
	layers, err := r.store.ListReviewLoopPRs(ctx, loopID)
	if err != nil {
		return nil, err
	}
	var bases map[string]string
	_ = json.Unmarshal([]byte(brief.Bases), &bases)
	out := make([]ReviewBriefLayerDiff, 0, len(layers))
	for i, l := range layers {
		layer := ReviewBriefLayerDiff{PR: l.Number, Title: l.Title, Head: layerHead(view.Heads, l), Files: []gitpkg.FileDiff{}}
		base := bases[strconv.Itoa(l.Number)]
		layer.Files, layer.Base, layer.Error = briefLayerDiff(ctx, present, base, func(dir string) (string, error) {
			return briefLayerBase(ctx, dir, layers, i, view.Heads)
		}, layer.Head)
		out = append(out, layer)
	}
	return out, nil
}

// briefLayerBases are the commits each layer's changes are read from, fixed
// when a brief is written (review_briefs.bases): a merge of the pull
// request later moves its base branch past its head, and a base resolved
// then would leave nothing to show. A layer whose base cannot be read is
// left out, and is resolved when the diff is read.
func briefLayerBases(ctx context.Context, dir string, layers []store.ReviewLoopPR, heads map[string]string) map[string]string {
	bases := map[string]string{}
	if dir == "" {
		return bases
	}
	for i, l := range layers {
		if base, err := briefLayerBase(ctx, dir, layers, i, heads); err == nil && base != "" {
			bases[strconv.Itoa(l.Number)] = base
		}
	}
	return bases
}

// briefLayerBase is the commit a layer's changes are read from in dir: the
// head of the layer below when stacked on it, else the merge-base of its
// head with its base branch (origin's, else the local branch).
func briefLayerBase(ctx context.Context, dir string, layers []store.ReviewLoopPR, i int, heads map[string]string) (string, error) {
	l := layers[i]
	head := layerHead(heads, l)
	if head == "" {
		return "", errors.New("the brief names no head for this pull request")
	}
	if !gitpkg.CommitExists(ctx, dir, head) {
		return "", fmt.Errorf("the head %s is not in the loop's clone or the repository cache", shortSHA(head))
	}
	if i > 0 && layers[i-1].Branch == l.Base {
		if lower := layerHead(heads, layers[i-1]); lower != "" && gitpkg.CommitExists(ctx, dir, lower) {
			return lower, nil
		}
	}
	for _, ref := range []string{"refs/remotes/origin/" + l.Base, "refs/heads/" + l.Base} {
		tip, err := gitpkg.ResolveCommit(ctx, dir, ref)
		if err != nil || tip == "" {
			continue
		}
		return gitpkg.MergeBaseOf(ctx, dir, tip, head)
	}
	return "", fmt.Errorf("the base branch %q is not in the loop's clone", l.Base)
}

// briefLayerDiff diffs a layer from base to head in the first folder that
// has both; with no base recorded (a brief written before bases were), or
// none of the folders holding it, the base is resolved there now.
func briefLayerDiff(ctx context.Context, dirs []string, base string, resolve func(dir string) (string, error), head string) ([]gitpkg.FileDiff, string, string) {
	if head == "" {
		return []gitpkg.FileDiff{}, "", "the brief names no head for this pull request"
	}
	if base != "" {
		for _, dir := range dirs {
			if gitpkg.CommitExists(ctx, dir, head) && gitpkg.CommitExists(ctx, dir, base) {
				return diffBetween(ctx, dir, base, head)
			}
		}
	}
	failure := ""
	for _, dir := range dirs {
		resolved, err := resolve(dir)
		if err != nil {
			if failure == "" {
				failure = err.Error()
			}
			continue
		}
		return diffBetween(ctx, dir, resolved, head)
	}
	return []gitpkg.FileDiff{}, base, failure
}

func diffBetween(ctx context.Context, dir, base, head string) ([]gitpkg.FileDiff, string, string) {
	text, err := gitpkg.DiffRange(ctx, dir, base, head)
	if err != nil {
		return []gitpkg.FileDiff{}, base, err.Error()
	}
	return nonNilFiles(gitpkg.ParseUnifiedDiff(text)), base, ""
}

func nonNilFiles(files []gitpkg.FileDiff) []gitpkg.FileDiff {
	if files == nil {
		return []gitpkg.FileDiff{}
	}
	return files
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// ReviewBriefMessageView is a question about a brief item or its answer,
// as the Brief view shows it beside the item. BriefItemID is the item of
// the brief shown with the same key, so a question asked on an earlier
// revision stays with its item.
type ReviewBriefMessageView struct {
	ID          int     `json:"id"`
	Kind        string  `json:"kind"`
	Author      string  `json:"author"`
	Body        string  `json:"body"`
	DeliveredAt *string `json:"delivered_at,omitempty"`
	CreatedAt   string  `json:"created_at"`
	BriefItemID string  `json:"brief_item_id"`
	ItemKey     string  `json:"item_key"`
}

// briefMessages are a loop's brief questions and answers, each given the
// item of view with its key.
func briefMessages(ctx context.Context, db *store.Store, view *ReviewBriefView) ([]ReviewBriefMessageView, error) {
	msgs, err := db.ListReviewBriefMessages(ctx, view.LoopID)
	if err != nil {
		return nil, err
	}
	return briefMessageViews(view, msgs), nil
}

// briefMessageViews gives each message the item of view with its key, so
// a question asked on an earlier revision stays with its item.
func briefMessageViews(view *ReviewBriefView, msgs []store.ReviewBriefMessage) []ReviewBriefMessageView {
	byKey := map[string]string{}
	for _, item := range view.Items {
		byKey[item.Key] = item.ID
	}
	out := make([]ReviewBriefMessageView, 0, len(msgs))
	for _, m := range msgs {
		itemID := m.ItemID
		if current, ok := byKey[m.ItemKey]; ok {
			itemID = current
		}
		out = append(out, ReviewBriefMessageView{ID: m.ID, Kind: m.Kind, Author: m.Author, Body: m.Body, DeliveredAt: m.DeliveredAt,
			CreatedAt: m.CreatedAt, BriefItemID: itemID, ItemKey: m.ItemKey})
	}
	return out
}

// briefAskTarget is the agent a question about a loop's brief goes to: the
// author's. A person author is asked on GitHub, not by Legato.
func (r *ReviewService) briefAskTarget(ctx context.Context, rec *store.ReviewLoop, brief *store.ReviewBrief) (string, error) {
	if !rec.AgentAuthor {
		return "", fmt.Errorf("%w: the loop's author is a person, whom Legato does not send questions; ask on the pull request instead", ErrBriefOutcome)
	}
	if rec.AuthorTask != "" {
		return rec.AuthorTask, nil
	}
	if layers, err := r.store.ListReviewLoopPRs(ctx, rec.ID); err == nil {
		for i := len(layers) - 1; i >= 0; i-- {
			if layers[i].AuthorTask != "" {
				return layers[i].AuthorTask, nil
			}
		}
	}
	for _, task := range []string{brief.TaskID, rec.LinkedTask} {
		if task != "" {
			return task, nil
		}
	}
	return "", fmt.Errorf("%w: the loop names no agent that wrote its pull requests", ErrBriefOutcome)
}

// briefArtifactID is the artifact a loop's brief questions are delivered
// as: one per loop, so the claim is its author's.
func briefArtifactID(loopID string) string { return "brief:" + loopID }

// askAboutBriefItem asks the loop's author agent about a brief item. The
// question is kept with the loop and the item's key, needing no review
// tour, and goes to the agent with the command that answers it. An agent
// that is not running gets it when it starts.
func (r *ReviewService) askAboutBriefItem(ctx context.Context, brief *store.ReviewBrief, item store.ReviewBriefItem, question string) error {
	rec, err := r.store.GetReviewLoop(ctx, brief.LoopID)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("%w: the brief's review loop is gone", ErrBriefOutcome)
	}
	if err != nil {
		return err
	}
	target, err := r.briefAskTarget(ctx, rec, brief)
	if err != nil {
		return err
	}
	message, err := r.store.InsertReviewBriefMessage(ctx, store.ReviewBriefMessage{LoopID: rec.ID, BriefID: brief.ID, ItemID: item.ID,
		ItemKey: item.Key, TaskID: target, Kind: "question", Author: "user", Body: question})
	if err != nil {
		return err
	}
	line := fmt.Sprintf(
		"[legato review] Question on the review brief's item %q (%s): %s — Reply in Markdown through this safe stdin command:\n\nlegato review answer %s --file - <<'LEGATO_ANSWER'\n<your Markdown answer>\nLEGATO_ANSWER\n\nThe quoted heredoc delimiter prevents shell interpretation. Use fenced code blocks where useful.",
		item.Title, BriefKindLabel(item.Kind), question, item.ID)
	_, delivered, err := r.interactions.Enqueue(ctx, "review", briefArtifactID(rec.ID), "", item.ID, "question", line, target)
	if err != nil {
		return err
	}
	if delivered {
		if err := r.store.MarkReviewBriefMessageDelivered(ctx, message.ID); err != nil {
			return err
		}
	}
	r.publishEvent("", brief.TaskID, "", "brief_question")
	return nil
}

// IsBriefItemID says whether an ID names a review brief item (bi-…), which
// `legato review answer` answers in place of a tour's step.
func IsBriefItemID(id string) bool { return strings.HasPrefix(id, "bi-") }

// AnswerBriefItem records the author's answer to the newest question about
// a brief item (legato review answer bi-…), in place of an answer it
// already had. An item of any revision of the loop answers it.
func (r *ReviewService) AnswerBriefItem(ctx context.Context, itemID, text string) error {
	if !utf8.ValidString(text) {
		return fmt.Errorf("review answer must be valid UTF-8 text")
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("review answer must not be blank")
	}
	item, err := r.store.ReviewBriefItemByID(ctx, itemID)
	if err != nil {
		return fmt.Errorf("review brief item %s: %w", itemID, err)
	}
	brief, err := r.store.GetReviewBrief(ctx, item.BriefID)
	if err != nil {
		return err
	}
	if _, err := r.store.ReplaceLatestReviewBriefAnswer(ctx, store.ReviewBriefMessage{LoopID: brief.LoopID, ItemKey: item.Key, Author: "agent", Body: text}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("review brief item has no question to answer: %w", err)
		}
		return err
	}
	r.publishEvent("", brief.TaskID, "", "brief_answer")
	return nil
}
