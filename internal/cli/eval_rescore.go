package cli

import (
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/service"
)

// EvalRescorePlanText is what legato eval score prints before it scores:
// the window, the runs, the scores it will write and the judgements among
// them, and the rows it keeps.
func EvalRescorePlanText(p service.EvalRescorePlan) string {
	var b strings.Builder
	window := "every run"
	switch {
	case p.Since != "" && p.Until != "":
		window = "runs ended from " + p.Since + " to before " + p.Until
	case p.Since != "":
		window = "runs ended from " + p.Since
	case p.Until != "":
		window = "runs ended before " + p.Until
	}
	fmt.Fprintf(&b, "%s: %s, %s.\n", p.Eval, window, plural(p.Runs, "run"))
	fmt.Fprintf(&b, "Will write %s (%s), keeping %s.\n", plural(p.Scores, "score"), plural(p.Judgements, "judgement"), plural(p.Kept, "score"))
	return b.String()
}

// EvalRescoreText is what legato eval score prints once it has scored.
func EvalRescoreText(r service.EvalRescoreResult) string {
	return fmt.Sprintf("Wrote %d: %d scored, %d unknown, %d errors, %d pending, %d skipped.\n",
		r.Scored+r.Unknown+r.Errors+r.Pending+r.Skipped, r.Scored, r.Unknown, r.Errors, r.Pending, r.Skipped)
}
