package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// fingerprintsBaseline is the fingerprints Baseline module (LEG-1097). It
// chooses the baseline pass as legato-v1 does (the last posted pass), then
// compares each file's patch ID (LEG-1096) with the baseline pass's: a file
// whose ID is new, differs or has gone changed since; one whose ID is the
// same did not, even when main moved under it. It works whether or not
// the loop was approved, so a rebase that also edits code is told apart
// from one that only moved the base. No built-in preset holds it yet.
type fingerprintsBaseline struct{}

// ReadsFingerprints makes it a ReviewFingerprintReader: the pass reads
// its fingerprints before Baseline.
func (fingerprintsBaseline) ReadsFingerprints() {}

func (fingerprintsBaseline) Baseline(ctx context.Context, in ReviewBaselineInput) (ReviewBaseline, error) {
	out := ReviewBaseline{Pass: lastPostedBefore(in.Passes, in.Pass)}
	if out.Pass == 0 || in.Recorded == nil {
		return out, nil
	}
	pinned, err := in.Recorded.ListHandoffReviewPRs(ctx, in.Loop.TaskID, out.Pass)
	if err != nil {
		return ReviewBaseline{}, fmt.Errorf("reading pass %d's pull requests: %w", out.Pass, err)
	}
	was, err := in.Recorded.ReviewPassFingerprints(ctx, in.Loop.TaskID, out.Pass)
	if err != nil {
		return ReviewBaseline{}, fmt.Errorf("reading pass %d's fingerprints: %w", out.Pass, err)
	}
	out.Changed = changedByFingerprint(in.Layers, in.Fingerprints, pinned, was)
	return out, nil
}

// changedByFingerprint is each layer's changed set, layers in order. A
// layer is left out when either side cannot be compared: this pass has no
// fingerprints of it, or the baseline pass pinned it and recorded none (a
// base SHA or a diff it could not read). A layer the baseline pass did not
// pin is new in full.
func changedByFingerprint(layers []store.HandoffReviewPR, now []store.ReviewPassFingerprint, pinned []store.HandoffReviewPR, was []store.ReviewPassFingerprint) []ReviewChangedFiles {
	nowBy, wasBy := fingerprintsByPR(now), fingerprintsByPR(was)
	var out []ReviewChangedFiles
	for _, layer := range layers {
		files, ok := nowBy[layer.Number]
		if !ok {
			continue
		}
		before, recorded := wasBy[layer.Number]
		if !recorded && slices.ContainsFunc(pinned, func(p store.HandoffReviewPR) bool { return p.Number == layer.Number }) {
			continue
		}
		out = append(out, ReviewChangedFiles{PR: layer.Number, Files: changedFiles(before, files)})
	}
	return out
}

// fingerprintsByPR are fingerprints by pull request, each a patch ID by
// path.
func fingerprintsByPR(rows []store.ReviewPassFingerprint) map[int]map[string]string {
	out := map[int]map[string]string{}
	for _, r := range rows {
		if out[r.PR] == nil {
			out[r.PR] = map[string]string{}
		}
		out[r.PR][r.Path] = r.PatchID
	}
	return out
}

// changedFiles are the files whose patch ID is new, differs or has gone
// from was to now, sorted by path; never nil.
func changedFiles(was, now map[string]string) []ReviewChangedFile {
	out := []ReviewChangedFile{}
	for path, id := range now {
		switch before, ok := was[path]; {
		case !ok:
			out = append(out, ReviewChangedFile{Path: path, Reason: ReviewChangedNew})
		case before != id:
			out = append(out, ReviewChangedFile{Path: path, Reason: ReviewChangedPatch})
		}
	}
	for path := range was {
		if _, ok := now[path]; !ok {
			out = append(out, ReviewChangedFile{Path: path, Reason: ReviewChangedGone})
		}
	}
	slices.SortFunc(out, func(a, b ReviewChangedFile) int { return strings.Compare(a.Path, b.Path) })
	return out
}
