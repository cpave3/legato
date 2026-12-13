package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/store"
)

// Shadow reviews on a real loop's run page (LEG-1094): for each pass of
// the loop, the real review beside each shadow review's pass of it, with
// their findings matched by overlapping lines in one row, as GET
// /api/review-loops/{loop}/shadows gives them. It reads what the loop and
// its shadow passes recorded; nothing is scored here (the outcome, once
// the loop closes, is review_shadow_outcomes.go's).

// ReviewShadowComparison is a loop's passes, each with the real review and
// its shadow passes side by side. Shadows names the columns, one per
// shadow review (an eval's variant); a loop no shadow rides along has
// none, and no passes.
type ReviewShadowComparison struct {
	LoopID  string                 `json:"loop_id"`
	Shadows []ReviewShadowColumn   `json:"shadows"`
	Passes  []ReviewShadowPassView `json:"passes"`
}

// ReviewShadowColumn is one shadow review riding the loop: its eval, its
// variant and the review preset it froze ("" until its first shadow pass
// resolved one).
type ReviewShadowColumn struct {
	Eval    string `json:"eval"`
	Variant string `json:"variant"`
	Preset  string `json:"preset,omitempty"`
}

// ReviewShadowPassView is one pass of the real loop: the real review, each
// column's shadow pass of it (in Shadows' order; State "" where the shadow
// review has none), and their findings in rows.
type ReviewShadowPassView struct {
	Pass    int                `json:"pass"`
	Real    ReviewShadowSide   `json:"real"`
	Shadows []ReviewShadowSide `json:"shadows"`
	Rows    []ReviewShadowRow  `json:"rows"`
}

// ReviewShadowSide is one review of a pass, real or shadow: its state (and
// why, for a skipped or failed shadow pass), verdict, findings and blocking
// findings, and what it cost: the reviewer's tokens in the pass, its wall
// time and its prompt's size in characters. Each cost is nil where it is
// not known: no usage reported, the pass not ended, no prompt recorded.
type ReviewShadowSide struct {
	State       string   `json:"state,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	Verdict     string   `json:"verdict,omitempty"`
	Findings    int      `json:"findings"`
	Blocking    int      `json:"blocking"`
	Tokens      *int64   `json:"tokens"`
	WallS       *float64 `json:"wall_s"`
	PromptChars *int     `json:"prompt_chars"`
}

// ReviewShadowRow is one line of a pass's findings: a real finding and, in
// each column, the shadow finding on overlapping lines, or a shadow finding
// nothing real overlaps alone. Shadows is in Shadows' order, nil where the
// column has none.
type ReviewShadowRow struct {
	Real    *ReviewShadowFinding   `json:"real"`
	Shadows []*ReviewShadowFinding `json:"shadows"`
}

// ReviewShadowFinding is a finding as the comparison shows it.
type ReviewShadowFinding struct {
	ID       string `json:"id,omitempty"`
	PR       int    `json:"pr"`
	Path     string `json:"path,omitempty"`
	Start    int    `json:"start,omitempty"`
	End      int    `json:"end,omitempty"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
}

// ShadowReviews is a loop's passes with its shadow reviews beside them;
// ErrReviewPassNotFound when the loop is not there.
func (l *ReviewLoopLookup) ShadowReviews(ctx context.Context, loopID string) (*ReviewShadowComparison, error) {
	if _, err := l.db.GetReviewLoop(ctx, loopID); errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: loop %s", ErrReviewPassNotFound, loopID)
	} else if err != nil {
		return nil, err
	}
	out := &ReviewShadowComparison{LoopID: loopID, Shadows: []ReviewShadowColumn{}, Passes: []ReviewShadowPassView{}}
	shadows, err := l.db.ReviewShadowPassesOfLoop(ctx, loopID)
	if err != nil || len(shadows) == 0 {
		return out, err
	}
	columns, err := l.shadowColumns(ctx, shadows)
	if err != nil {
		return nil, err
	}
	for _, c := range columns {
		out.Shadows = append(out.Shadows, c.ReviewShadowColumn)
	}
	facts, err := l.loopPassFacts(ctx, loopID)
	if err != nil {
		return nil, err
	}
	grid := shadowGrid(shadows, columns)
	for _, p := range facts.passes {
		view, err := l.comparePass(ctx, p, facts, grid[p.Pass], len(columns))
		if err != nil {
			return nil, err
		}
		out.Passes = append(out.Passes, view)
	}
	return out, nil
}

// loopPassFacts is what a loop's real passes recorded.
type loopPassFacts struct {
	passes   []store.ReviewLoopPass
	findings []store.ReviewLoopFinding
	parts    map[int][]store.ReviewPassPart
}

func (l *ReviewLoopLookup) loopPassFacts(ctx context.Context, loopID string) (loopPassFacts, error) {
	var facts loopPassFacts
	var err error
	if facts.passes, err = l.db.ListReviewLoopPasses(ctx, loopID); err != nil {
		return facts, err
	}
	if facts.findings, err = l.db.ListReviewLoopFindings(ctx, loopID); err != nil {
		return facts, err
	}
	facts.parts, err = l.db.ReviewPassPartsOfLoop(ctx, loopID)
	return facts, err
}

// findingsOfPass are the real findings of one pass.
func (f loopPassFacts) findingsOfPass(pass int) []store.ReviewLoopFinding {
	var out []store.ReviewLoopFinding
	for _, finding := range f.findings {
		if finding.Pass == pass {
			out = append(out, finding)
		}
	}
	return out
}

// shadowGrid is each pass's shadow passes, one slot per column.
func shadowGrid(shadows []store.ReviewShadowPass, columns []shadowColumn) map[int][]*store.ReviewShadowPass {
	column := map[string]int{}
	for c, col := range columns {
		column[col.trial] = c
	}
	grid := map[int][]*store.ReviewShadowPass{}
	for i := range shadows {
		p := &shadows[i]
		if grid[p.Pass] == nil {
			grid[p.Pass] = make([]*store.ReviewShadowPass, len(columns))
		}
		grid[p.Pass][column[p.TrialID]] = p
	}
	return grid
}

// comparePass is one pass's real review beside its shadow passes.
func (l *ReviewLoopLookup) comparePass(ctx context.Context, p store.ReviewLoopPass, facts loopPassFacts, shadows []*store.ReviewShadowPass, columns int) (ReviewShadowPassView, error) {
	view := ReviewShadowPassView{Pass: p.Pass, Shadows: make([]ReviewShadowSide, columns)}
	real := facts.findingsOfPass(p.Pass)
	var err error
	if view.Real, err = l.realSide(ctx, p, real, facts.parts[p.Pass]); err != nil {
		return view, err
	}
	found := make([][]shadowFinding, columns)
	for c, sp := range shadows {
		if sp == nil {
			continue
		}
		if view.Shadows[c], found[c], err = l.shadowSide(ctx, *sp); err != nil {
			return view, err
		}
	}
	view.Rows = alignShadowFindings(real, found)
	return view, nil
}

// shadowColumn is a column with the trial its shadow passes name.
type shadowColumn struct {
	ReviewShadowColumn
	trial string
}

// shadowColumns are the shadow reviews the passes belong to, by eval and
// variant.
func (l *ReviewLoopLookup) shadowColumns(ctx context.Context, shadows []store.ReviewShadowPass) ([]shadowColumn, error) {
	seen := map[string]bool{}
	var out []shadowColumn
	for _, p := range shadows {
		if seen[p.TrialID] {
			continue
		}
		seen[p.TrialID] = true
		col := shadowColumn{ReviewShadowColumn: ReviewShadowColumn{Variant: p.VariantName}, trial: p.TrialID}
		trial, err := l.db.GetEvalTrial(ctx, p.TrialID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		col.Eval, col.Preset = trial.EvalName, trial.ReviewPreset
		out = append(out, col)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Eval != out[j].Eval {
			return out[i].Eval < out[j].Eval
		}
		return out[i].Variant < out[j].Variant
	})
	return out, nil
}

// reviewers is the executions that reviewed a pass and the characters of
// the prompts they were given.
type reviewers struct {
	executions []string
	prompt     int
}

// add counts one reviewer: its execution, when it has one, and its prompt.
func (r *reviewers) add(executionID, prompt string) {
	if executionID != "" {
		r.executions = append(r.executions, executionID)
	}
	r.prompt += utf8.RuneCountInString(prompt)
}

// promptChars is the prompt size to show: known when a whole prompt was
// recorded or the parts' prompts hold any text.
func (r reviewers) promptChars(whole *string) *int {
	if whole == nil && r.prompt == 0 {
		return nil
	}
	n := r.prompt
	return &n
}

// blockingOf is how many of some severities are blocking.
func blockingOf(severities []string) int {
	n := 0
	for _, s := range severities {
		if s == SeverityBlocking {
			n++
		}
	}
	return n
}

// realSide is the real review of a pass.
func (l *ReviewLoopLookup) realSide(ctx context.Context, p store.ReviewLoopPass, findings []store.ReviewLoopFinding, parts []store.ReviewPassPart) (ReviewShadowSide, error) {
	side := ReviewShadowSide{State: p.State, Verdict: p.Verdict, Findings: len(findings)}
	severities := make([]string, len(findings))
	for i, f := range findings {
		severities[i] = f.Severity
	}
	side.Blocking = blockingOf(severities)
	var who reviewers
	for _, part := range parts {
		who.add(part.ExecutionID, part.Prompt)
	}
	who.add(p.ExecutionID, "")
	if p.Prompt != nil {
		who.prompt = utf8.RuneCountInString(*p.Prompt)
	}
	side.PromptChars = who.promptChars(p.Prompt)
	started, err := time.Parse(time.RFC3339, p.StartedAt)
	if err != nil {
		return side, nil
	}
	ended := time.Now()
	if end, err := time.Parse(time.RFC3339, p.EndedAt); err == nil {
		ended = end
		wall := ended.Sub(started).Seconds()
		side.WallS = &wall
	}
	return side, l.passTokens(ctx, &side, who.executions, started.UnixMilli(), ended.UnixMilli())
}

// shadowSide is a shadow pass, with the findings it captured.
func (l *ReviewLoopLookup) shadowSide(ctx context.Context, p store.ReviewShadowPass) (ReviewShadowSide, []shadowFinding, error) {
	side := ReviewShadowSide{State: p.State, Reason: p.Reason, Verdict: capturedShadowVerdict(p)}
	found := capturedShadowFindings(p)
	side.Findings = len(found)
	severities := make([]string, len(found))
	for i, f := range found {
		severities[i] = f.finding.Severity
	}
	side.Blocking = blockingOf(severities)
	if p.State == store.ReviewShadowSkipped {
		return side, found, nil
	}
	parts, err := l.db.ReviewShadowPassParts(ctx, p.ID)
	if err != nil {
		return side, nil, err
	}
	var who reviewers
	for _, part := range parts {
		who.add(part.ExecutionID, part.Prompt)
	}
	who.add(p.ExecutionID, "")
	if p.Prompt != nil && len(parts) == 0 {
		who.prompt = utf8.RuneCountInString(*p.Prompt)
	}
	side.PromptChars = who.promptChars(p.Prompt)
	to := time.Now().UnixMilli()
	if !holdsPlace(p.State) {
		to = p.UpdatedMs
		wall := float64(p.UpdatedMs-p.CreatedMs) / 1000
		side.WallS = &wall
	}
	return side, found, l.passTokens(ctx, &side, who.executions, p.CreatedMs, to)
}

// capturedShadowVerdict is the verdict of a captured shadow review, empty
// for any other.
func capturedShadowVerdict(p store.ReviewShadowPass) string {
	if p.State != store.ReviewShadowCaptured || p.Review == nil {
		return ""
	}
	var review shadowCapturedReview
	// codeeval-ignore lost-errors/fallback: a captured review that does not decode shows no verdict; capturedShadowFindings reads none of it either
	if json.Unmarshal([]byte(*p.Review), &review) != nil {
		return ""
	}
	return review.Verdict
}

// passTokens sets a side's tokens: its reviewers' usage inside the pass.
func (l *ReviewLoopLookup) passTokens(ctx context.Context, side *ReviewShadowSide, executions []string, fromMS, toMS int64) error {
	tokens, reported, err := l.db.TokensOfExecutionsIn(ctx, executions, fromMS, toMS+1)
	if err == nil && reported {
		side.Tokens = &tokens
	}
	return err
}

// alignShadowFindings puts a pass's findings in rows: each real finding,
// in order, with each column's first shadow finding on overlapping lines
// not already in a row; then each shadow finding left, column by column,
// alone.
func alignShadowFindings(real []store.ReviewLoopFinding, found [][]shadowFinding) []ReviewShadowRow {
	rows := []ReviewShadowRow{}
	used := make([][]bool, len(found))
	for c := range found {
		used[c] = make([]bool, len(found[c]))
	}
	for _, r := range real {
		place := placeOf(r.PR, r.Path, r.StartLine, r.Line)
		row := ReviewShadowRow{Real: &ReviewShadowFinding{ID: r.ID, PR: r.PR, Path: place.path, Start: place.lines.Start, End: place.lines.End,
			Severity: r.Severity, Title: r.Title}, Shadows: make([]*ReviewShadowFinding, len(found))}
		for c, fs := range found {
			row.Shadows[c] = takeOverlapping(place, fs, used[c])
		}
		rows = append(rows, row)
	}
	return append(rows, unmatchedShadowRows(found, used)...)
}

// takeOverlapping is the first unused finding on lines overlapping place,
// marked used; nil when there is none.
func takeOverlapping(place findingPlace, fs []shadowFinding, used []bool) *ReviewShadowFinding {
	for i, f := range fs {
		if !used[i] && place.overlaps(f.place) {
			used[i] = true
			return shownShadowFinding(f)
		}
	}
	return nil
}

// unmatchedShadowRows is a row for each shadow finding no real finding
// took, column by column.
func unmatchedShadowRows(found [][]shadowFinding, used [][]bool) []ReviewShadowRow {
	var rows []ReviewShadowRow
	for c, fs := range found {
		for i, f := range fs {
			if used[c][i] {
				continue
			}
			row := ReviewShadowRow{Shadows: make([]*ReviewShadowFinding, len(found))}
			row.Shadows[c] = shownShadowFinding(f)
			rows = append(rows, row)
		}
	}
	return rows
}

func shownShadowFinding(f shadowFinding) *ReviewShadowFinding {
	return &ReviewShadowFinding{PR: f.finding.PR, Path: f.place.path, Start: f.place.lines.Start, End: f.place.lines.End,
		Severity: f.finding.Severity, Title: f.finding.Title}
}

// shadowReviewsOf is how many shadow reviews have a shadow pass of the
// loop; 0 when they cannot be read, as the run page then shows none.
func shadowReviewsOf(ctx context.Context, db *store.Store, loopID string) int {
	shadows, err := db.ReviewShadowPassesOfLoop(ctx, loopID)
	if err != nil {
		return 0
	}
	trials := map[string]bool{}
	for _, p := range shadows {
		trials[p.TrialID] = true
	}
	return len(trials)
}
