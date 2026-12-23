package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// The review brief (github.pr.review.brief): after a review loop approves,
// a fresh read-only briefer lists only what needs the operator, from the
// signals Legato collects without a model (review_brief_collect.go). Each
// brief is stored against its loop and the board task it is about, and
// revisioned, so a later brief says what changed since the one before.

// SlotBriefer is the named slot a review brief's briefer runs in, on the
// loop's host task beside the reviewer.
const SlotBriefer = "briefer"

// MaxBriefItems is the most items a brief may hold: more is a summary, not
// a list of what needs a person.
const MaxBriefItems = 7

// The states of a brief, as the TUI and the web UI read them.
const (
	BriefCollecting = store.ReviewBriefCollecting
	BriefBriefing   = store.ReviewBriefBriefing
	BriefReady      = store.ReviewBriefReady
	BriefFailed     = store.ReviewBriefFailed
	// BriefStale: a push moved the pull requests on before the operator
	// worked through it; a brief of the new heads follows the review.
	BriefStale = store.ReviewBriefStale
)

// The kinds of brief item.
const (
	BriefKindDecision     = "decision"
	BriefKindIrreversible = "irreversible"
	BriefKindUnverified   = "unverified"
	BriefKindDeviation    = "deviation"
	BriefKindDisputed     = "disputed"
	BriefKindFollowUp     = "follow_up"
)

// BriefKinds are the kinds of brief item, in the order the operator reads
// them, with their labels.
var BriefKinds = []struct{ Kind, Label string }{
	{BriefKindDecision, "Decision made for you"},
	{BriefKindIrreversible, "Irreversible or wide"},
	{BriefKindUnverified, "Unverified"},
	{BriefKindDeviation, "Deviation"},
	{BriefKindDisputed, "Disputed or waived finding"},
	{BriefKindFollowUp, "Follow-up"},
}

// BriefKindLabel is a kind's label, the kind itself when it has none.
func BriefKindLabel(kind string) string {
	for _, k := range BriefKinds {
		if k.Kind == kind {
			return k.Label
		}
	}
	return kind
}

func knownBriefKind(kind string) bool {
	for _, k := range BriefKinds {
		if k.Kind == kind {
			return true
		}
	}
	return false
}

// The severities of a brief item, the review tour's risk words.
const (
	BriefSeverityHigh   = "high"
	BriefSeverityMedium = "medium"
	BriefSeverityLow    = "low"
)

// What the operator did with a brief item.
const (
	BriefAcknowledged = "acknowledged"
	BriefAsked        = "asked"
	BriefFlagged      = "flagged"
)

// How a brief item stands against the previous brief.
const (
	BriefChangeNew       = "new"
	BriefChangeChanged   = "changed"
	BriefChangeUnchanged = "unchanged"
	BriefChangeResolved  = "resolved"
)

// The brief step's refusal codes.
const (
	// ReviewRefusalNotApproved: a brief before the loop is approved.
	ReviewRefusalNotApproved = "loop_not_approved"
	// ReviewRefusalBriefFailed: the briefer could not write the brief.
	ReviewRefusalBriefFailed = "brief_failed"
)

// The source types a brief item names. diff is what the briefer found in
// the change itself. A check was one before LEG-726; old items may have it.
const (
	BriefSourceFinding  = "finding"
	BriefSourceTriage   = "triage"
	BriefSourcePlan     = "plan"
	BriefSourcePathRule = "path_rule"
	BriefSourceTest     = "test"
	BriefSourceDiff     = "diff"
	// BriefSourceRequirements is a pass's word that the task's
	// requirements changed, or could not be read (LEG-1119).
	BriefSourceRequirements = "requirements"
)

var briefSourceTypes = []string{BriefSourceFinding, BriefSourceTriage, BriefSourcePlan, BriefSourcePathRule, BriefSourceTest, BriefSourceDiff, BriefSourceRequirements}

// BriefSource is what a brief item came from: a finding's ID, a triage open
// question, a plan line, a path rule, a test file, or the changed file.
type BriefSource struct {
	Type string `json:"type"`
	Ref  string `json:"ref,omitempty"`
	Text string `json:"text,omitempty"`
}

// BriefAnchor is a range of lines a brief item points at, at the loop's
// approved head of its pull request. Excerpt is those lines (at most
// briefExcerptLines), read when the brief was stored.
type BriefAnchor struct {
	PR        int    `json:"pr"`
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Side      string `json:"side,omitempty"`
	HeadSHA   string `json:"head_sha,omitempty"`
	Excerpt   string `json:"excerpt,omitempty"`
}

// briefExcerptLines is the most lines of an anchor kept as its excerpt.
const briefExcerptLines = 40

// ReviewBriefItemView is one item of a brief as the operator reads it.
type ReviewBriefItemView struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	Kind      string `json:"kind"`
	KindLabel string `json:"kind_label"`
	Severity  string `json:"severity"`
	// Risk is the severity in the review tour's words.
	Risk     string `json:"risk"`
	Title    string `json:"title"`
	WhyHuman string `json:"why_human"`
	// Recommendation is what the briefer recommends the operator do, plain
	// text; "" when it gave none (LEG-778).
	Recommendation string        `json:"recommendation,omitempty"`
	Check          string        `json:"check"`
	Source         BriefSource   `json:"source"`
	Anchors        []BriefAnchor `json:"anchors"`
	Change         string        `json:"change"`
	Outcome        string        `json:"outcome,omitempty"`
	OutcomeNote    string        `json:"outcome_note,omitempty"`
	OutcomeAt      string        `json:"outcome_at,omitempty"`
	LoopItemID     string        `json:"loop_item_id,omitempty"`
	// CarriedRevision is the revision where the operator gave the outcome
	// this item carries over from an earlier brief; 0 when given here.
	CarriedRevision int `json:"carried_revision,omitempty"`
	// PriorOutcome, PriorOutcomeNote and PriorRevision are the outcome an
	// earlier revision's item had when this one starts open again: what
	// changed since is for the operator to judge.
	PriorOutcome     string `json:"prior_outcome,omitempty"`
	PriorOutcomeNote string `json:"prior_outcome_note,omitempty"`
	PriorRevision    int    `json:"prior_revision,omitempty"`
}

// ReviewBriefView is a brief with its items, as the review tour and the API
// show it. Count is the items that are not resolved.
type ReviewBriefView struct {
	store.ReviewBrief
	Repo  string                `json:"repo,omitempty"`
	Heads map[string]string     `json:"heads"`
	Items []ReviewBriefItemView `json:"items"`
	Count int                   `json:"count"`
	// PullRequests are where the brief's pull requests stand now, by number,
	// as every surface says it (PRStatus).
	PullRequests map[string]PRStatusView `json:"pull_requests,omitempty"`
	// Messages are the questions asked about the items and their answers.
	Messages []ReviewBriefMessageView `json:"messages"`
}

// briefItemKey is an item's identity across a loop's briefs: its kind, its
// source and the first file it points at. A later brief's item with the
// same key is the same item, changed or not.
func briefItemKey(kind string, source BriefSource, anchors []BriefAnchor) string {
	path := ""
	if len(anchors) > 0 {
		path = anchors[0].Path
	}
	sum := sha1.Sum([]byte(kind + "|" + source.Type + "|" + source.Ref + "|" + path))
	return hex.EncodeToString(sum[:])
}

// briefItemView reads a stored item.
func briefItemView(item store.ReviewBriefItem) ReviewBriefItemView {
	view := ReviewBriefItemView{ID: item.ID, Key: item.Key, Kind: item.Kind, KindLabel: BriefKindLabel(item.Kind), Severity: item.Severity, Risk: item.Severity,
		Title: item.Title, WhyHuman: item.WhyHuman, Recommendation: item.Recommendation, Check: item.CheckText, Change: item.Change, Outcome: item.Outcome, OutcomeNote: item.OutcomeNote,
		OutcomeAt: item.OutcomeAt, LoopItemID: item.LoopItemID, Anchors: []BriefAnchor{}, CarriedRevision: item.CarriedRevision,
		PriorOutcome: item.PriorOutcome, PriorOutcomeNote: item.PriorOutcomeNote, PriorRevision: item.PriorRevision}
	_ = json.Unmarshal([]byte(item.Source), &view.Source)
	_ = json.Unmarshal([]byte(item.Anchors), &view.Anchors)
	if view.Anchors == nil {
		view.Anchors = []BriefAnchor{}
	}
	return view
}

// reviewBriefView is a brief with its items.
func reviewBriefView(ctx context.Context, db *store.Store, brief *store.ReviewBrief) (*ReviewBriefView, error) {
	items, err := db.ListReviewBriefItems(ctx, brief.ID)
	if err != nil {
		return nil, err
	}
	view := &ReviewBriefView{ReviewBrief: *brief, Heads: map[string]string{}, Items: []ReviewBriefItemView{}}
	_ = json.Unmarshal([]byte(brief.Heads), &view.Heads)
	if loop, err := db.GetReviewLoop(ctx, brief.LoopID); err == nil {
		view.Repo = loop.Repo
		view.PullRequests = BriefPullRequests(ctx, db, loop.Repo, view.Heads)
	}
	for _, item := range items {
		v := briefItemView(item)
		view.Items = append(view.Items, v)
		if v.Change != BriefChangeResolved {
			view.Count++
		}
	}
	if view.Messages, err = briefMessages(ctx, db, view); err != nil {
		return nil, err
	}
	return view, nil
}

// BriefPullRequests are where a brief's pull requests (the keys of its heads)
// stand now, by number; one never read is left out.
func BriefPullRequests(ctx context.Context, db *store.Store, repo string, heads map[string]string) map[string]PRStatusView {
	var numbers []int
	for key := range heads {
		if number, err := strconv.Atoi(key); err == nil {
			numbers = append(numbers, number)
		}
	}
	out := map[string]PRStatusView{}
	for number, status := range prStatuses(ctx, db, repo, numbers) {
		out[strconv.Itoa(number)] = status.View()
	}
	return out
}

// LatestReviewBriefForTask is the newest brief about a board task, with its
// items; nil when it has none.
func LatestReviewBriefForTask(ctx context.Context, db *store.Store, taskID string) (*ReviewBriefView, error) {
	brief, err := db.LatestReviewBriefForTask(ctx, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return reviewBriefView(ctx, db, brief)
}

// ErrBriefOutcome is a brief item outcome refused: an unknown outcome, a
// question with no text, or a flag the loop cannot take.
var ErrBriefOutcome = errors.New("brief item outcome refused")

// ErrBriefStale refuses an outcome on, or completing, a stale brief: the
// pull requests moved on from the heads it was written for.
var ErrBriefStale = errors.New("the pull requests were pushed to since this brief was written: they are being reviewed again, and a new brief follows")

// BriefOutcomes records what the operator did with a brief's items.
type BriefOutcomes struct {
	db  *store.Store
	now func() time.Time
	// changed is told of the brief after an outcome, so a gate waiting on
	// it settles at once.
	changed func(brief *store.ReviewBrief)
	// ask sends a question about an item to the author (the review
	// service's Q&A); nil takes none.
	ask func(ctx context.Context, brief *store.ReviewBrief, item store.ReviewBriefItem, question string) error
}

// NewBriefOutcomes records outcomes in db.
func NewBriefOutcomes(db *store.Store) *BriefOutcomes {
	return &BriefOutcomes{db: db, now: time.Now}
}

// OnChanged is told of a brief after each outcome.
func (b *BriefOutcomes) OnChanged(changed func(brief *store.ReviewBrief)) { b.changed = changed }

// Brief is one brief with its items.
func (b *BriefOutcomes) Brief(ctx context.Context, briefID string) (*ReviewBriefView, error) {
	brief, err := b.db.GetReviewBrief(ctx, briefID)
	if err != nil {
		return nil, err
	}
	return reviewBriefView(ctx, b.db, brief)
}

// SetBriefItemOutcome records the operator's outcome of one brief item:
// acknowledged (with an optional note), asked (the note is the question,
// sent to the loop's author agent and kept as a brief message, so the
// outcome keeps no note) or flagged (the note says what to change; the item
// goes back to the review loop as a blocking finding,
// review_brief_actions.go). A resolved item (the previous brief's, which
// this one no longer has) takes none. An empty outcome opens an item again
// (the web's Undo and Change): only one acknowledged in this brief, since a
// flag already went to the review loop, a question to the agent, and a
// carried outcome was given in an earlier revision (LEG-778).
func (b *BriefOutcomes) SetBriefItemOutcome(ctx context.Context, briefID, itemID, outcome, note string) (*ReviewBriefView, error) {
	outcome, note = strings.TrimSpace(outcome), strings.TrimSpace(note)
	switch outcome {
	case "":
		note = ""
	case BriefAcknowledged, BriefFlagged:
	case BriefAsked:
		if note == "" {
			return nil, fmt.Errorf("%w: a question needs its text", ErrBriefOutcome)
		}
		if b.ask == nil {
			return nil, fmt.Errorf("%w: questions are not taken here", ErrBriefOutcome)
		}
	default:
		return nil, fmt.Errorf("%w: %q (an item is acknowledged, asked or flagged)", ErrBriefOutcome, outcome)
	}
	brief, err := b.db.GetReviewBrief(ctx, briefID)
	if err != nil {
		return nil, err
	}
	if brief.State == BriefStale {
		return nil, ErrBriefStale
	}
	items, err := b.db.ListReviewBriefItems(ctx, briefID)
	if err != nil {
		return nil, err
	}
	var item *store.ReviewBriefItem
	for i := range items {
		if items[i].ID == itemID {
			item = &items[i]
		}
	}
	if item == nil {
		return nil, store.ErrNotFound
	}
	if item.Change == BriefChangeResolved {
		return nil, fmt.Errorf("%w: item %s is resolved: the brief no longer has it", ErrBriefOutcome, itemID)
	}
	stored, by, at := note, "operator", b.now().UTC().Format(time.RFC3339)
	switch outcome {
	case "":
		if err := reopenable(*item); err != nil {
			return nil, err
		}
		by, at = "", ""
	case BriefAsked:
		if err := b.ask(ctx, brief, *item, note); err != nil {
			return nil, err
		}
		stored = ""
	case BriefFlagged:
		if err := b.flag(ctx, brief, *item, note); err != nil {
			return nil, err
		}
	}
	if err := b.db.SetReviewBriefItemOutcome(ctx, briefID, itemID, outcome, stored, by, at); err != nil {
		return nil, err
	}
	if b.changed != nil {
		b.changed(brief)
	}
	return reviewBriefView(ctx, b.db, brief)
}

// reopenable refuses to open an item again unless the operator
// acknowledged it in this brief.
func reopenable(item store.ReviewBriefItem) error {
	switch {
	case item.CarriedRevision > 0:
		return fmt.Errorf("%w: item %s carries an outcome given in an earlier revision (%d); it cannot be opened again here", ErrBriefOutcome, item.ID, item.CarriedRevision)
	case item.Outcome == BriefFlagged:
		return fmt.Errorf("%w: item %s was flagged, and the flag already went to the review loop", ErrBriefOutcome, item.ID)
	case item.Outcome == BriefAsked:
		return fmt.Errorf("%w: item %s was asked about, and the question already went to the agent", ErrBriefOutcome, item.ID)
	case item.Outcome != BriefAcknowledged:
		return fmt.Errorf("%w: item %s is not acknowledged, so there is nothing to open again", ErrBriefOutcome, item.ID)
	}
	return nil
}

// briefs are the review briefs the review service serves: an outcome
// publishes the run's change, so the engine ticks and a gate waiting on the
// brief settles at once.
func (r *ReviewService) briefs() *BriefOutcomes {
	outcomes := NewBriefOutcomes(r.store)
	outcomes.ask = r.askAboutBriefItem
	outcomes.OnChanged(r.briefChanged)
	return outcomes
}

// briefChanged publishes a brief's run as changed, so the engine ticks and
// its gate settles.
func (r *ReviewService) briefChanged(brief *store.ReviewBrief) {
	if r.bus != nil && brief.RunID != "" {
		r.bus.Publish(events.Event{Type: events.EventWorkflowChanged, Payload: events.WorkflowChangedPayload{RunID: brief.RunID, StepID: brief.StepPath, Kind: ReviewLoopChangedKind}, At: time.Now()})
	}
}

// ReviewBrief is one review brief with its items (GET /api/review-briefs/{id}).
func (r *ReviewService) ReviewBrief(ctx context.Context, briefID string) (*ReviewBriefView, error) {
	return r.briefs().Brief(ctx, briefID)
}

// SetBriefItemOutcome records the operator's outcome of a brief item
// (POST /api/review-briefs/{id}/items/{item}/outcome).
func (r *ReviewService) SetBriefItemOutcome(ctx context.Context, briefID, itemID, outcome, note string) (*ReviewBriefView, error) {
	return r.briefs().SetBriefItemOutcome(ctx, briefID, itemID, outcome, note)
}

// ReviewBriefMarkdown is a brief as Markdown: every item not resolved, as
// its pull request comment gives them. The review handoff packet's export
// when a tour has a brief.
func (r *ReviewService) ReviewBriefMarkdown(ctx context.Context, briefID string) (string, error) {
	view, err := r.ReviewBrief(ctx, briefID)
	if err != nil {
		return "", err
	}
	var items []ReviewBriefItemView
	for _, item := range view.Items {
		if item.Change != BriefChangeResolved {
			items = append(items, item)
		}
	}
	return briefCommentBody(view.Repo, view, items, 0, 0, false), nil
}

// ReviewBriefOutcomeCounts are the brief items made since (RFC 3339; ""
// for all) by kind and outcome, for the Reports page: which kinds the
// operator only acknowledges, and which they ask about or flag.
func (r *ReviewService) ReviewBriefOutcomeCounts(ctx context.Context, since string) ([]store.ReviewBriefOutcomeCount, error) {
	counts, err := r.store.ReviewBriefOutcomeCounts(ctx, since)
	if counts == nil {
		counts = []store.ReviewBriefOutcomeCount{}
	}
	return counts, err
}
