package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// BriefSubmission is a briefer's brief, given through submit_brief: its
// items, or Nothing with why nothing needs the operator.
type BriefSubmission struct {
	Nothing string               `json:"nothing,omitempty"`
	Items   []SubmittedBriefItem `json:"items,omitempty"`
}

// SubmittedBriefItem is one item of a submission.
type SubmittedBriefItem struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	WhyHuman string `json:"why_human"`
	// Recommendation is what the briefer recommends the operator do, in
	// one or two sentences of plain text; optional (LEG-778).
	Recommendation string                 `json:"recommendation,omitempty"`
	Check          string                 `json:"check"`
	Source         BriefSource            `json:"source"`
	Anchors        []SubmittedBriefAnchor `json:"anchors,omitempty"`
}

// SubmittedBriefAnchor is a range of lines an item points at: of the pull
// request's approved head (side RIGHT, the default), or of its base for
// deleted lines (LEFT).
type SubmittedBriefAnchor struct {
	PR        int    `json:"pr"`
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line,omitempty"`
	Side      string `json:"side,omitempty"`
}

// BriefSubmitResult is what the briefer is told of its submission.
type BriefSubmitResult struct {
	BriefID string `json:"brief_id"`
	Count   int    `json:"count"`
	Message string `json:"message"`
}

// ErrNotTheBriefer refuses a brief from any session but the brief's
// briefer.
var ErrNotTheBriefer = errors.New("only the brief's briefer submits a brief")

// restatesAChange are how a why_human that only says what changed begins:
// a change is not a reason a person must look.
var restatesAChange = []string{"i changed", "i've changed", "i have changed", "i added", "i updated", "i removed", "this pr changes", "this pr adds",
	"this pr updates", "this pr removes", "this change changes", "changed ", "changes ", "added ", "updated ", "removed "}

// SubmitBrief takes a briefer's brief, from the card it runs on. It drops
// items about the pipeline (dropPipelineItems), logs them, checks
// the submission (kinds, severities, why_human, check, the cap, anchors at
// the approved heads), stores the items with their excerpts and how each
// stands against the previous brief, and stops the briefer. A submission
// from any session but the brief's briefer is refused.
func (s *ReviewPassService) SubmitBrief(ctx context.Context, taskID, executionID string, sub BriefSubmission) (BriefSubmitResult, error) {
	s.briefMu.Lock()
	defer s.briefMu.Unlock()
	// The briefer names the card it runs on: the loop's host task, or the
	// work's own card (LEG-774).
	brief, err := s.db.BriefingReviewBriefOnCard(ctx, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return BriefSubmitResult{}, fmt.Errorf("%w: no brief is being written on %s", ErrNotTheBriefer, taskID)
	}
	if err != nil {
		return BriefSubmitResult{}, err
	}
	if executionID == "" || (brief.ExecutionID != "" && brief.ExecutionID != executionID) {
		return BriefSubmitResult{}, ErrNotTheBriefer
	}
	rec, err := s.db.GetReviewLoop(ctx, brief.LoopID)
	if err != nil {
		return BriefSubmitResult{}, err
	}
	layers, err := s.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return BriefSubmitResult{}, err
	}
	heads := map[string]string{}
	_ = json.Unmarshal([]byte(brief.Heads), &heads)
	sub, dropped := dropPipelineItems(sub)
	items, problems := s.checkBrief(ctx, rec, layers, heads, sub)
	if len(problems) > 0 {
		return BriefSubmitResult{}, &ReviewSubmissionError{Problems: problems, Tool: "submit_brief"}
	}
	items, err = s.markChanges(ctx, brief, items)
	if err != nil {
		return BriefSubmitResult{}, err
	}
	count := 0
	for _, item := range items {
		if item.Change != BriefChangeResolved {
			count++
		}
	}
	if err := s.db.ReplaceReviewBriefItems(ctx, brief.ID, items, count == 0, s.now()); err != nil {
		return BriefSubmitResult{}, err
	}
	logDroppedItems(brief.ID, dropped)
	_ = s.opts.Agents.KillAgentInSlot(ctx, taskID, SlotBriefer)
	s.changed(brief.HostTask)
	message := fmt.Sprintf("Accepted: the brief holds %d %s for the operator.", count, plural(count, "item", "items"))
	if count == 0 {
		message = "Accepted: nothing needs the operator."
	}
	if n := len(dropped); n > 0 {
		message += fmt.Sprintf(" Legato dropped %d %s about CI or the pull request's state.", n, plural(n, "item", "items"))
	}
	message += " You are done; end your turn."
	return BriefSubmitResult{BriefID: brief.ID, Count: count, Message: message}, nil
}

// checkBrief checks a submission and turns it into items with their keys,
// anchors pinned at the heads and excerpts read; or lists every problem.
func (s *ReviewPassService) checkBrief(ctx context.Context, rec *store.ReviewLoop, layers []store.ReviewLoopPR, heads map[string]string, sub BriefSubmission) ([]store.ReviewBriefItem, []string) {
	var problems []string
	nothing := strings.TrimSpace(sub.Nothing)
	switch {
	case nothing != "" && len(sub.Items) > 0:
		problems = append(problems, "give items, or nothing with why nothing needs the operator, not both")
	case nothing == "" && len(sub.Items) == 0:
		problems = append(problems, "the brief is empty: give items, or nothing with why nothing needs the operator")
	}
	if len(sub.Items) > MaxBriefItems {
		problems = append(problems, fmt.Sprintf("%d items: a brief holds at most %d; keep the ones a person must look at", len(sub.Items), MaxBriefItems))
	}
	bases := map[int]string{}
	for i, l := range layers {
		if i > 0 && layers[i-1].Branch == l.Base && layers[i-1].CleanHead != "" {
			bases[l.Number] = layers[i-1].CleanHead
		} else if tip, err := s.opts.Checkout.Tip(ctx, rec.CloneDir, l.Base); err == nil {
			bases[l.Number] = tip
		}
	}
	keys := map[string]int{}
	var items []store.ReviewBriefItem
	for i, in := range sub.Items {
		label := fmt.Sprintf("items[%d]", i)
		kind, severity := strings.TrimSpace(in.Kind), strings.ToLower(strings.TrimSpace(in.Severity))
		if !knownBriefKind(kind) {
			problems = append(problems, fmt.Sprintf("%s: kind %q is not one of decision, irreversible, unverified, deviation, disputed, follow_up", label, in.Kind))
		}
		if severity != BriefSeverityHigh && severity != BriefSeverityMedium && severity != BriefSeverityLow {
			problems = append(problems, fmt.Sprintf("%s: severity %q is not high, medium or low", label, in.Severity))
		}
		if strings.TrimSpace(in.Title) == "" {
			problems = append(problems, label+": title is empty")
		}
		why := strings.TrimSpace(in.WhyHuman)
		switch {
		case why == "":
			problems = append(problems, label+": why_human is empty: say why an agent could not or should not settle it")
		case restatesChange(why):
			problems = append(problems, label+": why_human only says what changed; say why a person must look at it")
		}
		if strings.TrimSpace(in.Check) == "" {
			problems = append(problems, label+": check is empty: say how the operator verifies it in under two minutes")
		}
		source := BriefSource{Type: strings.TrimSpace(in.Source.Type), Ref: strings.TrimSpace(in.Source.Ref), Text: strings.TrimSpace(in.Source.Text)}
		if !slices.Contains(briefSourceTypes, source.Type) {
			problems = append(problems, fmt.Sprintf("%s: source type %q is not one of %s", label, in.Source.Type, strings.Join(briefSourceTypes, ", ")))
		}
		var anchors []BriefAnchor
		for j, a := range in.Anchors {
			anchor, problem := s.checkAnchor(ctx, rec, heads, bases, a)
			if problem != "" {
				problems = append(problems, fmt.Sprintf("%s.anchors[%d]: %s", label, j, problem))
				continue
			}
			anchors = append(anchors, anchor)
		}
		key := briefItemKey(kind, source, anchors)
		if other, ok := keys[key]; ok {
			problems = append(problems, fmt.Sprintf("%s has the same kind, source and first file as items[%d]: make them one item", label, other))
		}
		keys[key] = i
		sourceJSON, _ := json.Marshal(source)
		if anchors == nil {
			anchors = []BriefAnchor{}
		}
		anchorsJSON, _ := json.Marshal(anchors)
		items = append(items, store.ReviewBriefItem{ID: store.NewReviewBriefItemID(), Key: key, Kind: kind, Severity: severity, Title: strings.TrimSpace(in.Title),
			WhyHuman: why, Recommendation: strings.TrimSpace(in.Recommendation), CheckText: strings.TrimSpace(in.Check), Source: string(sourceJSON), Anchors: string(anchorsJSON), Change: BriefChangeNew})
	}
	return items, problems
}

// restatesChange says whether a why_human only says what changed.
func restatesChange(why string) bool {
	lower := strings.ToLower(why)
	for _, prefix := range restatesAChange {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// checkAnchor checks an anchor against the loop's approved head of its pull
// request (or its base for side LEFT), and pins it there with an excerpt.
func (s *ReviewPassService) checkAnchor(ctx context.Context, rec *store.ReviewLoop, heads map[string]string, bases map[int]string, a SubmittedBriefAnchor) (BriefAnchor, string) {
	head, ok := heads[strconv.Itoa(a.PR)]
	if !ok {
		return BriefAnchor{}, fmt.Sprintf("pr %d is not a pull request of this review", a.PR)
	}
	path := strings.TrimSpace(a.Path)
	if path == "" {
		return BriefAnchor{}, "path is empty"
	}
	side := strings.ToUpper(strings.TrimSpace(a.Side))
	if side == "" {
		side = "RIGHT"
	}
	sha := head
	switch side {
	case "RIGHT":
	case "LEFT":
		if sha = bases[a.PR]; sha == "" {
			return BriefAnchor{}, fmt.Sprintf("#%d's base cannot be read: anchor its head (side RIGHT)", a.PR)
		}
	default:
		return BriefAnchor{}, fmt.Sprintf("side %q is not RIGHT or LEFT", a.Side)
	}
	end := a.EndLine
	if end == 0 {
		end = a.StartLine
	}
	if a.StartLine < 1 || end < a.StartLine {
		return BriefAnchor{}, fmt.Sprintf("lines %d to %d are no range: start_line is 1 or more and end_line not before it", a.StartLine, end)
	}
	lines, found, err := s.opts.Checkout.Lines(ctx, rec.CloneDir, sha, path)
	if err != nil {
		return BriefAnchor{}, fmt.Sprintf("%s could not be read at %s: %v", path, short(sha), err)
	}
	if !found {
		return BriefAnchor{}, fmt.Sprintf("%s is not in #%d at %s", path, a.PR, short(sha))
	}
	if end > lines {
		return BriefAnchor{}, fmt.Sprintf("%s has %d lines at %s, not %d", path, lines, short(sha), end)
	}
	anchor := BriefAnchor{PR: a.PR, Path: path, StartLine: a.StartLine, EndLine: end, Side: side, HeadSHA: sha}
	if excerpt, err := s.opts.Checkout.Excerpt(ctx, rec.CloneDir, sha, path, a.StartLine, end); err == nil {
		anchor.Excerpt = excerpt
	}
	return anchor, ""
}

// markChanges marks each item against the brief's previous one by key.
// An item with a key the previous brief had is unchanged when what it is
// about has not moved (sameSubject: the lines it points at, its severity),
// however the briefer worded it, and changed otherwise; a new key is new.
// An unchanged item carries an acknowledgement over, with the revision it
// was given in (LEG-775). Any other earlier outcome (an acknowledgement of
// what has since changed, a question, a flag) is not carried: the item
// starts open, with that outcome kept as context. Each item of the previous
// brief this one no longer has is added as resolved, with its outcome.
func (s *ReviewPassService) markChanges(ctx context.Context, brief *store.ReviewBrief, items []store.ReviewBriefItem) ([]store.ReviewBriefItem, error) {
	if brief.PreviousID == "" {
		return items, nil
	}
	previousBrief, err := s.db.GetReviewBrief(ctx, brief.PreviousID)
	if err != nil {
		return nil, err
	}
	previous, err := s.db.ListReviewBriefItems(ctx, brief.PreviousID)
	if err != nil {
		return nil, err
	}
	return markAgainst(previous, previousBrief.Revision, items), nil
}

// markAgainst marks items against the items of the brief of revision
// previousRevision, as markChanges says.
func markAgainst(previous []store.ReviewBriefItem, previousRevision int, items []store.ReviewBriefItem) []store.ReviewBriefItem {
	before := map[string]store.ReviewBriefItem{}
	for _, item := range previous {
		if item.Change != BriefChangeResolved {
			before[item.Key] = item
		}
	}
	for i, item := range items {
		old, ok := before[item.Key]
		if !ok {
			continue
		}
		delete(before, item.Key)
		// Where the old item's outcome was given: in the previous brief,
		// unless it carried it from an earlier one.
		given := previousRevision
		if old.CarriedRevision > 0 {
			given = old.CarriedRevision
		}
		items[i].Change = BriefChangeChanged
		if sameSubject(old, item) {
			items[i].Change = BriefChangeUnchanged
		}
		carryOutcome(&items[i], old, given)
	}
	for _, old := range previous {
		if _, gone := before[old.Key]; !gone {
			continue
		}
		old.ID, old.Change, old.CreatedAt = store.NewReviewBriefItemID(), BriefChangeResolved, ""
		items = append(items, old)
	}
	return items
}

// carryOutcome gives a marked item what it keeps of the old item of its key,
// whose outcome was given in revision given: an unchanged item its
// acknowledgement, any other its earlier outcome as context, or, when the
// old item was left open, the context that one had.
func carryOutcome(item *store.ReviewBriefItem, old store.ReviewBriefItem, given int) {
	switch {
	case item.Change == BriefChangeUnchanged && old.Outcome == BriefAcknowledged:
		item.Outcome, item.OutcomeNote, item.OutcomeAt, item.OutcomeBy = old.Outcome, old.OutcomeNote, old.OutcomeAt, old.OutcomeBy
		item.CarriedRevision = given
	case old.Outcome != "":
		item.PriorOutcome, item.PriorOutcomeNote, item.PriorRevision = old.Outcome, old.OutcomeNote, given
	default:
		item.PriorOutcome, item.PriorOutcomeNote, item.PriorRevision = old.PriorOutcome, old.PriorOutcomeNote, old.PriorRevision
	}
}

// briefSeverityRank orders the severities, low first.
var briefSeverityRank = map[string]int{BriefSeverityLow: 1, BriefSeverityMedium: 2, BriefSeverityHigh: 3}

// sameSubject says whether a later item of the same key is about what the
// earlier one was: its severity no higher, and every line it points at one
// the earlier item showed (anchorShows). The briefer's words are not
// compared, as it writes each item afresh; but an item with no anchors has
// nothing else to show its subject by, so it is the same only in the same
// words, and an anchor whose excerpt does not hold all its lines shows
// nothing.
func sameSubject(old, item store.ReviewBriefItem) bool {
	if briefSeverityRank[item.Severity] > briefSeverityRank[old.Severity] {
		return false
	}
	var was, now []BriefAnchor
	_ = json.Unmarshal([]byte(old.Anchors), &was)
	_ = json.Unmarshal([]byte(item.Anchors), &now)
	if len(now) == 0 {
		return old.Title == item.Title && old.WhyHuman == item.WhyHuman && old.CheckText == item.CheckText
	}
	for _, a := range now {
		if !slices.ContainsFunc(was, func(b BriefAnchor) bool { return anchorShows(b, a) }) {
			return false
		}
	}
	return true
}

// anchorShows says whether an earlier anchor showed every line of a later
// one: the same path and side, the later one's excerpt holding every line
// of its range (an excerpt stops at briefExcerptLines), and a run of the
// earlier one's lines.
func anchorShows(earlier, later BriefAnchor) bool {
	if earlier.Path != later.Path || earlier.Side != later.Side || earlier.Excerpt == "" {
		return false
	}
	if later.Excerpt == "" || strings.Count(later.Excerpt, "\n")+1 != later.EndLine-later.StartLine+1 {
		return false
	}
	return containsLines(earlier.Excerpt, later.Excerpt)
}

// containsLines says whether the lines of part are a run of the lines of
// whole.
func containsLines(whole, part string) bool {
	w, p := strings.Split(whole, "\n"), strings.Split(part, "\n")
	for i := 0; i+len(p) <= len(w); i++ {
		if slices.Equal(w[i:i+len(p)], p) {
			return true
		}
	}
	return false
}
