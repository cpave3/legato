package service

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// legato-v1's Submission rules (LEG-1069): validate's checks, in its
// groups. Each is deterministic given the checkout and the diffs. shape
// and placement report per finding, so their problems interleave by
// finding as validate's always did; since-last-pass and rulings follow.

// submissionShape is the shape rule: a summary, the pull request in the
// pass, the severity, title and body, and a failure scenario on every
// blocking finding.
type submissionShape struct{}

func (submissionShape) Check(_ context.Context, in ReviewSubmissionInput) (ReviewSubmissionReport, error) {
	var problems []ReviewSubmissionProblem
	if strings.TrimSpace(in.Submission.Summary) == "" {
		problems = append(problems, ReviewSubmissionProblem{Finding: NoFinding, Text: "summary is empty"})
	}
	heads := layerHeads(in.Layers)
	for i, f := range in.Submission.Findings {
		for _, text := range findingShape(fmt.Sprintf("findings[%d]", i), f, heads) {
			problems = append(problems, ReviewSubmissionProblem{Finding: i, Text: text})
		}
	}
	return ReviewSubmissionReport{Problems: problems, PerFinding: true}, nil
}

func findingShape(label string, f SubmittedFinding, heads map[int]string) []string {
	if _, ok := heads[f.PR]; !ok {
		return []string{fmt.Sprintf("%s: pr %d is not a pull request of this review", label, f.PR)}
	}
	var problems []string
	if f.Severity != SeverityBlocking && f.Severity != SeverityNit {
		problems = append(problems, fmt.Sprintf("%s: severity is blocking or nit, not %q", label, f.Severity))
	}
	if strings.TrimSpace(f.Title) == "" || strings.TrimSpace(f.Body) == "" {
		problems = append(problems, label+": title and body are required")
	}
	if f.Severity == SeverityBlocking && strings.TrimSpace(f.FailureScenario) == "" {
		problems = append(problems, label+": a blocking finding needs a failure_scenario: what happens, and what goes wrong. Without one, make it a nit")
	}
	return problems
}

// layerHeads are the pass's heads by pull request.
func layerHeads(layers []store.HandoffReviewPR) map[int]string {
	heads := map[int]string{}
	for _, pr := range layers {
		heads[pr.Number] = pr.HeadSHA
	}
	return heads
}

// submissionPlacement is the placement rule: a place's side, path and
// lines, the file at the head and the line within it. A finding it cannot
// place it marks Unplaced. A finding on a pull request not in the pass is
// shape's to refuse.
type submissionPlacement struct{}

func (submissionPlacement) Check(ctx context.Context, in ReviewSubmissionInput) (ReviewSubmissionReport, error) {
	report := ReviewSubmissionReport{PerFinding: true}
	heads := layerHeads(in.Layers)
	for i, f := range in.Submission.Findings {
		head, ok := heads[f.PR]
		if !ok || f.Place == nil {
			continue
		}
		if problem := placeProblem(ctx, in, fmt.Sprintf("findings[%d]", i), head, f); problem != "" {
			report.Problems = append(report.Problems, ReviewSubmissionProblem{Finding: i, Text: problem})
			report.Unplaced = append(report.Unplaced, i)
		}
	}
	return report, nil
}

// placeProblem is what is wrong with a finding's place at head; "" when
// nothing is.
func placeProblem(ctx context.Context, in ReviewSubmissionInput, label, head string, f SubmittedFinding) string {
	p := f.Place
	if p.Side != "" && p.Side != "RIGHT" && p.Side != "LEFT" {
		return fmt.Sprintf("%s: side is RIGHT or LEFT, not %q", label, p.Side)
	}
	if p.Path == "" || p.Line <= 0 || (p.StartLine > 0 && p.StartLine > p.Line) {
		return label + ": a place needs a path and a line (and a start_line no later than line)"
	}
	if p.Side == "LEFT" {
		return "" // a deleted line: the base has it, not the head
	}
	lines, exists, err := in.Checkout.Lines(ctx, in.Dir, head, p.Path)
	switch {
	case err != nil:
		return fmt.Sprintf("%s: reading %s: %v", label, p.Path, err)
	case !exists:
		return fmt.Sprintf("%s: %s does not exist at %s, the head of #%d", label, p.Path, short(head), f.PR)
	case p.Line > lines:
		return fmt.Sprintf("%s: %s has %d lines at %s, not %d", label, p.Path, lines, short(head), p.Line)
	}
	return ""
}

// submissionSinceLastPass is the since-last-pass rule (D3): a later pass's
// new blocking findings that are not critical must be on lines both
// changed since the baseline and in the pull request's own diff at its
// head: after a rebase, what changed since includes the base's lines,
// which are not the pull request's. A pull request the baseline did not
// review is new in full: its own diff alone. A pass with no baseline
// reviews in full. What cannot be read (a diff, GitHub) holds no finding
// to it. An Unplaced finding, whose place is already refused, is not
// checked. A finding anywhere in a file of the baseline's changed set (the
// fingerprints module's, LEG-1097) is on what changed: in such a file the
// whole file counts as changed; files outside it follow the line rule.
type submissionSinceLastPass struct{}

// sinceHeld are one pull request's held lines: what changed since the
// baseline and its own diff, nil where unknown.
type sinceHeld struct{ changed, own map[string][][2]int }

func (submissionSinceLastPass) Check(ctx context.Context, in ReviewSubmissionInput) (ReviewSubmissionReport, error) {
	if in.Baseline.Pass == 0 {
		return ReviewSubmissionReport{}, nil
	}
	layers := map[int]store.HandoffReviewPR{}
	for _, pr := range in.Layers {
		layers[pr.Number] = pr
	}
	read := map[int]*sinceHeld{}
	var problems []ReviewSubmissionProblem
	for i, f := range in.Submission.Findings {
		layer, ok := layers[f.PR]
		if !ok || in.Unplaced[i] || f.Severity != SeverityBlocking || strings.TrimSpace(f.Critical) != "" {
			continue
		}
		if f.Place != nil && in.Baseline.changedFile(f.PR, f.Place.Path) {
			continue
		}
		if read[f.PR] == nil {
			read[f.PR] = heldLines(ctx, in, layer)
		}
		h := read[f.PR]
		if h.changed == nil && h.own == nil || onHeldLines(f.Place, h.changed, h.own) {
			continue
		}
		problems = append(problems, ReviewSubmissionProblem{Finding: i, Text: fmt.Sprintf("findings[%d]: pass %d reviews what changed since pass %d in the pull request's own diff, and this blocking finding is not on those lines "+
			"(after a rebase, lines that came from the base are not the pull request's). Make it a nit (a follow-up), or give critical: why it cannot wait for another change", i, in.Pass, in.Baseline.Pass)})
	}
	return ReviewSubmissionReport{Problems: problems}, nil
}

// heldLines reads a layer's held lines.
func heldLines(ctx context.Context, in ReviewSubmissionInput, layer store.HandoffReviewPR) *sinceHeld {
	h := &sinceHeld{}
	var err error
	if from, reviewed := layerHeads(in.BaselineLayers)[layer.Number]; reviewed {
		if h.changed, err = in.Checkout.Changed(ctx, in.Dir, from, layer.HeadSHA); err != nil {
			log.Printf("review passes: what changed in #%d since pass %d: %v", layer.Number, in.Baseline.Pass, err)
			h.changed = nil // unknown: the finding is not held to it
		}
	}
	if h.own, err = in.Diffs.PullDiff(ctx, layer.Repo, layer.Number); err != nil {
		log.Printf("review passes: the diff of #%d: %v", layer.Number, err)
		h.own = nil
	}
	return h
}

// submissionRulings is the rulings rule: each ruling is on an open
// blocking finding of an earlier pass, resolved or open, with a reason,
// and every such finding has one.
type submissionRulings struct{}

func (submissionRulings) Check(_ context.Context, in ReviewSubmissionInput) (ReviewSubmissionReport, error) {
	var problems []string
	need := map[string]bool{}
	for _, f := range in.Earlier {
		need[f.ID] = true
	}
	for i, r := range in.Submission.Rulings {
		if !need[r.Finding] {
			problems = append(problems, fmt.Sprintf("rulings[%d]: %q is not an open blocking finding of an earlier pass", i, r.Finding))
			continue
		}
		problems = append(problems, rulingProblems(i, r)...)
		delete(need, r.Finding)
	}
	for _, f := range in.Earlier {
		if need[f.ID] {
			problems = append(problems, fmt.Sprintf("no ruling on %s (%q): rule on every earlier blocking finding", f.ID, f.Title))
		}
	}
	return ReviewSubmissionReport{Problems: submissionLevel(problems)}, nil
}

// submissionLevel are problems of no one finding.
func submissionLevel(texts []string) []ReviewSubmissionProblem {
	problems := make([]ReviewSubmissionProblem, 0, len(texts))
	for _, text := range texts {
		problems = append(problems, ReviewSubmissionProblem{Finding: NoFinding, Text: text})
	}
	return problems
}

func rulingProblems(i int, r SubmittedRuling) []string {
	var problems []string
	if r.Status != "resolved" && r.Status != "open" {
		problems = append(problems, fmt.Sprintf("rulings[%d]: status is resolved or open, not %q", i, r.Status))
	}
	if strings.TrimSpace(r.Reason) != "" {
		return problems
	}
	switch r.Status {
	case "open":
		problems = append(problems, fmt.Sprintf("rulings[%d]: an open ruling needs a reason: say why %s is not fixed", i, r.Finding))
	case "resolved":
		problems = append(problems, fmt.Sprintf("rulings[%d]: a resolved ruling needs a reason: say how %s was fixed, or why you accept the author's answer", i, r.Finding))
	}
	return problems
}

// reviewSubmissionRulesOf are a preset's Submission rules, in order. A
// module with no implementation is refused.
func reviewSubmissionRulesOf(p ResolvedReviewPreset) ([]ReviewSubmissionRule, error) {
	var rules []ReviewSubmissionRule
	for _, m := range p.Modules(ReviewSubmissionRulesStage) {
		rule, ok := m.Impl.(ReviewSubmissionRule)
		if !ok {
			return nil, fmt.Errorf("review preset %q: %s has no implementation", p.Name, m.Ref())
		}
		rules = append(rules, rule)
	}
	return rules, nil
}
