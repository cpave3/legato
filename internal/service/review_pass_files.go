package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// The file list the File annotators classify (LEG-1081): every file of
// each layer's diff against that layer's own base, from the checkout's
// numstat, each marked as changed or not since the baseline pass. A preset
// with no File annotators (legato-v1) lists none, and reads nothing.

// listReviewFiles is every file each layer of in changes against its own
// base, layers in order and paths sorted within a layer. A layer whose
// diff cannot be read stops it: a list missing a layer's files would say
// less than the change does.
func listReviewFiles(ctx context.Context, in ReviewFileInput) ([]ReviewFile, error) {
	var out []ReviewFile
	for i, layer := range in.Layers {
		base, err := layerDiffBase(ctx, in.Checkout, in.Dir, in.Layers, i)
		if err != nil {
			return nil, fmt.Errorf("the base of #%d: %w", layer.Number, err)
		}
		stats, err := in.Checkout.Numstat(ctx, in.Dir, base, layer.HeadSHA)
		if err != nil {
			return nil, fmt.Errorf("the diff of #%d: %w", layer.Number, err)
		}
		changed, err := changedSinceBaseline(ctx, in, layer)
		if err != nil {
			return nil, fmt.Errorf("what #%d changed since pass %d: %w", layer.Number, in.Baseline.Pass, err)
		}
		files := make([]ReviewFile, 0, len(stats))
		for _, st := range stats {
			f := ReviewFile{PR: layer.Number, Path: st.Path, Status: ReviewFileModified, Added: st.Added, Deleted: st.Deleted,
				Binary: st.Binary, Tags: []string{}, Reasons: []string{}}
			switch {
			case st.Removed:
				f.Status = ReviewFileDeleted
			case st.Created:
				f.Status = ReviewFileAdded
			}
			f.ChangedSinceBaseline = changed == nil || changed[st.Path]
			files = append(files, f)
		}
		slices.SortFunc(files, func(a, b ReviewFile) int { return strings.Compare(a.Path, b.Path) })
		out = append(out, files...)
	}
	return out, nil
}

// layerDiffBase is the commit a layer's own diff starts from: its pinned
// base SHA (the merge-base with its base), else the head of the layer
// below when it is stacked on it, else its base branch's tip in the
// checkout.
func layerDiffBase(ctx context.Context, c ReviewCheckout, dir string, layers []store.HandoffReviewPR, i int) (string, error) {
	l := layers[i]
	if l.BaseSHA != "" {
		return l.BaseSHA, nil
	}
	if i > 0 && layers[i-1].Branch == l.Base && layers[i-1].HeadSHA != "" {
		return layers[i-1].HeadSHA, nil
	}
	return c.Tip(ctx, dir, l.Base)
}

// changedSinceBaseline are the files whose content at the layer's head is
// not what it was at the baseline pass's head of the layer; nil when every
// file counts as changed (no baseline, or a layer the baseline did not
// pin).
func changedSinceBaseline(ctx context.Context, in ReviewFileInput, layer store.HandoffReviewPR) (map[string]bool, error) {
	if in.Baseline.Pass == 0 {
		return nil, nil
	}
	before, ok := layerHeads(in.BaselineLayers)[layer.Number]
	if !ok || before == "" {
		return nil, nil
	}
	changed := map[string]bool{}
	if before == layer.HeadSHA {
		return changed, nil
	}
	stats, err := in.Checkout.Numstat(ctx, in.Dir, before, layer.HeadSHA)
	if err != nil {
		return nil, err
	}
	for _, st := range stats {
		changed[st.Path] = true
	}
	return changed, nil
}

// manifestFiles are the pass's files as its manifest records them.
func manifestFiles(files []ReviewFile) []ReviewManifestFile {
	out := make([]ReviewManifestFile, 0, len(files))
	for _, f := range files {
		out = append(out, ReviewManifestFile(f))
	}
	return out
}
