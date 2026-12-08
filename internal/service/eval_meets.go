package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Meets (LEG-924, spec LEG-905 § Pay-off, story 89): whether a variant's
// scores reach a bar, read from the scorecard and nothing else. Nothing
// acts on it in v1; later routing and "known good" marking may.

// MeetsCriteria is the bar: at least MinN judged scores (a pass or a fail;
// MinScorecardN when 0) and a pass rate of at least MinPass (0 to 1) on
// every scorer that judged a pass.
type MeetsCriteria struct {
	MinN    int     `json:"min_n"`
	MinPass float64 `json:"min_pass"`
}

// MeetsScorer is one scorer against the bar: N judged (passed and
// failed), its pass rate, the unknown and error scores beside, and why it
// fell short ("" when it met it).
type MeetsScorer struct {
	Scorer   string   `json:"scorer"`
	N        int      `json:"n"`
	PassRate *float64 `json:"pass_rate"`
	Unknown  int      `json:"unknown"`
	Errors   int      `json:"errors"`
	Meets    bool     `json:"meets"`
	Reason   string   `json:"reason,omitempty"`
}

// MeetsResult answers Meets: the variant, tool version and subject version
// read, the bar, each scorer that judges a pass, and why it is not met.
type MeetsResult struct {
	Eval          string        `json:"eval"`
	Variant       string        `json:"variant"`
	ToolVersion   string        `json:"tool_version,omitempty"`
	SubjectDigest string        `json:"subject_digest"`
	Criteria      MeetsCriteria `json:"criteria"`
	Runs          int           `json:"runs"`
	Meets         bool          `json:"meets"`
	Reason        string        `json:"reason,omitempty"`
	Scorers       []MeetsScorer `json:"scorers"`
}

// ErrMeetsCriteria is a bar Meets cannot read.
var ErrMeetsCriteria = errors.New("meets")

// Meets says whether variant (an observed variant's label or an assigned
// variant's name) meets the bar at the eval's newest subject version, on
// the runs of toolVersion ("" for any). Only counted runs are read: a mixed,
// unscored or other-variant trial never helps. Unknown, error and pending
// scores are never a pass and never count toward MinN, so a scorer with
// none judged falls short. A scorer whose scores were all scored without a
// pass or fail (a measure with no threshold) is left out; with no scorer
// left, the bar is not met.
func (c *EvalScorecards) Meets(ctx context.Context, eval, variant, toolVersion string, criteria MeetsCriteria) (*MeetsResult, error) {
	if strings.TrimSpace(variant) == "" {
		return nil, fmt.Errorf("%w: a variant is required", ErrMeetsCriteria)
	}
	if criteria.MinN < 0 {
		return nil, fmt.Errorf("%w: min_n is 0 or more", ErrMeetsCriteria)
	}
	if criteria.MinPass < 0 || criteria.MinPass > 1 {
		return nil, fmt.Errorf("%w: min_pass is between 0 and 1", ErrMeetsCriteria)
	}
	if criteria.MinN == 0 {
		criteria.MinN = MinScorecardN
	}
	card, err := c.Scorecard(ctx, eval, EvalScorecardFilter{Variant: variant, ToolVersion: toolVersion, SubjectDigest: EvalSubjectNewest})
	if err != nil {
		return nil, err
	}
	out := &MeetsResult{Eval: eval, Variant: variant, ToolVersion: toolVersion, SubjectDigest: card.SubjectDigest, Criteria: criteria,
		Runs: card.Totals.Runs, Scorers: []MeetsScorer{}}
	if card.Totals.Runs == 0 {
		out.Reason = "no counted runs of " + variant
		return out, nil
	}
	var short []string
	for _, cell := range card.Totals.Cells {
		judged := cell.Passed + cell.Failed
		if judged == 0 && cell.N > 0 {
			// Scored, but no score said pass or fail: not a bar's scorer.
			continue
		}
		scorer := MeetsScorer{Scorer: cell.Scorer, N: judged, PassRate: cell.PassRate, Unknown: cell.Unknown, Errors: cell.Errors}
		switch {
		case judged < criteria.MinN:
			scorer.Reason = fmt.Sprintf("%d judged, fewer than %d", judged, criteria.MinN)
		case cell.PassRate == nil || *cell.PassRate < criteria.MinPass:
			scorer.Reason = fmt.Sprintf("pass rate below %.2f", criteria.MinPass)
		default:
			scorer.Meets = true
		}
		if !scorer.Meets {
			short = append(short, cell.Scorer+": "+scorer.Reason)
		}
		out.Scorers = append(out.Scorers, scorer)
	}
	switch {
	case len(out.Scorers) == 0:
		out.Reason = "no scorer judged a pass"
	case len(short) > 0:
		out.Reason = strings.Join(short, "; ")
	default:
		out.Meets = true
	}
	return out, nil
}
