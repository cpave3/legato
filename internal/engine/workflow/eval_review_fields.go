package workflow

import (
	"fmt"
	"slices"
	"strings"
)

// The review root (LEG-1089): what a scorer reads of the review loop a
// run opened, from its passes' submissions and manifests. The eval service
// fills it; a run that opened no loop reads it unknown.
//
//	review.loop                the loop's ID
//	review.approved            whether a pass came out clean
//	review.passes_to_approval  the first clean pass's number; null when none
//	review.passes              each pass: pass, state, verdict, findings,
//	                           blocking, prompt_bytes
//	review.findings            every finding posted (never a repeated nit,
//	                           LEG-1101): pass, pr, path,
//	                           start, end, severity, blocking, title
//	review.blocking            the blocking ones of them
//	review.prompt_bytes        every pass's prompt, in bytes, added up
//	review.pass                at a github.pr.review.pass step: its pass,
//	                           as an item of review.passes
var reviewFields = []string{"loop", "approved", "passes_to_approval", "passes", "findings", "blocking", "prompt_bytes", ReviewPassField}

// ReviewPassField is the review root's field that a pass step reads its own
// pass at.
const ReviewPassField = "pass"

// ReviewFields are the fields of the review root a scorer may read.
func ReviewFields() []string { return slices.Clone(reviewFields) }

// reviewPathProblem checks a path under review.: a field the root gives,
// of a subject that opens a review loop; review.pass only at a pass step.
func reviewPathProblem(field string, subject *Definition, at *Step) error {
	if !opensReviewLoop(subject.Steps) {
		return fmt.Errorf("the subject opens no review loop (no %s step): review. reads one", ReviewOpenStepType)
	}
	if !slices.Contains(reviewFields, field) {
		return fmt.Errorf("the review offers no %q: it offers %s", field, strings.Join(reviewFields, ", "))
	}
	if field == ReviewPassField && (at == nil || at.Type != ReviewPassStepType) {
		return fmt.Errorf("review.pass is read at a %s step, whose pass it is", ReviewPassStepType)
	}
	return nil
}

// opensReviewLoop says a step, a loop's body included, opens a review
// loop.
func opensReviewLoop(steps []Step) bool {
	for _, step := range steps {
		if step.Type == ReviewOpenStepType || opensReviewLoop(step.Steps) {
			return true
		}
	}
	return false
}

func (e *Eval) findingOverlapCheckProblems(at string, s Scorer) []*PathError {
	o := s.Check.FindingOverlap
	switch {
	case o.Reference == "":
		return scorerFail(at+".check.finding_overlap", "scorer %q: a finding_overlap needs reference, the seeded findings", s.Name)
	case !e.hasReference(o.Reference):
		return scorerFail(at+".check.finding_overlap.reference", "scorer %q: reference %q is not declared under references", s.Name, o.Reference)
	case o.MinIoU < 0 || o.MinIoU > 1:
		return scorerFail(at+".check.finding_overlap.min_iou", "scorer %q: min_iou is 0 to 1, not %v", s.Name, o.MinIoU)
	}
	return nil
}

func (e *Eval) hasReference(name string) bool {
	_, ok := e.References[name]
	return ok
}
