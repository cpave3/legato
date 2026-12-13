package service

import (
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/reviewscope"
	"github.com/cpave3/legato/internal/engine/store"
)

// Shadow review outcomes (LEG-1093, spec LEG-1055 phase 3, decided in
// LEG-1059 and LEG-1062): once the real loop closes, each shadow review is
// scored from the loop's history. Each finding a shadow pass captured gets
// the first label that holds:
//
//   - confirmed_by_reviewer: the real reviewer raised a finding on
//     overlapping lines in that pass or a later one;
//   - fixed_by_author: the author's push after that pass changed those
//     lines;
//   - raised_by_person: a counted comment from a person (not a bot) is on
//     those lines;
//   - unconfirmed: none of these.
//
// Each finding the real loop posted is matched, when a shadow finding of
// that pass or an earlier one is on overlapping lines, else missed. Lines
// overlap in the same pull request and path, by reviewscope's line ranges.
// scoreShadowReview is pure: the history is read before it.

// A shadow finding's labels, and a real finding's.
const (
	ShadowFindingConfirmedByReviewer = "confirmed_by_reviewer"
	ShadowFindingFixedByAuthor       = "fixed_by_author"
	ShadowFindingRaisedByPerson      = "raised_by_person"
	ShadowFindingUnconfirmed         = "unconfirmed"
	RealFindingMatched               = "matched"
	RealFindingMissed                = "missed"
)

// ShadowReviewCounts are a shadow review's outcome counted: its findings by
// label, and the real loop's findings matched or missed.
type ShadowReviewCounts struct {
	ConfirmedByReviewer int `json:"confirmed_by_reviewer"`
	FixedByAuthor       int `json:"fixed_by_author"`
	RaisedByPerson      int `json:"raised_by_person"`
	Unconfirmed         int `json:"unconfirmed"`
	Matched             int `json:"matched"`
	Missed              int `json:"missed"`
}

// add counts one label.
func (c *ShadowReviewCounts) add(label string) {
	switch label {
	case ShadowFindingConfirmedByReviewer:
		c.ConfirmedByReviewer++
	case ShadowFindingFixedByAuthor:
		c.FixedByAuthor++
	case ShadowFindingRaisedByPerson:
		c.RaisedByPerson++
	case ShadowFindingUnconfirmed:
		c.Unconfirmed++
	case RealFindingMatched:
		c.Matched++
	case RealFindingMissed:
		c.Missed++
	}
}

// Plus is c and o added.
func (c ShadowReviewCounts) Plus(o ShadowReviewCounts) ShadowReviewCounts {
	return ShadowReviewCounts{ConfirmedByReviewer: c.ConfirmedByReviewer + o.ConfirmedByReviewer, FixedByAuthor: c.FixedByAuthor + o.FixedByAuthor,
		RaisedByPerson: c.RaisedByPerson + o.RaisedByPerson, Unconfirmed: c.Unconfirmed + o.Unconfirmed, Matched: c.Matched + o.Matched,
		Missed: c.Missed + o.Missed}
}

// ShadowFindings is how many findings the shadow captured.
func (c ShadowReviewCounts) ShadowFindings() int {
	return c.ConfirmedByReviewer + c.FixedByAuthor + c.RaisedByPerson + c.Unconfirmed
}

// ShadowReviewEvidence is what a shadow review's outcome was read from:
// each shadow pass, each finding with its label and what gave it, and the
// pushes that could not be read.
type ShadowReviewEvidence struct {
	Passes         []ShadowPassEvidence    `json:"passes"`
	ShadowFindings []ShadowFindingEvidence `json:"shadow_findings"`
	RealFindings   []RealFindingEvidence   `json:"real_findings"`
	// UnreadPushes are pushes whose change could not be read ("pass N:
	// #pr: why"); UnknownPushes the passes followed by another whose push
	// was never read. A finding of such a pass is not fixed_by_author.
	UnreadPushes  []string `json:"unread_pushes,omitempty"`
	UnknownPushes []int    `json:"unknown_pushes,omitempty"`
}

// ShadowPassEvidence is one shadow pass as scored.
type ShadowPassEvidence struct {
	Pass     int    `json:"pass"`
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	Findings int    `json:"findings"`
}

// ShadowFindingEvidence is one finding a shadow pass captured, labelled,
// with what gave its label: the real finding, the push or the comment.
type ShadowFindingEvidence struct {
	Pass     int    `json:"pass"`
	Index    int    `json:"index"`
	PR       int    `json:"pr"`
	Path     string `json:"path,omitempty"`
	Start    int    `json:"start,omitempty"`
	End      int    `json:"end,omitempty"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Label    string `json:"label"`
	// Finding and RealPass: the real finding that confirmed it.
	Finding  string `json:"finding,omitempty"`
	RealPass int    `json:"real_pass,omitempty"`
	// PushAfterPass: the push that changed its lines came after that pass.
	PushAfterPass int `json:"push_after_pass,omitempty"`
	// Comment and Author: the person's comment on its lines.
	Comment string `json:"comment,omitempty"`
	Author  string `json:"author,omitempty"`
}

// RealFindingEvidence is one finding the real loop posted, matched or
// missed, with the shadow finding that matched it.
type RealFindingEvidence struct {
	ID          string `json:"id"`
	Pass        int    `json:"pass"`
	PR          int    `json:"pr"`
	Path        string `json:"path,omitempty"`
	Start       int    `json:"start,omitempty"`
	End         int    `json:"end,omitempty"`
	Severity    string `json:"severity"`
	Title       string `json:"title"`
	Label       string `json:"label"`
	ShadowPass  int    `json:"shadow_pass,omitempty"`
	ShadowIndex int    `json:"shadow_index,omitempty"`
}

// ShadowReviewScore is a shadow review scored.
type ShadowReviewScore struct {
	Counts   ShadowReviewCounts
	Evidence ShadowReviewEvidence
}

// shadowReviewHistory is what a shadow review is scored from: its shadow
// passes, and the real loop's passes, posted findings, items (counted
// comments among them) and pushes.
type shadowReviewHistory struct {
	Passes     []store.ReviewShadowPass
	RealPasses []int
	Findings   []store.ReviewLoopFinding
	Comments   []store.ReviewLoopItem
	Pushes     []store.ReviewShadowPush
}

// findingPlace is where a finding is: its pull request, path and lines.
type findingPlace struct {
	pr    int
	path  string
	lines reviewscope.LineRange
}

func placeOf(pr int, p string, start, end int) findingPlace {
	return findingPlace{pr: pr, path: cleanFindingPath(p), lines: reviewscope.Lines(start, end)}
}

// cleanFindingPath is a path as findings are compared: cleaned, without a
// leading "./"; "" stays "".
func cleanFindingPath(p string) string {
	p = strings.TrimPrefix(strings.TrimSpace(p), "./")
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

// overlaps says two places share a line of one path of one pull request.
func (a findingPlace) overlaps(b findingPlace) bool {
	return a.pr == b.pr && a.path != "" && a.path == b.path && reviewscope.Overlaps(a.lines, b.lines)
}

// shadowFinding is a captured shadow finding with its place.
type shadowFinding struct {
	pass, index int
	finding     SubmittedFinding
	place       findingPlace
}

// scoreShadowReview scores a shadow review from its loop's history.
func scoreShadowReview(h shadowReviewHistory) ShadowReviewScore {
	out := ShadowReviewScore{Evidence: ShadowReviewEvidence{Passes: []ShadowPassEvidence{}, ShadowFindings: []ShadowFindingEvidence{},
		RealFindings: []RealFindingEvidence{}}}
	var found []shadowFinding
	for _, p := range h.Passes {
		captured := capturedShadowFindings(p)
		out.Evidence.Passes = append(out.Evidence.Passes, ShadowPassEvidence{Pass: p.Pass, State: p.State, Reason: p.Reason, Findings: len(captured)})
		found = append(found, captured...)
	}
	pushes := readShadowPushes(h, &out.Evidence)
	for _, f := range found {
		ev := labelShadowFinding(f, h, pushes)
		out.Counts.add(ev.Label)
		out.Evidence.ShadowFindings = append(out.Evidence.ShadowFindings, ev)
	}
	for _, r := range h.Findings {
		ev := matchRealFinding(r, found)
		out.Counts.add(ev.Label)
		out.Evidence.RealFindings = append(out.Evidence.RealFindings, ev)
	}
	return out
}

// capturedShadowFindings are the findings a captured shadow pass's review
// holds; none for a pass that captured none.
func capturedShadowFindings(p store.ReviewShadowPass) []shadowFinding {
	if p.State != store.ReviewShadowCaptured || p.Review == nil {
		return nil
	}
	var review shadowCapturedReview
	if err := json.Unmarshal([]byte(*p.Review), &review); err != nil {
		return nil
	}
	out := make([]shadowFinding, 0, len(review.Findings))
	for i, f := range review.Findings {
		sf := shadowFinding{pass: p.Pass, index: i, finding: f, place: findingPlace{pr: f.PR}}
		if f.Place != nil {
			sf.place = placeOf(f.PR, f.Place.Path, f.Place.StartLine, f.Place.Line)
		}
		out = append(out, sf)
	}
	return out
}

// shadowPushLines are the lines each push changed: by earlier pass, then
// a place's key (pull request and path).
type shadowPushLines map[int]map[string][]reviewscope.LineRange

func pushKey(pr int, p string) string { return strconv.Itoa(pr) + "\x00" + p }

// readShadowPushes reads the pushes, noting on the evidence those that
// could not be read and the passes whose push was never read.
func readShadowPushes(h shadowReviewHistory, ev *ShadowReviewEvidence) shadowPushLines {
	out := shadowPushLines{}
	for _, p := range h.Pushes {
		out[p.Pass] = pushLines(p)
		var unread []string
		// codeeval-ignore lost-errors/fallback: a push row's unread list is this package's own JSON; one that does not read lists nothing
		_ = json.Unmarshal([]byte(p.Unread), &unread)
		for _, u := range unread {
			ev.UnreadPushes = append(ev.UnreadPushes, fmt.Sprintf("pass %d: %s", p.Pass, u))
		}
	}
	real := map[int]bool{}
	for _, n := range h.RealPasses {
		real[n] = true
	}
	for _, n := range h.RealPasses {
		if _, read := out[n]; !read && real[n+1] {
			ev.UnknownPushes = append(ev.UnknownPushes, n)
		}
	}
	return out
}

// pushLines are one push's changed lines by place key.
func pushLines(p store.ReviewShadowPush) map[string][]reviewscope.LineRange {
	var changed map[string]map[string][][2]int
	if err := json.Unmarshal([]byte(p.Changed), &changed); err != nil {
		return nil
	}
	out := map[string][]reviewscope.LineRange{}
	for pr, paths := range changed {
		n, err := strconv.Atoi(pr)
		if err != nil {
			continue
		}
		for file, ranges := range paths {
			key := pushKey(n, cleanFindingPath(file))
			for _, r := range ranges {
				out[key] = append(out[key], reviewscope.Lines(r[0], r[1]))
			}
		}
	}
	return out
}

// labelShadowFinding gives a shadow finding the first label that holds.
func labelShadowFinding(f shadowFinding, h shadowReviewHistory, pushes shadowPushLines) ShadowFindingEvidence {
	ev := ShadowFindingEvidence{Pass: f.pass, Index: f.index, PR: f.finding.PR, Path: f.place.path, Start: f.place.lines.Start,
		End: f.place.lines.End, Severity: f.finding.Severity, Title: f.finding.Title, Label: ShadowFindingUnconfirmed}
	if r, ok := confirmingFinding(f, h.Findings); ok {
		ev.Label, ev.Finding, ev.RealPass = ShadowFindingConfirmedByReviewer, r.ID, r.Pass
		return ev
	}
	if pushChanged(f, pushes) {
		ev.Label, ev.PushAfterPass = ShadowFindingFixedByAuthor, f.pass
		return ev
	}
	if c, ok := personComment(f, h.Comments); ok {
		ev.Label, ev.Comment, ev.Author = ShadowFindingRaisedByPerson, c.ID, c.Author
	}
	return ev
}

// confirmingFinding is the real finding of the shadow finding's pass or a
// later one on overlapping lines.
func confirmingFinding(f shadowFinding, real []store.ReviewLoopFinding) (store.ReviewLoopFinding, bool) {
	for _, r := range real {
		if r.Pass >= f.pass && f.place.overlaps(placeOf(r.PR, r.Path, r.StartLine, r.Line)) {
			return r, true
		}
	}
	return store.ReviewLoopFinding{}, false
}

// pushChanged says the push after the shadow finding's pass changed its
// lines.
func pushChanged(f shadowFinding, pushes shadowPushLines) bool {
	if f.place.path == "" {
		return false
	}
	for _, lines := range pushes[f.pass][pushKey(f.place.pr, f.place.path)] {
		if reviewscope.Overlaps(f.place.lines, lines) {
			return true
		}
	}
	return false
}

// personComment is a counted comment from a person on the shadow
// finding's lines. A bot's login ends in "[bot]", which a person's never
// does (sameLogin).
func personComment(f shadowFinding, items []store.ReviewLoopItem) (store.ReviewLoopItem, bool) {
	for _, c := range items {
		if c.Kind != "comment" || strings.TrimSpace(c.Author) == "" || strings.HasSuffix(strings.ToLower(c.Author), "[bot]") {
			continue
		}
		if f.place.overlaps(placeOf(c.PR, c.Path, 0, c.Line)) {
			return c, true
		}
	}
	return store.ReviewLoopItem{}, false
}

// matchRealFinding matches a real finding to a shadow finding of its pass
// or an earlier one on overlapping lines.
func matchRealFinding(r store.ReviewLoopFinding, found []shadowFinding) RealFindingEvidence {
	place := placeOf(r.PR, r.Path, r.StartLine, r.Line)
	ev := RealFindingEvidence{ID: r.ID, Pass: r.Pass, PR: r.PR, Path: place.path, Start: place.lines.Start, End: place.lines.End,
		Severity: r.Severity, Title: r.Title, Label: RealFindingMissed}
	for _, f := range found {
		if f.pass <= r.Pass && place.overlaps(f.place) {
			ev.Label, ev.ShadowPass, ev.ShadowIndex = RealFindingMatched, f.pass, f.index
			return ev
		}
	}
	return ev
}
