package service

import (
	"context"
	"encoding/json"

	"github.com/cpave3/legato/internal/engine/reviewscope"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// What a scorer reads of a run's review loop (LEG-1089): the review root
// (workflowengine.ReviewFields), from the newest loop the run opened, its
// passes' submissions (the findings, as a pure trial captured them) and
// their manifests. A run that opened none reads it unknown.

// EvalNoReviewLoop is why a run's review root is not known: it opened no
// review loop.
const EvalNoReviewLoop = "no_review_loop"

// evalReview is the review root of a run: the loop's, and each pass's by
// number.
type evalReview struct {
	root   map[string]any
	passes map[int]map[string]any
}

// readEvalReview reads the newest review loop of a run; nil when it
// opened none.
func readEvalReview(ctx context.Context, db *store.Store, runID string) (*evalReview, error) {
	loop, err := db.NewestReviewLoopOfRun(ctx, runID)
	if err != nil || loop == nil {
		return nil, err
	}
	passes, err := db.ListReviewLoopPasses(ctx, loop.ID)
	if err != nil {
		return nil, err
	}
	findings, err := db.ListReviewLoopFindings(ctx, loop.ID)
	if err != nil {
		return nil, err
	}
	return buildEvalReview(loop.ID, passes, findings), nil
}

// buildEvalReview is the review root of a loop's passes and findings.
func buildEvalReview(loopID string, passes []store.ReviewLoopPass, findings []store.ReviewLoopFinding) *evalReview {
	out := &evalReview{passes: map[int]map[string]any{}}
	all, blocking := []any{}, []any{}
	byPass := map[int][2][]any{}
	for _, f := range findings {
		item := evalReviewFinding(f)
		all = append(all, item)
		lists := byPass[f.Pass]
		lists[0] = append(lists[0], item)
		if f.Severity == SeverityBlocking {
			blocking = append(blocking, item)
			lists[1] = append(lists[1], item)
		}
		byPass[f.Pass] = lists
	}
	list := []any{}
	var toApproval any
	prompts := 0
	for _, p := range passes {
		lists := byPass[p.Pass]
		bytes := passPromptBytes(p)
		if n, ok := bytes.(int); ok {
			prompts += n
		}
		pass := map[string]any{"pass": p.Pass, "state": p.State, "verdict": p.Verdict,
			"findings": orNoItems(lists[0]), "blocking": orNoItems(lists[1]), "prompt_bytes": bytes}
		out.passes[p.Pass] = pass
		list = append(list, pass)
		// Only a posted clean pass moves the loop to clean; one discarded
		// or not yet posted is no approval.
		if toApproval == nil && p.State == ReviewPassPosted && p.Verdict == VerdictClean {
			toApproval = p.Pass
		}
	}
	out.root = map[string]any{"loop": loopID, "approved": toApproval != nil, "passes_to_approval": toApproval,
		"passes": list, "findings": all, "blocking": blocking, "prompt_bytes": prompts}
	return out
}

// evalReviewFinding is a finding as the review root gives it: its place as
// a line range (0 to 0 when it has none).
func evalReviewFinding(f store.ReviewLoopFinding) map[string]any {
	lines := reviewscope.LineRange{}
	if f.Path != "" {
		lines = reviewscope.Lines(f.StartLine, f.Line)
	}
	return map[string]any{"pass": f.Pass, "pr": f.PR, "path": f.Path, "start": lines.Start, "end": lines.End,
		"severity": f.Severity, "blocking": f.Severity == SeverityBlocking, "title": f.Title}
}

// passPromptBytes is a pass's prompt size: its manifest's, else the prompt
// it kept; nil when it kept neither.
func passPromptBytes(p store.ReviewLoopPass) any {
	if p.Manifest != nil {
		var manifest ReviewPassManifest
		if json.Unmarshal([]byte(*p.Manifest), &manifest) == nil && manifest.Prompt.Bytes > 0 {
			return manifest.Prompt.Bytes
		}
	}
	if p.Prompt != nil {
		return len(*p.Prompt)
	}
	return nil
}

func orNoItems(items []any) []any {
	if items == nil {
		return []any{}
	}
	return items
}

// at is the review root a target reads: the loop's, and at a pass step
// whose pass was posted, review.pass is that pass. A pass step that
// reported no pass of its own reads review.pass unknown.
func (r *evalReview) at(target scoreTarget, step store.WorkflowStep, outputs any) (map[string]any, string) {
	root := map[string]any{}
	for key, value := range r.root {
		root[key] = value
	}
	if target.attempt == nil || step.ExecutorType != ReviewPassStepType {
		return root, ""
	}
	fields, _ := outputs.(map[string]any)
	number, _ := fields["pass"].(float64)
	pass, ok := r.passes[int(number)]
	if fields["state"] != ReviewPassStatePosted || !ok {
		return root, describeCoverage(Coverage{State: CoverageNotApplicable, Reason: "no_pass"})
	}
	root[workflowengine.ReviewPassField] = pass
	return root, ""
}

// reviewLineIoU is the line overlap a finding_overlap scores with.
func reviewLineIoU(aStart, aEnd, bStart, bEnd int) float64 {
	return reviewscope.IoU(reviewscope.Lines(aStart, aEnd), reviewscope.Lines(bStart, bEnd))
}
