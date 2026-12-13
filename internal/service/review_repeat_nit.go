package service

import (
	"context"

	"github.com/cpave3/legato/internal/engine/reviewscope"
)

// repeat-nit (LEG-1101): a Finding post-processor that leaves out of a
// pass's review a nit an earlier finding of the loop already covers: one
// on the same pull request, path and side whose line range it overlaps by
// an IoU of at least min_iou (default 0.5). The earlier findings it
// compares with are the loop's nits and its resolved blocking findings; an
// open blocking finding is still being argued, so a nit on its lines is
// news. It never leaves out a blocking finding, nor a finding with no
// place. A nit it leaves out is a repeated nit: kept on the pass in status
// repeated, naming the finding it repeats, and never posted. It is
// deterministic: lines only, no clock or model.

// repeatNitMinIoU is min_iou when the preset gives none.
const repeatNitMinIoU = 0.5

// repeatNitModule is the module as the registry keeps it.
func repeatNitModule() ReviewModule {
	return ReviewModule{Stage: ReviewFindingPostProcessorsStage, Name: "repeat-nit", Version: 1, Deterministic: true, Impl: repeatNit{},
		OptionsSchema: ReviewOptionsSchema{Options: []ReviewOption{{
			Name: "min_iou", Kind: ReviewOptionFraction, Default: repeatNitMinIoU,
			Description: "A nit whose lines overlap an earlier finding's by at least this IoU (intersection over union) is left out as repeated.",
		}}}}
}

// repeatNit is the repeat-nit module.
type repeatNit struct{}

func (repeatNit) Process(_ context.Context, in ReviewFindingsInput) (ReviewFindingsOutput, error) {
	minIoU := reviewOptionFraction(in.Options, "min_iou", repeatNitMinIoU)
	out := ReviewFindingsOutput{Findings: []SubmittedFinding{}}
	for _, f := range in.Findings {
		if id := repeatedOf(f, in.Earlier, minIoU); id != "" {
			out.Repeated = append(out.Repeated, ReviewRepeatedFinding{Finding: f, Repeats: id})
			continue
		}
		out.Findings = append(out.Findings, f)
	}
	return out, nil
}

// repeatedOf is the earlier finding a nit repeats, the one it overlaps
// most (the oldest on a tie), or "" for none.
func repeatedOf(f SubmittedFinding, earlier []ReviewEarlierFinding, minIoU float64) string {
	if f.Severity != SeverityNit || f.Place == nil || f.Place.Path == "" {
		return ""
	}
	lines := reviewscope.Lines(f.Place.StartLine, f.Place.Line)
	best, bestIoU := "", 0.0
	for _, e := range earlier {
		if !repeatable(e, f) {
			continue
		}
		if iou := reviewscope.IoU(lines, reviewscope.Lines(e.StartLine, e.Line)); iou >= minIoU && iou > bestIoU {
			best, bestIoU = e.ID, iou
		}
	}
	return best
}

// repeatable says a placed nit f may repeat an earlier finding e: e is a
// nit, or a blocking finding a later pass resolved, on the same pull
// request, path and side.
func repeatable(e ReviewEarlierFinding, f SubmittedFinding) bool {
	if e.Severity != SeverityNit && (e.Severity != SeverityBlocking || e.Status != "resolved") {
		return false
	}
	return e.PR == f.PR && e.Path == f.Place.Path && sideOf(&ReviewPlace{Side: e.Side}) == sideOf(f.Place)
}
