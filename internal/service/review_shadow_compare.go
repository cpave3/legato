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
	byPass := map[int][]*store.ReviewShadowPass{}
	for i := range shadows {
		p := &shadows[i]
		if byPass[p.Pass] == nil {
			byPass[p.Pass] = make([]*store.ReviewShadowPass, len(columns))
		}
		for c, col := range columns {
			if col.trial == p.TrialID {
				byPass[p.Pass][c] = p
			}
		}
	}
	passes, err := l.db.ListReviewLoopPasses(ctx, loopID)
	if err != nil {
		return nil, err
	}
	findings, err := l.db.ListReviewLoopFindings(ctx, loopID)
	if err != nil {
		return nil, err
	}
	parts, err := l.db.ReviewPassPartsOfLoop(ctx, loopID)
	if err != nil {
		return nil, err
	}
	for _, p := range passes {
		view := ReviewShadowPassView{Pass: p.Pass, Shadows: make([]ReviewShadowSide, len(columns))}
		var real []store.ReviewLoopFinding
		for _, f := range findings {
			if f.Pass == p.Pass {
				real = append(real, f)
			}
		}
		if view.Real, err = l.realSide(ctx, p, real, parts[p.Pass]); err != nil {
			return nil, err
		}
		found := make([][]shadowFinding, len(columns))
		for c, sp := range byPass[p.Pass] {
			if sp == nil {
				continue
			}
			if view.Shadows[c], found[c], err = l.shadowSide(ctx, *sp); err != nil {
				return nil, err
			}
		}
		view.Rows = alignShadowFindings(real, found)
		out.Passes = append(out.Passes, view)
	}
	return out, nil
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

// realSide is the real review of a pass.
func (l *ReviewLoopLookup) realSide(ctx context.Context, p store.ReviewLoopPass, findings []store.ReviewLoopFinding, parts []store.ReviewPassPart) (ReviewShadowSide, error) {
	side := ReviewShadowSide{State: p.State, Verdict: p.Verdict, Findings: len(findings)}
	for _, f := range findings {
		if f.Severity == SeverityBlocking {
			side.Blocking++
		}
	}
	executions := []string{}
	prompt := 0
	for _, part := range parts {
		if part.ExecutionID != "" {
			executions = append(executions, part.ExecutionID)
		}
		prompt += utf8.RuneCountInString(part.Prompt)
	}
	if p.ExecutionID != "" {
		executions = append(executions, p.ExecutionID)
	}
	if p.Prompt != nil {
		prompt = utf8.RuneCountInString(*p.Prompt)
	}
	if p.Prompt != nil || prompt > 0 {
		side.PromptChars = &prompt
	}
	started, startErr := time.Parse(time.RFC3339, p.StartedAt)
	ended, endErr := time.Parse(time.RFC3339, p.EndedAt)
	if startErr != nil {
		return side, nil
	}
	if endErr == nil {
		wall := ended.Sub(started).Seconds()
		side.WallS = &wall
	} else {
		ended = time.Now()
	}
	return side, l.passTokens(ctx, &side, executions, started.UnixMilli(), ended.UnixMilli())
}

// shadowSide is a shadow pass, with the findings it captured.
func (l *ReviewLoopLookup) shadowSide(ctx context.Context, p store.ReviewShadowPass) (ReviewShadowSide, []shadowFinding, error) {
	side := ReviewShadowSide{State: p.State, Reason: p.Reason}
	found := capturedShadowFindings(p)
	side.Findings = len(found)
	for _, f := range found {
		if f.finding.Severity == SeverityBlocking {
			side.Blocking++
		}
	}
	if p.State == store.ReviewShadowCaptured && p.Review != nil {
		var review shadowCapturedReview
		// codeeval-ignore lost-errors/fallback: a captured review that does not decode shows no verdict; capturedShadowFindings reads none of it either
		if json.Unmarshal([]byte(*p.Review), &review) == nil {
			side.Verdict = review.Verdict
		}
	}
	if p.State == store.ReviewShadowSkipped {
		return side, found, nil
	}
	parts, err := l.db.ReviewShadowPassParts(ctx, p.ID)
	if err != nil {
		return side, nil, err
	}
	executions := []string{}
	prompt := 0
	for _, part := range parts {
		if part.ExecutionID != "" {
			executions = append(executions, part.ExecutionID)
		}
		prompt += utf8.RuneCountInString(part.Prompt)
	}
	if p.ExecutionID != "" {
		executions = append(executions, p.ExecutionID)
	}
	if p.Prompt != nil && len(parts) == 0 {
		prompt = utf8.RuneCountInString(*p.Prompt)
	}
	if p.Prompt != nil || prompt > 0 {
		side.PromptChars = &prompt
	}
	to := time.Now().UnixMilli()
	if !holdsPlace(p.State) {
		to = p.UpdatedMs
		wall := float64(p.UpdatedMs-p.CreatedMs) / 1000
		side.WallS = &wall
	}
	return side, found, l.passTokens(ctx, &side, executions, p.CreatedMs, to)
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
			for i, f := range fs {
				if !used[c][i] && place.overlaps(f.place) {
					used[c][i], row.Shadows[c] = true, shownShadowFinding(f)
					break
				}
			}
		}
		rows = append(rows, row)
	}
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
